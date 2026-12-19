package com.padrelay.agent;

import android.util.Log;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * 持有常驻 root 注入进程（{@link RootInject} 的 stream 模式）。
 *
 * 所有方法都必须在后台线程调用：启动 su + app_process 要几百毫秒，
 * 放到主线程 Handler 上会让每一次点击都卡住整个 App。
 * send() 自带一次重连重试，进程被系统回收后可以自愈。
 */
public final class RootStream {
    private static final Object LOCK = new Object();
    private static Process proc;
    private static Socket sock;
    private static OutputStream out;
    private static boolean alive;

    private RootStream() {}

    /** 服务启动时在后台预热一次，避免第一次点击承担进程启动开销。 */
    public static void warmup() {
        synchronized (LOCK) {
            if (!alive) startLocked();
        }
    }

    /** 写一条指令；失败时自动重建通道并重试一次。 */
    public static boolean send(String line) {
        synchronized (LOCK) {
            if (!alive && !startLocked()) return false;
            if (writeLocked(line)) return true;
            closeLocked();
            if (!startLocked()) return false;
            return writeLocked(line);
        }
    }

    /** 供遥测判断实时注入是否生效。 */
    public static boolean isAlive() {
        synchronized (LOCK) { return alive; }
    }

    /** 服务销毁时收掉子进程，别留下常驻 root 进程。 */
    public static void shutdown() {
        synchronized (LOCK) { closeLocked(); }
    }

    private static boolean writeLocked(String line) {
        try {
            out.write((line + "\n").getBytes(StandardCharsets.US_ASCII));
            out.flush();
            return true;
        } catch (IOException e) {
            return false;
        }
    }

    private static boolean startLocked() {
        String apk = Root.apkPath();
        if (apk == null || apk.isEmpty()) return false;
        Process p = null;
        try {
            String inner = "CLASSPATH=" + apk
                    + " app_process /system/bin com.padrelay.agent.RootInject stream";
            p = Runtime.getRuntime().exec(new String[]{"su", "-c", inner});
            final BufferedReader helloReader = new BufferedReader(
                    new InputStreamReader(p.getInputStream(), StandardCharsets.UTF_8));
            drain(new BufferedReader(new InputStreamReader(p.getErrorStream(), StandardCharsets.UTF_8)));
            // helper 启动失败时可能永远不输出；4 秒后销毁进程让 readLine 抛错返回。
            final Process fp = p;
            final AtomicBoolean done = new AtomicBoolean(false);
            Thread watchdog = new Thread(() -> {
                try { Thread.sleep(4000); } catch (InterruptedException ignored) {}
                if (!done.get()) { try { fp.destroy(); } catch (Exception ignored) {} }
            }, "padrelay-root-watchdog");
            watchdog.setDaemon(true);
            watchdog.start();

            // ROM 可能在 PORT 之前往 stdout 塞系统日志（老 MIUI 的 CDS/DNS 行）。
            // 循环跳过杂讯行，只认 "PORT n" 作为握手，避免误判成启动失败。
            String hello = null;
            try {
                String line;
                while ((line = helloReader.readLine()) != null) {
                    if (line.startsWith("PORT ")) { hello = line; break; }
                    if (!line.isEmpty()) Log.i("PadRelay", "root-helper: " + line);
                }
            } finally { done.set(true); }

            if (hello == null) {
                Log.w("PadRelay", "root-helper start failed: no PORT handshake");
                helloReader.close();
                try { p.destroy(); } catch (Exception ignored) {}
                return false;
            }
            drain(helloReader);
            int port = Integer.parseInt(hello.substring(5).trim());
            sock = new Socket();
            sock.connect(new InetSocketAddress(
                    java.net.InetAddress.getByAddress(new byte[]{127, 0, 0, 1}), port), 3000);
            sock.setTcpNoDelay(true);
            proc = p;
            out = sock.getOutputStream();
            // 上一个进程可能留下了没抬起来的手指，新进程先补一个 UP 清状态。
            if (!writeLocked("u")) throw new IOException("root helper did not accept initial release");
            alive = true;
            Log.i("PadRelay", "root-helper connected on 127.0.0.1:" + port);
            return true;
        } catch (Exception e) {
            Log.w("PadRelay", "root-helper start error: " + e);
            if (p != null) { try { p.destroy(); } catch (Exception ignored) {} }
            closeLocked();
            return false;
        }
    }

    private static void closeLocked() {
        alive = false;
        try { if (out != null) out.close(); } catch (Exception ignored) {}
        try { if (sock != null) sock.close(); } catch (Exception ignored) {}
        try { if (proc != null) proc.destroy(); } catch (Exception ignored) {}
        out = null;
        sock = null;
        proc = null;
    }

    private static void drain(final BufferedReader reader) {
        Thread t = new Thread(() -> {
            try (BufferedReader r = reader) {
                String line;
                while ((line = r.readLine()) != null) {
                    if (!line.isEmpty()) Log.i("PadRelay", "root-helper: " + line);
                }
            } catch (IOException ignored) {}
        }, "padrelay-root-drain");
        t.setDaemon(true);
        t.start();
    }
}
