package com.padrelay.agent;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;

/** 控制端主界面用的极简 HTTP 客户端。必须在子线程调用。 */
public final class Http {
    public static final class Result {
        public final int code;
        public final String body;
        Result(int code, String body) { this.code = code; this.body = body; }
        public boolean ok() { return code >= 200 && code < 300; }
    }

    private Http() {}

    /**
     * 连接层失败（code=0，例如某些 CDN 节点 80 端口丢包）时自动换一次协议：
     * 明文 http -> TLS https，或反过来兼容只开了 http 的自建中继。
     * 拿到任何 HTTP 响应（含 401 / 500）都立即返回，不做无谓重试。
     */
    public static Result request(String url, String method, String json) {
        Result r = once(url, method, json);
        if (r.code != 0) return r;
        String alt = alternate(url);
        if (alt == null) return r;
        Result retry = once(alt, method, json);
        if (retry.code != 0) return retry;
        return new Result(0, "连接失败（HTTP / HTTPS 双线路均不可达）");
    }

    /** 只对无显式端口的域名互换协议；带端口 / IP / localhost 不动。 */
    private static String alternate(String url) {
        try {
            URL u = new URL(url);
            if (u.getPort() > 0) return null;
            String h = u.getHost();
            if (h == null || h.matches("\\d+\\.\\d+\\.\\d+\\.\\d+")) return null;
            if ("localhost".equalsIgnoreCase(h)) return null;
            String scheme = "https".equalsIgnoreCase(u.getProtocol()) ? "http" : "https";
            return new URL(scheme, u.getHost(), u.getFile()).toString();
        } catch (Exception e) {
            return null;
        }
    }

    private static Result once(String url, String method, String json) {
        return onceFollow(url, method, json, 2);
    }

    private static Result onceFollow(String url, String method, String json, int redirectsLeft) {
        HttpURLConnection c = null;
        try {
            c = open(url, method, 5000, 8000);
            c.setInstanceFollowRedirects(false);
            if (json != null) {
                c.setDoOutput(true);
                c.setRequestProperty("Content-Type", "application/json; charset=utf-8");
                try (OutputStream out = c.getOutputStream()) {
                    out.write(json.getBytes(StandardCharsets.UTF_8));
                }
            }
            int code = c.getResponseCode();
            if (redirectsLeft > 0 && (code == 301 || code == 302 || code == 307 || code == 308)) {
                String loc = c.getHeaderField("Location");
                if (loc != null && !loc.isEmpty()) {
                    String nextUrl = new URL(new URL(url), loc).toString();
                    c.disconnect();
                    c = null;
                    return onceFollow(nextUrl, method, json, redirectsLeft - 1);
                }
            }
            InputStream in = code >= 400 ? c.getErrorStream() : c.getInputStream();
            String body = in == null ? "" : new String(readBody(in), StandardCharsets.UTF_8);
            return new Result(code, body);
        } catch (Exception e) {
            return new Result(0, e.getClass().getSimpleName() + ": " + e.getMessage());
        } finally {
            if (c != null) c.disconnect();
        }
    }

    private static HttpURLConnection open(String url, String method, int connectMs, int readMs) throws IOException {
        HttpURLConnection c = (HttpURLConnection) new URL(url).openConnection();
        TlsCompat.configure(c);
        c.setRequestMethod(method);
        c.setConnectTimeout(connectMs);
        c.setReadTimeout(readMs);
        c.setUseCaches(false);
        return c;
    }

    private static byte[] readBody(InputStream input) throws IOException {
        try (InputStream in = input) {
            ByteArrayOutputStream body = new ByteArrayOutputStream();
            byte[] buf = new byte[8192];
            int n;
            while ((n = in.read(buf)) != -1) body.write(buf, 0, n);
            return body.toByteArray();
        }
    }

    public static Result post(String base, String path, String json) {
        return request(base + path, "POST", json);
    }

    public static Result get(String base, String path) {
        return request(base + path, "GET", null);
    }

    /** 取缩略图 JPEG，保留独立读取超时，非 200 时返回 null。 */
    public static byte[] getBytes(String base, String path) {
        HttpURLConnection c = null;
        try {
            c = open(base + path, "GET", 6000, 9000);
            return c.getResponseCode() == 200 ? readBody(c.getInputStream()) : null;
        } catch (Exception e) {
            return null;
        } finally {
            if (c != null) c.disconnect();
        }
    }
}
