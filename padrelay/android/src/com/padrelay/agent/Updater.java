package com.padrelay.agent;

import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.net.Uri;
import android.util.Log;

import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.security.MessageDigest;

/**
 * 应用自升级：查 /api/app → 有新版就下到缓存并校验 sha256 → 拉起系统安装器。
 *
 * 不需要任何第三方库；服务器地址从设备配置里的 WS 地址推导（ws://→http://，wss://→https://）。
 * 真正安装仍需系统安装器确认一次（Android 安全模型），我们能省掉的是「自己去网站下载」这一步。
 *
 * 两套回调：
 *  - Callback：主界面自动提示条用，text=null 代表「无更新/失败」，保持 1.3.14 的行为不变；
 *  - Result  ：设置页「检查升级」用，能明确显示「已是最新 / 失败原因 / 下载百分比 / 安装按钮」。
 * 两者共用同一条下载与校验链路，避免两处逻辑走偏。
 */
public class Updater {

    private static final String TAG = "PadRelay";

    /** 旧接口：主界面自动提示条。text=null 表示隐藏提示条。 */
    public interface Callback {
        /** percent < 0 表示只更新文案；done=true 表示 APK 已就绪，可以装。 */
        void onStatus(String text, int percent, boolean done);
    }

    /** 新接口：设置页用。所有回调都在后台线程发出，调用方自行切主线程。 */
    public interface Result {
        void onChecking(String base);
        void onUpToDate(String localVersion, int localCode, String serverVersion, int serverCode);
        void onProgress(String text, int percent);
        void onReady(String version, File apk);
        void onError(String message);
    }

    public static String baseUrl(String wsUrl) {
        try {
            String u = wsUrl.trim();
            int i = u.indexOf("://");
            if (i < 0) return null;
            String scheme = u.substring(0, i).toLowerCase();
            String rest = u.substring(i + 3);
            int slash = rest.indexOf('/');
            String host = slash >= 0 ? rest.substring(0, slash) : rest;
            String http = "wss".equals(scheme) ? "https" : "http";
            // 控制端升级同样走 TLS：公网域名的 80 端口在部分 CDN 节点丢包，
            // 带端口的局域网 / 自建中继保持原协议。
            int colon = host.indexOf(':');
            String bare = colon >= 0 ? host.substring(0, colon) : host;
            if (colon < 0 && bare.indexOf('.') > 0
                    && !bare.matches("\\d+\\.\\d+\\.\\d+\\.\\d+")
                    && !"localhost".equalsIgnoreCase(bare)) {
                http = "https";
            }
            return http + "://" + host;
        } catch (Exception e) {
            return null;
        }
    }

    public static int localVersionCode(Context c) {
        try {
            PackageInfo pi = c.getPackageManager().getPackageInfo(c.getPackageName(), 0);
            return pi.versionCode;
        } catch (Exception e) {
            return 0;
        }
    }

    public static String localVersionName(Context c) {
        try {
            PackageInfo pi = c.getPackageManager().getPackageInfo(c.getPackageName(), 0);
            return pi.versionName == null ? "" : pi.versionName;
        } catch (Exception e) {
            return "";
        }
    }

    /** 兼容主界面原有的自动检查：无更新 / 出错都回传 null 让提示条保持隐藏。 */
    public static void checkAndFetch(final Context ctx, final String base, final Callback cb) {
        check(ctx, base, new Result() {
            @Override public void onChecking(String b) {
                report(cb, "检查更新…", -1, false);
            }
            @Override public void onUpToDate(String lv, int lc, String sv, int sc) {
                report(cb, null, -1, false);
            }
            @Override public void onProgress(String text, int percent) {
                // 只有「新版本 x 已就绪」这一类文案才值得做成横幅；下载进度交给设置页显示。
                if (text != null && text.contains("下载新版本")) {
                    report(cb, text + "  ▸", -1, false);
                }
            }
            @Override public void onReady(String version, File apk) {
                report(cb, "新版本 " + version + " 已就绪，点击安装", -1, true);
            }
            @Override public void onError(String message) {
                Log.w(TAG, "auto update: " + message);
                report(cb, null, -1, false);
            }
        });
    }

    /** 完整升级检查（后台线程）：查询元数据 → 比对版本 → 复用/下载 → sha256+size 校验 → 就绪。 */
    public static void check(final Context ctx, final String base, final Result r) {
        new Thread(() -> {
            try {
                if (base == null || base.isEmpty()) {
                    fail(r, "未配置中继地址，无法确定更新源");
                    return;
                }
                if (r != null) r.onChecking(base);

                JSONObject info = getJson(base + "/api/app");
                int code = info.optInt("code", 0);
                String ver = info.optString("version", "");
                if (code <= 0 || ver.isEmpty()) {
                    fail(r, "更新源返回的版本信息无效");
                    return;
                }

                int localCode = localVersionCode(ctx);
                String localVer = localVersionName(ctx);
                if (code <= localCode) {
                    if (r != null) r.onUpToDate(localVer, localCode, ver, code);
                    return;
                }

                String path = info.optString("url", "/download/padrelay.apk");
                String sha = info.optString("sha256", "");
                long size = info.optLong("size", 0);
                String url = path.startsWith("http") ? path : base + path;

                File dir = ApkProvider.updateDir(ctx);
                File out = new File(dir, "padrelay-" + ver + ".apk");
                if (usable(out, sha, size)) {
                    Log.i(TAG, "update: 已有校验通过的包 " + out.getName());
                    if (r != null) r.onReady(ver, out);
                    return;
                }

                // 下载到临时文件再改名，中途失败/被杀不会留下一个「看起来完整」的坏包。
                File tmp = new File(dir, out.getName() + ".part");
                if (r != null) r.onProgress("下载新版本 " + ver + "…", 0);
                if (!download(url, tmp, size, r)) {
                    fail(r, "下载失败，请检查中继地址与网络");
                    return;
                }
                if (!sha.isEmpty() && !sha.equalsIgnoreCase(sha256(tmp))) {
                    tmp.delete();
                    fail(r, "安装包 SHA-256 校验失败，已丢弃");
                    return;
                }
                if (out.exists() && !out.delete()) Log.w(TAG, "update: 旧包删除失败");
                if (!tmp.renameTo(out)) {
                    tmp.delete();
                    fail(r, "安装包保存失败");
                    return;
                }
                Log.i(TAG, "update: " + ver + " 就绪 " + out.length() + " bytes");
                if (r != null) r.onReady(ver, out);
            } catch (Exception e) {
                Log.w(TAG, "update check failed", e);
                fail(r, brief(e));
            }
        }, "padrelay-update").start();
    }

    /** 设置页刷新时，把上次已经下好且校验通过的包捡回来，省一次重复下载。 */
    public static File cachedApk(Context ctx) {
        try {
            File[] fs = ApkProvider.updateDir(ctx).listFiles((d, n) -> n.startsWith("padrelay-") && n.endsWith(".apk"));
            if (fs == null || fs.length == 0) return null;
            java.util.Arrays.sort(fs, (a, b) -> Long.compare(b.lastModified(), a.lastModified()));
            return fs[0];
        } catch (Exception e) {
            return null;
        }
    }

    /** 拉起系统安装器（需要 REQUEST_INSTALL_PACKAGES 已放行）。 */
    public static boolean install(Context ctx, File apk) {
        try {
            if (apk == null || !apk.exists()) return false;
            Uri uri = ApkProvider.uriFor(apk);
            Intent i = new Intent(Intent.ACTION_VIEW);
            i.setDataAndType(uri, "application/vnd.android.package-archive");
            i.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            ctx.startActivity(i);
            return true;
        } catch (Exception e) {
            Log.w(TAG, "install intent failed", e);
            return false;
        }
    }

    // ---------------------------------------------------------------- 内部

    private static void fail(Result r, String msg) {
        if (r != null) r.onError(msg);
    }

    private static String brief(Exception e) {
        String m = e.getMessage();
        if (m == null || m.isEmpty()) m = e.getClass().getSimpleName();
        return m.length() > 120 ? m.substring(0, 120) : m;
    }

    private static void report(Callback cb, String text, int percent, boolean done) {
        if (cb != null) cb.onStatus(text, percent, done);
    }

    private static boolean usable(File f, String sha, long size) {
        if (!f.exists() || f.length() == 0) return false;
        if (size > 0 && f.length() != size) return false;
        if (!sha.isEmpty() && !sha.equalsIgnoreCase(sha256(f))) return false;
        return true;
    }

    private static JSONObject getJson(String url) throws Exception {
        HttpURLConnection c = (HttpURLConnection) new URL(url).openConnection();
        TlsCompat.configure(c);
        c.setConnectTimeout(8000);
        c.setReadTimeout(8000);
        c.setRequestProperty("Accept", "application/json");
        try {
            int status = c.getResponseCode();
            if (status == 301 || status == 302 || status == 307 || status == 308) {
                String loc = c.getHeaderField("Location");
                if (loc != null && !loc.isEmpty()) {
                    String next = new URL(new URL(url), loc).toString();
                    c.disconnect();
                    return getJson(next);
                }
            }
            if (status < 200 || status >= 300) {
                throw new java.io.IOException("HTTP " + status);
            }
            try (InputStream in = c.getInputStream()) {
                return new JSONObject(new String(readAll(in), "UTF-8"));
            }
        } finally {
            c.disconnect();
        }
    }

    static boolean download(String url, File out, long expected, Result r) {
        HttpURLConnection c = null;
        try {
            c = (HttpURLConnection) new URL(url).openConnection();
            TlsCompat.configure(c);
            c.setConnectTimeout(10000);
            c.setReadTimeout(20000);
            int status = c.getResponseCode();
            if (status == 301 || status == 302 || status == 307 || status == 308) {
                String loc = c.getHeaderField("Location");
                if (loc != null && !loc.isEmpty()) {
                    String next = new URL(new URL(url), loc).toString();
                    c.disconnect();
                    c = null;
                    return download(next, out, expected, r);
                }
            }
            if (status < 200 || status >= 300) {
                throw new java.io.IOException("HTTP " + status);
            }
            long total = expected > 0 ? expected : c.getContentLength();
            try (InputStream in = c.getInputStream(); FileOutputStream fo = new FileOutputStream(out)) {
                byte[] buf = new byte[64 * 1024];
                int n, lastPct = -1;
                long got = 0;
                while ((n = in.read(buf)) > 0) {
                    if (expected > 0 && n > expected - got) {
                        throw new java.io.IOException("download exceeds expected size");
                    }
                    fo.write(buf, 0, n);
                    got += n;
                    if (total > 0) {
                        int pct = (int) Math.min(100L, got * 100L / total);
                        if (pct != lastPct && pct % 5 == 0) {
                            lastPct = pct;
                            if (r != null) r.onProgress("下载中 " + pct + "%", pct);
                        }
                    }
                }
                fo.flush();
            }
            if (out.length() == 0) return false;
            if (expected > 0 && out.length() != expected) {
                Log.w(TAG, "download size mismatch: " + out.length() + " != " + expected);
                out.delete();
                return false;
            }
            if (r != null) r.onProgress("校验安装包…", 100);
            return true;
        } catch (Exception e) {
            Log.w(TAG, "download failed", e);
            out.delete();
            return false;
        } finally {
            if (c != null) c.disconnect();
        }
    }

    private static byte[] readAll(InputStream in) throws Exception {
        java.io.ByteArrayOutputStream bo = new java.io.ByteArrayOutputStream();
        byte[] buf = new byte[8192];
        int n;
        while ((n = in.read(buf)) > 0) bo.write(buf, 0, n);
        return bo.toByteArray();
    }

    public static String sha256(File f) {
        try (InputStream in = new java.io.FileInputStream(f)) {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            byte[] buf = new byte[64 * 1024];
            int n;
            while ((n = in.read(buf)) > 0) md.update(buf, 0, n);
            StringBuilder sb = new StringBuilder();
            for (byte b : md.digest()) sb.append(String.format("%02x", b));
            return sb.toString();
        } catch (Exception e) {
            return "";
        }
    }
}
