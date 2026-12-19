package com.padrelay.agent;

import android.content.Context;
import android.content.SharedPreferences;
import android.net.Uri;

/**
 * 一个 App 同时是控制端和被控端，二者共用同一套账号配置：
 *  - 控制端主界面用账号登录换 session，只拉取该账号名下的设备清单
 *  - 被控端（设置页）用同一账号注册设备，设备归属这个账号
 *
 * 投屏授权 Intent 不持久化（系统每次重启都会让它失效）。
 */
public final class Prefs {
    private static final String FILE = "padrelay";
    private static final String DEF_SERVER = "ws://relay.local:8095/ws/device";
    private final SharedPreferences sp;

    public Prefs(Context c) {
        sp = c.getSharedPreferences(FILE, Context.MODE_PRIVATE);
        migrateLegacyToken();
        undoDeviceTlsMigration();
    }

    /**
     * 撤销 1.3.17 把「被控端注册」一并升到 wss 的副作用。
     *
     * 老设备（Redmi Note4 / Android 7）不信任 CDN 证书，wss 握手直接
     * SSLHandshakeException: Trust anchor ... not found，设备会掉线。
     * 被控端固定走明文 ws（局域网/家里 WiFi 下一直可用）；控制端 HTTP
     * 由 httpBase() 单独走 TLS，两件事互不牵连。只处理本项目的域名，
     * 用户自建的 wss 中继不受影响。
     */
    private void undoDeviceTlsMigration() {
        String s = sp.getString("server", DEF_SERVER).trim();
        try {
            Uri u = Uri.parse(s);
            if (!"wss".equalsIgnoreCase(u.getScheme())) return;
            if (u.getPort() > 0) return;
            String host = u.getHost();
            if (host == null || !host.endsWith(".example.com")) return;
            String path = u.getPath();
            if (path == null || path.isEmpty()) path = "/ws/device";
            sp.edit().putString("server", "ws://" + host + path).apply();
        } catch (Exception ignored) { }
    }

    private static boolean publicName(String host) {
        return host != null && host.indexOf('.') > 0
                && !host.matches("\\d+\\.\\d+\\.\\d+\\.\\d+")
                && !"localhost".equalsIgnoreCase(host);
    }

    /** 旧版把 "账号:密码" 塞在 token 字段里；升级后自动拆成账号与密码。 */
    private void migrateLegacyToken() {
        if (!sp.getString("username", "").isEmpty()) return;
        String t = sp.getString("token", "");
        int i = t.indexOf(':');
        if (i > 0 && i < t.length() - 1) {
            sp.edit().putString("username", t.substring(0, i))
                     .putString("password", t.substring(i + 1)).apply();
        }
    }

    public String server()   { return sp.getString("server", DEF_SERVER); }
    public String id()       { return sp.getString("id", android.os.Build.MODEL.replaceAll("[^A-Za-z0-9_-]", "-")); }
    public String name()     { return sp.getString("name", android.os.Build.MODEL); }
    public String username() { return sp.getString("username", ""); }
    public String password() { return sp.getString("password", ""); }
    public String session()  { return sp.getString("session", ""); }

    /** 画质档位：low / mid / high，控制端切档会同步写回来，重连后保持。 */
    public String quality()  { return sp.getString("quality", "mid"); }
    public void setQuality(String q) { sp.edit().putString("quality", q).apply(); }

    public int qualityBitrate() {
        switch (quality()) {
            case "low":  return 1_200_000;
            case "high": return 6_000_000;
            default:     return 3_000_000;
        }
    }

    /** 采集长边上限：0=自动(1280)，否则按 540/720/1080 等固定值。降分辨率比降码率更省。 */
    public int maxSize() { return sp.getInt("max_size", 1280); }
    public void setMaxSize(int v) { sp.edit().putInt("max_size", v).apply(); }

    public int qualityFps() {
        switch (quality()) {
            case "low":  return 20;
            case "high": return 30;
            default:     return 24;
        }
    }

    public void saveAccount(String server, String username, String password,
                            String id, String name) {
        sp.edit().putString("server", server.trim())
                 .putString("username", username.trim())
                 .putString("password", password.trim())
                 .putString("id", id.trim())
                 .putString("name", name.trim())
                 .remove("token")
                 .apply();
    }

    public void setSession(String s) {
        sp.edit().putString("session", s == null ? "" : s).apply();
    }

    public void clearSession() { sp.edit().remove("session").apply(); }

    /** 被控端配置齐全才能注册。 */
    public boolean configured() {
        return !username().isEmpty() && !password().isEmpty() && !server().isEmpty();
    }

    /**
     * 是否允许本机作为被控端跑常驻服务。
     *
     * 原来只看 configured()：主控端手机（比如小米15）只要填了账号密码准备登录控制台，
     * 每次打开 App / 开机都会被拉成被控端注册上去——白白多一台「本机屏幕」设备，
     * 还会撞 Android 14+ 的投屏前台服务限制。
     * 现在只有设置页点过「启用被控」才置 true，点「停止」置 false；默认 true 保证
     * 老版本升级上来的被控设备（小米8 / Note4）开机自启行为不变。
     */
    public boolean agentOn()  { return sp.getBoolean("agentOn", true); }
    public void setAgentOn(boolean v) { sp.edit().putBoolean("agentOn", v).apply(); }

    /**
     * 控制端 HTTP 根地址：wss -> https；公网无端口域名也一律 https。
     *
     * 使用 TLS 连接域名时，设备仍需信任服务端证书链。
     */
    public String httpBase() {
        try {
            Uri u = Uri.parse(server().trim());
            String host = u.getHost();
            if (host == null) host = "relay.local";
            int port = u.getPort();
            boolean tls = "wss".equalsIgnoreCase(u.getScheme())
                    || (port <= 0 && publicName(host));
            return (tls ? "https://" : "http://") + host + (port > 0 ? ":" + port : "");
        } catch (Exception e) {
            return "http://relay.local:8095";
        }
    }

    /** 被控端 WebSocket 地址（始终指向 /ws/device）。 */
    public String deviceWsUrl() {
        String s = server().trim();
        if (s.endsWith("/ws/device")) return s;
        if (s.endsWith("/")) return s + "ws/device";
        return s + "/ws/device";
    }

    /** 控制端页面：带 session 与 device 可免登录自动 attach。 */
    public String controlPage(String device) {
        // 注意：站点根 / 是官网，控制台在 /console，写错就会点设备跳到产品介绍页。
        String u = httpBase() + "/console?s=" + android.net.Uri.encode(session());
        if (device != null && !device.isEmpty()) {
            u += "&device=" + android.net.Uri.encode(device);
        }
        return u;
    }
}
