package com.padrelay.agent;

import android.util.Base64;
import android.util.Log;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.Collections;
import java.util.concurrent.ArrayBlockingQueue;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.RejectedExecutionException;
import java.util.concurrent.ThreadPoolExecutor;
import java.util.concurrent.TimeUnit;

import javax.net.ssl.SNIHostName;
import javax.net.ssl.SSLParameters;
import javax.net.ssl.SSLSocket;
import javax.net.ssl.SSLSocketFactory;

/** 极简 WebSocket 客户端：ws/wss、掩码帧、ping/pong、分片读。零第三方依赖。 */
public class WsClient {
    public interface Listener {
        void onOpen();
        void onText(String text);
        void onClosed(String reason);
    }

    private static final String TAG = "PadRelay";

    private final String url;
    private final Listener listener;
    private final SecureRandom rnd = new SecureRandom();
    private final Object writeLock = new Object();

    // 所有 socket 写必须离开主线程：register / heartbeat / touch / snapshot
    // 都是从 Handler(main) 发起的，直接写会触发 NetworkOnMainThreadException。
    // 有界队列 + 丢弃最旧，避免网络卡住时视频帧无限堆积导致 OOM。
    private final ExecutorService writer = new ThreadPoolExecutor(
            1, 1, 0L, TimeUnit.MILLISECONDS,
            new ArrayBlockingQueue<Runnable>(256),
            r -> {
                Thread t = new Thread(r, "padrelay-ws-write");
                t.setDaemon(true);
                return t;
            },
            new ThreadPoolExecutor.DiscardOldestPolicy());

    private volatile boolean running;
    // 最近一次从服务端读到数据的时间（含 ping/pong）。AgentService 的看门狗用它
    // 识别「socket 还在但链路已经僵死」的半开连接，不能只看 running 标志。
    private volatile long lastRxAt;
    private Socket socket;
    private InputStream in;
    private OutputStream out;
    private Thread thread;

    public WsClient(String url, Listener listener) {
        this.url = url;
        this.listener = listener;
    }

    public boolean isRunning() { return running; }

    /** 最近一次收到服务端帧的时间戳；从未收到则返回 0。 */
    public long lastReceiveAt() { return lastRxAt; }

    public void connect() {
        if (running) return;
        thread = new Thread(this::run, "padrelay-ws");
        thread.setDaemon(true);
        thread.start();
    }

    public void close() {
        running = false;
        Socket s = socket;
        if (s != null) { try { s.close(); } catch (IOException ignored) {} }
    }

    private void run() {
        String reason = "closed";
        try {
            URI u = new URI(url);
            if (!openAndHandshake(u, true)) {
                throw new IOException("upgrade handshake did not complete");
            }
            running = true;
            lastRxAt = System.currentTimeMillis();
            Log.i(TAG, "ws upgrade ok");
            listener.onOpen();
            readLoop();
        } catch (Exception e) {
            reason = e.getClass().getSimpleName() + ": " + e.getMessage();
            Log.e(TAG, "ws failed: " + reason, e);
        } finally {
            Log.i(TAG, "ws closed: " + reason);
            running = false;
            writer.shutdownNow();
            Socket s = socket;
            if (s != null) { try { s.close(); } catch (IOException ignored) {} }
            socket = null;
            listener.onClosed(reason);
        }
    }

    private boolean openAndHandshake(URI u, boolean allowUpgradeRedirect) throws Exception {
        Log.i(TAG, "ws connecting url=" + u);
        boolean tls = "wss".equalsIgnoreCase(u.getScheme()) || "https".equalsIgnoreCase(u.getScheme());
        int port = u.getPort() > 0 ? u.getPort() : (tls ? 443 : 80);
        String host = u.getHost();
        Socket s;
        if (tls) {
            s = TlsCompat.connectSocket(host, port, 8000);
        } else {
            s = new Socket();
            s.connect(new InetSocketAddress(host, port), 8000);
        }
        s.setSoTimeout(45000);
        // 低延迟三件套（scrcpy/QtScrcpy 的 tcp_nodelay/socket_buffer_size 同款）：
        // 1) TCP_NODELAY 关掉 Nagle，触摸和视频小包立刻发出去，不再攒 40ms
        // 2) keepalive 让半死连接能被内核探测掉
        // 3) 放大收发缓冲，弱网下减少队头阻塞导致的卡顿
        try {
            s.setTcpNoDelay(true);
            s.setKeepAlive(true);
            s.setReceiveBufferSize(512 * 1024);
            s.setSendBufferSize(512 * 1024);
        } catch (Exception ignored) {}
        socket = s;
        in = s.getInputStream();
        out = s.getOutputStream();

        String path = u.getRawPath();
        if (path == null || path.isEmpty()) path = "/";
        if (u.getRawQuery() != null) path += "?" + u.getRawQuery();
        String hostHdr = (tls ? port == 443 : port == 80) ? host : (host + ":" + port);
        byte[] kb = new byte[16];
        rnd.nextBytes(kb);
        String key = Base64.encodeToString(kb, Base64.NO_WRAP);
        String req = "GET " + path + " HTTP/1.1\r\n"
                + "Host: " + hostHdr + "\r\n"
                + "Upgrade: websocket\r\nConnection: Upgrade\r\n"
                + "Sec-WebSocket-Key: " + key + "\r\n"
                + "Sec-WebSocket-Version: 13\r\n\r\n";
        out.write(req.getBytes(StandardCharsets.UTF_8));
        out.flush();
        Log.i(TAG, "ws tcp connected, handshake sent host=" + hostHdr + " path=" + path);

        ByteArrayOutputStream hb = new ByteArrayOutputStream();
        int c;
        while ((c = in.read()) >= 0) {
            hb.write(c);
            byte[] a = hb.toByteArray();
            int n = a.length;
            if (n >= 4 && a[n - 4] == '\r' && a[n - 3] == '\n'
                    && a[n - 2] == '\r' && a[n - 1] == '\n') break;
            if (n > 8192) throw new IOException("handshake too large");
        }
        String head = new String(hb.toByteArray(), StandardCharsets.UTF_8);
        String[] lines = head.split("\r\n");
        String statusLine = lines.length > 0 ? lines[0] : "";
        Log.i(TAG, "ws handshake response=" + statusLine);
        if (!statusLine.startsWith("HTTP/1.1 101")) {
            if (allowUpgradeRedirect && !tls && (statusLine.startsWith("HTTP/1.1 301")
                    || statusLine.startsWith("HTTP/1.1 302")
                    || statusLine.startsWith("HTTP/1.1 307")
                    || statusLine.startsWith("HTTP/1.1 308"))) {
                URI nextUri = resolveWsRedirect(u, lines);
                try { s.close(); } catch (IOException ignored) {}
                socket = null;
                Log.i(TAG, "ws following redirect -> " + nextUri);
                return openAndHandshake(nextUri, false);
            }
            throw new IOException("upgrade rejected: " + statusLine);
        }
        return true;
    }

    private static URI resolveWsRedirect(URI orig, String[] headerLines) throws Exception {
        for (String line : headerLines) {
            if (line.regionMatches(true, 0, "Location:", 0, 9)) {
                String loc = line.substring(9).trim();
                if (!loc.isEmpty()) {
                    URI target = orig.resolve(loc);
                    String sch = target.getScheme();
                    if ("https".equalsIgnoreCase(sch)) sch = "wss";
                    else if ("http".equalsIgnoreCase(sch)) sch = "ws";
                    return new URI(sch, target.getUserInfo(), target.getHost(), target.getPort(),
                            target.getPath(), target.getQuery(), null);
                }
            }
        }
        return new URI("wss", orig.getUserInfo(), orig.getHost(), -1, orig.getPath(), orig.getQuery(), null);
    }

    private void readLoop() throws IOException {
        ByteArrayOutputStream frag = new ByteArrayOutputStream();
        int fragOp = 0;
        while (running) {
            int a = in.read();
            if (a < 0) break;
            lastRxAt = System.currentTimeMillis();
            int b = in.read();
            if (b < 0) break;
            boolean fin = (a & 0x80) != 0;
            int op = a & 0x0F;
            long len = b & 0x7F;
            if (len == 126) len = ((in.read() & 0xFF) << 8) | (in.read() & 0xFF);
            else if (len == 127) {
                long v = 0;
                for (int i = 0; i < 8; i++) v = (v << 8) | (in.read() & 0xFF);
                len = v;
            }
            boolean masked = (b & 0x80) != 0;
            byte[] mask = new byte[4];
            if (masked) readFully(mask, 4);
            if (len < 0 || len > 16L * 1024 * 1024) throw new IOException("bad frame length");
            byte[] p = new byte[(int) len];
            readFully(p, p.length);
            if (masked) for (int i = 0; i < p.length; i++) p[i] ^= mask[i % 4];

            if (op == 0x9) { sendFrame(0xA, p); continue; }
            if (op == 0xA) continue;
            if (op == 0x8) break;
            if (fragOp == 0) fragOp = op;
            frag.write(p);
            if (!fin) continue;
            if (fragOp == 1) {
                listener.onText(new String(frag.toByteArray(), StandardCharsets.UTF_8));
            }
            frag.reset();
            fragOp = 0;
        }
    }

    private void readFully(byte[] buf, int n) throws IOException {
        int off = 0;
        while (off < n) {
            int r = in.read(buf, off, n - off);
            if (r < 0) throw new IOException("eof");
            off += r;
        }
    }

    private void sendFrame(int op, byte[] p) throws IOException {
        synchronized (writeLock) {
            if (out == null) throw new IOException("not connected");
            byte[] mask = new byte[4];
            rnd.nextBytes(mask);
            int n = p.length;
            int hdrLen = (n < 126) ? 6 : (n <= 65535 ? 8 : 14);
            byte[] frame = new byte[hdrLen + n];
            int pos = 0;
            frame[pos++] = (byte) (0x80 | op);
            if (n < 126) {
                frame[pos++] = (byte) (0x80 | n);
            } else if (n <= 65535) {
                frame[pos++] = (byte) (0x80 | 126);
                frame[pos++] = (byte) ((n >> 8) & 0xFF);
                frame[pos++] = (byte) (n & 0xFF);
            } else {
                frame[pos++] = (byte) (0x80 | 127);
                long v = n;
                for (int i = 7; i >= 0; i--) {
                    frame[pos++] = (byte) ((v >>> (8 * i)) & 0xFF);
                }
            }
            frame[pos++] = mask[0];
            frame[pos++] = mask[1];
            frame[pos++] = mask[2];
            frame[pos++] = mask[3];
            byte m0 = mask[0], m1 = mask[1], m2 = mask[2], m3 = mask[3];
            int i = 0;
            for (; i + 3 < n; i += 4) {
                frame[pos + i] = (byte) (p[i] ^ m0);
                frame[pos + i + 1] = (byte) (p[i + 1] ^ m1);
                frame[pos + i + 2] = (byte) (p[i + 2] ^ m2);
                frame[pos + i + 3] = (byte) (p[i + 3] ^ m3);
            }
            for (; i < n; i++) {
                frame[pos + i] = (byte) (p[i] ^ mask[i & 3]);
            }
            out.write(frame);
            out.flush();
        }
    }

    /** 可安全地从主线程调用；返回 true 只表示已排队，不表示对端已收到。 */
    public boolean sendText(String s) {
        if (!running || out == null) {
            Log.w(TAG, "sendText dropped (not connected) len=" + s.length());
            return false;
        }
        final byte[] p = s.getBytes(StandardCharsets.UTF_8);
        return enqueue(1, p);
    }

    public boolean sendBinary(byte[] p) {
        if (!running || out == null) return false;
        return enqueue(2, p);
    }

    private boolean enqueue(final int op, final byte[] p) {
        try {
            writer.execute(() -> {
                try {
                    sendFrame(op, p);
                } catch (Exception e) {
                    Log.e(TAG, "async send failed op=" + op + " len=" + p.length, e);
                }
            });
            return true;
        } catch (RejectedExecutionException e) {
            Log.w(TAG, "writer queue rejected op=" + op);
            return false;
        }
    }
}
