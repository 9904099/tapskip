package app.tapskip.demo;

import android.graphics.Bitmap;
import android.net.Uri;
import android.net.http.SslError;
import android.os.SystemClock;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.webkit.*;
import org.json.JSONObject;
import java.io.*;
import java.util.UUID;

/** A port is transferred only to the committed top document of the configured origin. */
final class DemoPage extends WebView {
    final Origin origin;
    private final MainActivity host;
    private WebMessagePort channel;
    private long gesture = -10000;
    private int generation;
    private boolean closed;

    DemoPage(MainActivity host, Origin origin) {
        super(host);
        this.host = host;
        this.origin = origin;
        setFilterTouchesWhenObscured(true);
        setSaveEnabled(false);
        WebSettings settings = getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setDomStorageEnabled(true);
        settings.setAllowFileAccess(false);
        settings.setAllowContentAccess(false);
        settings.setAllowFileAccessFromFileURLs(false);
        settings.setAllowUniversalAccessFromFileURLs(false);
        settings.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        settings.setGeolocationEnabled(false);
        settings.setSupportMultipleWindows(true); // WebChromeClient denies new windows.
        settings.setJavaScriptCanOpenWindowsAutomatically(false);
        settings.setCacheMode(WebSettings.LOAD_NO_CACHE);
        CookieManager.getInstance().setAcceptThirdPartyCookies(this, false);
        ServiceWorkerController.getInstance().getServiceWorkerWebSettings().setBlockNetworkLoads(true);
        setDownloadListener((url, agent, content, mime, size) -> {});
        setWebChromeClient(new WebChromeClient() {
            @Override public void onPermissionRequest(PermissionRequest request) { request.deny(); }
        });
        setWebViewClient(new WebViewClient() {
            @Override public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
                return !request.isForMainFrame() || !origin.accepts(request.getUrl().toString());
            }

            @Override public WebResourceResponse shouldInterceptRequest(WebView view, WebResourceRequest request) {
                if (origin.accepts(request.getUrl().toString())) return null;
                return new WebResourceResponse("text/plain", "UTF-8", 403, "Blocked", null,
                        new ByteArrayInputStream(new byte[0]));
            }

            @Override public void onPageStarted(WebView view, String url, Bitmap icon) {
                detachPort();
                if (!origin.accepts(url)) fail();
            }

            @Override public void onPageFinished(WebView view, String url) {
                if (closed || channel != null || !origin.accepts(url) || !origin.accepts(getUrl())) return;
                connect();
            }

            @Override public void onReceivedSslError(WebView view, SslErrorHandler handler, SslError error) {
                handler.cancel();
                fail();
            }

            @Override public void onReceivedError(WebView view, WebResourceRequest request, WebResourceError error) {
                if (request.isForMainFrame()) fail();
            }

            @Override public void onReceivedHttpError(WebView view, WebResourceRequest request, WebResourceResponse response) {
                if (request.isForMainFrame()) fail();
            }

            @Override public boolean onRenderProcessGone(WebView view, RenderProcessGoneDetail detail) {
                closed = true;
                host.pageFailed(DemoPage.this);
                return true;
            }
        });
    }

    private void fail() {
        if (closed) return;
        closed = true;
        detachPort();
        post(() -> host.pageFailed(this));
    }

    @Override public boolean onTouchEvent(MotionEvent e) {
        if (e.getActionMasked() == MotionEvent.ACTION_UP) gesture = e.getEventTime();
        return super.onTouchEvent(e);
    }

    @Override public boolean onKeyUp(int code, KeyEvent e) {
        if (code == KeyEvent.KEYCODE_ENTER || code == KeyEvent.KEYCODE_SPACE) gesture = e.getEventTime();
        return super.onKeyUp(code, e);
    }

    private void connect() {
        String ticket = UUID.randomUUID().toString();
        StringBuilder js = new StringBuilder();
        try (BufferedReader in = new BufferedReader(new InputStreamReader(host.getAssets().open("bridge.js"), "UTF-8"))) {
            String line;
            while ((line = in.readLine()) != null) js.append(line).append('\n');
        } catch (IOException e) { return; } // Viewing works without the bridge.
        int expected = ++generation;
        evaluateJavascript(js.toString().replace("TICKET", JSONObject.quote(ticket))
                .replace("ORIGIN", JSONObject.quote(origin.value)), ready -> {
            if (closed || generation != expected || !"true".equals(ready) || !origin.accepts(getUrl())) return;
            WebMessagePort[] ports = createWebMessageChannel();
            channel = ports[0];
            channel.setWebMessageCallback(new WebMessagePort.WebMessageCallback() {
                @Override public void onMessage(WebMessagePort port, WebMessage message) {
                    if (port != channel || !trusted()) return;
                    String data = message.getData();
                    if ("start".equals(data) || "start:avc".equals(data)) {
                        boolean tapped = SystemClock.uptimeMillis() - gesture <= 2500;
                        gesture = -10000;
                        host.requestShare(tapped, "start:avc".equals(data));
                    } else if ("stop".equals(data)) host.end("页面已停止分享");
                    else if (data.startsWith("sys:")) input(data.substring(4));
                    else if ("input-status".equals(data)) {
                        send("input-ready:" + (TapInputService.available() ? "1" : "0"));
                    }
                    else if ("alive".equals(data) || "ack".equals(data) || "ack:avc".equals(data)) host.pulse(data);
                }
            });
            postWebMessage(new WebMessage(ticket, new WebMessagePort[]{ports[1]}), Uri.parse(origin.value));
        });
    }

    boolean trusted() { return !closed && channel != null && origin.accepts(getUrl()); }

    private void input(String data) {
        if (!trusted()) return;
        try {
            JSONObject payload = new JSONObject(data);
            String id = payload.getString("id");
            String token = payload.optString("token", "");
            JSONObject event = payload.getJSONObject("event");
            // Release must still succeed when focus or foreground was just
            // lost; otherwise a held key/gesture would survive the session.
            if ("release".equals(event.optString("action"))) {
                TapInputService.disarm();
                return;
            }
            if (!host.inputForeground()) return;
            if (id.isEmpty() || token.isEmpty() || !TapInputService.available()) return;
            int[] size = host.screenSize();
            TapInputService.arm(id, token, System.currentTimeMillis());
            TapInputService.apply(id, token, event, size[0], size[1]);
        } catch (Exception ignored) { }
    }

    boolean send(String data) {
        if (!trusted()) return false;
        try { channel.postMessage(new WebMessage(data)); return true; }
        catch (IllegalStateException ex) { return false; }
    }

    private void detachPort() {
        generation++;
        gesture = -10000;
        if (channel != null) {
            channel.close();
            channel = null;
            host.end("页面已关闭");
        }
    }

    void closePage() {
        closed = true;
        detachPort();
        destroy();
    }
}
