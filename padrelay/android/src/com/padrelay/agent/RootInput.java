package com.padrelay.agent;

import android.graphics.PointF;
import android.util.Base64;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;

/**
 * root 模式的输入注入：完全静态，不依赖 AccessibilityService 实例。
 *
 * 以前所有触控/按键都从 InjectService.get() 取实例，而它是 AccessibilityService，
 * 只有系统绑定了无障碍服务才非 null。于是「root 设备不开无障碍」时指令被静默丢弃，
 * 开机自启也就做不到真正的无人值守。这里把主路径拆出来直接走 su input。
 *
 * 1.3.8 起把多指手势、中文文本、剪贴板也收进 root 路径：由 RootInject helper
 * （app_process 以 root 身份运行）通过 InputManager 注入多指 MotionEvent、通过
 * IClipboard 读写剪贴板；中文文本先写剪贴板再发 KEYCODE_PASTE。
 * 至此所有控制指令都不再需要无障碍服务。
 */
public final class RootInput {
    private static final ArrayList<PointF> path = new ArrayList<>();
    private static long downAt;
    /** 本次手势是否由常驻实时通道接管；整个手势内保持一致，避免半段实时半段重放。 */
    private static boolean streaming;

    private RootInput() {}

    /**
     * 1.3.16：优先走 RootStream 常驻进程，down/move/up 逐条实时注入。
     * 旧的「抬手才 input tap/swipe」只在 helper 起不来时兜底，且已移到后台线程，
     * 不会再阻塞 App 主线程。
     */
    public static synchronized void touch(String action, float nx, float ny, int w, int h) {
        int px = Math.round(nx * w);
        int py = Math.round(ny * h);

        if ("down".equals(action)) {
            path.clear();
            streaming = RootStream.send("d " + px + " " + py);
            if (streaming) return;
            path.add(new PointF(px, py));
            downAt = System.currentTimeMillis();
            return;
        }

        if (streaming) {
            if ("move".equals(action)) {
                // 通道断了就退出实时模式；helper 重建时会补 UP 清掉悬空按下。
                if (!RootStream.send("m " + px + " " + py)) streaming = false;
            } else if ("up".equals(action)) {
                RootStream.send("u");
                streaming = false;
            }
            return;
        }

        // 兜底：攒轨迹，抬手时一次性下发（不会与实时通道混用同一个手势）。
        if ("move".equals(action)) {
            if (!path.isEmpty() && path.size() < 120) path.add(new PointF(px, py));
        } else if ("up".equals(action)) {
            commit();
        }
    }

    private static void commit() {
        if (path.isEmpty()) return;
        ArrayList<PointF> pts = new ArrayList<>(path);
        path.clear();
        long dur = Math.max(60, Math.min(1200, System.currentTimeMillis() - downAt));
        PointF a = pts.get(0), b = pts.get(pts.size() - 1);
        Root.run(pts.size() <= 1 || (Math.abs(a.x - b.x) < 6 && Math.abs(a.y - b.y) < 6)
                ? "input tap " + Math.round(a.x) + " " + Math.round(a.y)
                : "input swipe " + Math.round(a.x) + " " + Math.round(a.y)
                        + " " + Math.round(b.x) + " " + Math.round(b.y) + " " + dur);
    }

    /** 返回 false 表示该按键没有 root 实现，调用方应回落到无障碍。 */
    public static boolean key(String k) {
        if (k == null || k.isEmpty()) return false;
        if (k.length() == 1) {
            char c = k.charAt(0);
            if (c >= 0x20 && c <= 0x7e) return text(k);
            return false;
        }
        String norm = k.trim().toLowerCase();
        String code;
        switch (norm) {
            case "back":                 code = "4";   break;
            case "home":                 code = "3";   break;
            case "recents":              code = "187"; break;
            case "power":                code = "26";  break;
            case "enter":                code = "66";  break;
            case "backspace":            code = "67";  break;
            case "delete":               code = "112"; break;
            case "tab":                  code = "61";  break;
            case "escape": case "esc":   code = "111"; break;
            case "space":                code = "62";  break;
            case "arrowup": case "up":       code = "19"; break;
            case "arrowdown": case "down":   code = "20"; break;
            case "arrowleft": case "left":   code = "21"; break;
            case "arrowright": case "right": code = "22"; break;
            case "pageup":               code = "92";  break;
            case "pagedown":             code = "93";  break;
            case "key_home": case "nav_home": code = "122"; break;
            case "end":                  code = "123"; break;
            case "insert":               code = "124"; break;
            case "capslock":             code = "115"; break;
            case "vol_up":               code = "24";  break;
            case "vol_down":             code = "25";  break;
            case "ctrl+c":               code = "278"; break; // KEYCODE_COPY
            case "ctrl+v":               code = "279"; break; // KEYCODE_PASTE
            case "ctrl+x":               code = "277"; break; // KEYCODE_CUT
            case "f1": code = "131"; break;
            case "f2": code = "132"; break;
            case "f3": code = "133"; break;
            case "f4": code = "134"; break;
            case "f5": code = "135"; break;
            case "f6": code = "136"; break;
            case "f7": code = "137"; break;
            case "f8": code = "138"; break;
            case "f9": code = "139"; break;
            case "f10": code = "140"; break;
            case "f11": code = "141"; break;
            case "f12": code = "142"; break;
            default: return false;
        }
        Root.run("input keyevent " + code);
        return true;
    }

    /** shell input text 只支持 ASCII；含非 ASCII 时返回 false，调用方改走剪贴板粘贴。 */
    public static boolean text(String s) {
        if (s == null || s.isEmpty()) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < 0x20 || c > 0x7e) return false;
        }
        // shell 单引号内只可能出现单引号本身，用 '\'' 结束-转义-重开
        String esc = s.replace("'", "'\\''").replace(" ", "%s");
        Root.run("input text '" + esc + "'");
        return true;
    }

    /** 中文/任意 Unicode：写系统剪贴板 + KEYCODE_PASTE，等价于 scrcpy 的粘贴路径。 */
    public static boolean paste(String s) {
        if (s == null || s.isEmpty() || !setClipboard(s)) return false;
        Root.run("input keyevent 279");   // KEYCODE_PASTE
        return true;
    }

    public static boolean pinch(float cx, float cy, float d1, float d2, float angle, int w, int h) {
        return helperOk("pinch " + cx + " " + cy + " " + d1 + " " + d2 + " "
                + angle + " " + w + " " + h);
    }

    public static boolean scrollTwo(float cx, float cy, float dy, int w, int h) {
        return helperOk("scroll2 " + cx + " " + cy + " " + dy + " " + w + " " + h);
    }

    public static boolean setClipboard(String text) {
        if (text == null) return false;
        String b64 = Base64.encodeToString(text.getBytes(StandardCharsets.UTF_8), Base64.NO_WRAP);
        return helperOk("clipset " + b64);
    }

    public static String getClipboard() {
        // ClipboardService.getPrimaryClip 会校验「调用 uid 是否拥有传入的包名」，
        // root(uid=0) 名下没有任何包，直接读会抛 SecurityException。降到 shell(uid=2000)
        // 并以 com.android.shell 身份访问即可；多指/写入仍走 root，无需降权。
        String apk = Root.apkPath();
        if (apk == null || apk.isEmpty()) return null;
        String inner = "CLASSPATH=" + apk
                + " app_process /system/bin com.padrelay.agent.RootInject clipget";
        String out = Root.exec("su 2000 -c '" + inner + "'");
        int i = out.indexOf("CLIP:");
        if (i < 0) return null;
        String b64 = out.substring(i + 5).trim().split("\\s+")[0];
        try {
            return new String(Base64.decode(b64, Base64.DEFAULT), StandardCharsets.UTF_8);
        } catch (Exception e) {
            return null;
        }
    }

    /** 调 RootInject helper；返回 "" 表示 APK 路径未初始化或 su 不可用，调用方回落无障碍。 */
    private static String helper(String args) {
        String apk = Root.apkPath();
        if (apk == null || apk.isEmpty()) return "";
        return Root.exec("CLASSPATH=" + apk
                + " app_process /system/bin com.padrelay.agent.RootInject " + args);
    }

    private static boolean helperOk(String args) {
        return helper(args).contains("OK");
    }
}
