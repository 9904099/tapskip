package com.padrelay.agent;

import android.content.Context;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;

/** root 能力探测与命令执行；root 模式下采集与注入都不需要任何用户授权弹窗。 */
public final class Root {
    private static volatile Boolean available;
    /** 探测失败的时间戳：失败只做短节流，不永久缓存，避免开机时 su 还没就绪就判死。 */
    private static volatile long lastFailAt;
    private static final long FAIL_RETRY_MS = 3000;
    /** 本机 APK 路径，作为 app_process 的 CLASSPATH 加载 RootInject helper。 */
    private static volatile String apkPath;

    private Root() {}

    /** 由 AgentService.onCreate 调用一次，供 root helper 定位自身 classes.dex。 */
    public static void init(Context c) {
        if (apkPath == null) {
            try {
                apkPath = c.getApplicationContext().getPackageCodePath();
            } catch (Exception ignored) {}
        }
    }

    public static String apkPath() { return apkPath; }

    public static boolean available() {
        Boolean b = available;
        if (b != null && b) return true;                 // 成功可永久缓存
        long now = System.currentTimeMillis();
        if (b != null && now - lastFailAt < FAIL_RETRY_MS) return false;
        String id = exec("id");
        b = id != null && id.contains("uid=0");
        available = b;
        if (!b) lastFailAt = now;
        return b;
    }

    public static void reset() { available = null; lastFailAt = 0; }

    /** 只读上次探测结果（null = 还没探测过），给界面显示用，不会触发 su。 */
    public static Boolean known() { return available; }

    public static String exec(String cmd) {
        Process p = null;
        try {
            p = Runtime.getRuntime().exec(new String[]{"su", "-c", cmd});
            ByteArrayOutputStream o = new ByteArrayOutputStream();
            pump(p.getInputStream(), o);
            pump(p.getErrorStream(), o);
            waitQuietly(p, 5000);
            return new String(o.toByteArray(), StandardCharsets.UTF_8);
        } catch (Exception e) {
            return "";
        } finally {
            if (p != null) p.destroy();
        }
    }

    public static byte[] execBinary(String cmd) {
        Process p = null;
        try {
            p = Runtime.getRuntime().exec(new String[]{"su", "-c", cmd});
            ByteArrayOutputStream o = new ByteArrayOutputStream();
            pump(p.getInputStream(), o);
            waitQuietly(p, 5000);
            return o.toByteArray();
        } catch (Exception e) {
            return new byte[0];
        } finally {
            if (p != null) p.destroy();
        }
    }

    public static void run(String cmd) { exec(cmd); }

    /**
     * Process.waitFor(long, TimeUnit) 是 API26 才加入的；Android 6.0 的
     * java.lang.Process 只有无参 waitFor()，直接调用会 NoSuchMethodError 崩进程。
     * 这里用 exitValue() 轮询实现同样语义（pump 已读到流关闭，正常路径立刻返回）。
     */
    private static void waitQuietly(Process p, long timeoutMs) {
        long deadline = System.currentTimeMillis() + timeoutMs;
        while (System.currentTimeMillis() < deadline) {
            try {
                p.exitValue();
                return;
            } catch (IllegalThreadStateException notFinished) {
                try { Thread.sleep(25); }
                catch (InterruptedException e) { Thread.currentThread().interrupt(); return; }
            }
        }
    }

    private static void pump(InputStream in, ByteArrayOutputStream out) throws IOException {
        byte[] b = new byte[8192];
        int n;
        while ((n = in.read(b)) > 0) out.write(b, 0, n);
    }
}
