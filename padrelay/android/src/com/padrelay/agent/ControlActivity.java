package com.padrelay.agent;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.database.Cursor;
import android.graphics.Color;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.OpenableColumns;
import android.util.Base64;
import android.view.DragEvent;
import android.view.View;
import android.view.Window;
import android.view.WindowManager;
import android.webkit.JavascriptInterface;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;

import org.json.JSONObject;

import java.io.InputStream;

/**
 * 远控画面页：直接复用服务端 Web 前端（MSE H.264 / 无 MSE 时 JPEG 快照降级），
 * 并提供 Android 原生双向剪贴板桥接、系统文件选择器与分屏/悬浮窗目标位置拖放投递。
 */
public class ControlActivity extends Activity {
    private static final int REQ_PICK_FILES = 9101;
    private WebView web;
    private ValueCallback<Uri[]> pendingFiles;
    private volatile String lastClipWritten = "";

    public final class NativeBridge {
        @JavascriptInterface
        public String getClipboard() {
            return readPrimaryClipText();
        }

        @JavascriptInterface
        public void setClipboard(String text) {
            final String val = text == null ? "" : text;
            lastClipWritten = val;
            runOnUiThread(() -> {
                try {
                    ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
                    if (cm != null) {
                        cm.setPrimaryClip(ClipData.newPlainText("PadRelay", val));
                    }
                } catch (Exception ignored) {}
            });
        }
    }

    @SuppressLint({"SetJavaScriptEnabled", "JavascriptInterface"})
    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        requestWindowFeature(Window.FEATURE_NO_TITLE);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        getWindow().setStatusBarColor(Color.BLACK);
        getWindow().setNavigationBarColor(Color.BLACK);
        if (Build.VERSION.SDK_INT >= 28) {
            WindowManager.LayoutParams lp = getWindow().getAttributes();
            lp.layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
            getWindow().setAttributes(lp);
        }
        web = new WebView(this);
        web.setBackgroundColor(Color.BLACK);
        web.setLayerType(View.LAYER_TYPE_HARDWARE, null);
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setMediaPlaybackRequiresUserGesture(false);
        s.setUseWideViewPort(true);
        s.setLoadWithOverviewMode(true);
        web.addJavascriptInterface(new NativeBridge(), "PadRelayNative");
        web.setWebChromeClient(new WebChromeClient() {
            @Override
            public boolean onShowFileChooser(WebView webView, ValueCallback<Uri[]> filePathCallback,
                                             FileChooserParams fileChooserParams) {
                if (pendingFiles != null) {
                    pendingFiles.onReceiveValue(null);
                }
                pendingFiles = filePathCallback;
                try {
                    Intent pick = new Intent(Intent.ACTION_GET_CONTENT);
                    pick.addCategory(Intent.CATEGORY_OPENABLE);
                    pick.setType("*/*");
                    pick.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
                    startActivityForResult(Intent.createChooser(pick, "选择要投递的文件"), REQ_PICK_FILES);
                    return true;
                } catch (Exception e) {
                    pendingFiles = null;
                    return false;
                }
            }
        });
        web.setWebViewClient(new WebViewClient());
        web.setOnDragListener(this::handleNativeFileDrop);
        setContentView(web);
        String device = getIntent() == null ? null : getIntent().getStringExtra("device");
        web.loadUrl(new Prefs(this).controlPage(device));
    }

    @Override public void onWindowFocusChanged(boolean hasFocus) {
        super.onWindowFocusChanged(hasFocus);
        if (hasFocus && web != null) {
            String txt = readPrimaryClipText();
            if (txt != null && !txt.isEmpty() && !txt.equals(lastClipWritten)) {
                evalJs("window.__padrelayOnNativeClipboard && window.__padrelayOnNativeClipboard("
                        + JSONObject.quote(txt) + ")");
            }
        }
    }

    private String readPrimaryClipText() {
        try {
            ClipboardManager cm = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
            if (cm == null || !cm.hasPrimaryClip()) return "";
            ClipData cd = cm.getPrimaryClip();
            if (cd == null || cd.getItemCount() == 0) return "";
            CharSequence cs = cd.getItemAt(0).coerceToText(this);
            return cs == null ? "" : cs.toString();
        } catch (Exception e) {
            return "";
        }
    }

    private boolean handleNativeFileDrop(View v, DragEvent ev) {
        int action = ev.getAction();
        if (action == DragEvent.ACTION_DRAG_STARTED) {
            return true;
        }
        if (action != DragEvent.ACTION_DROP) {
            return true;
        }
        ClipData clip = ev.getClipData();
        if (clip == null || clip.getItemCount() == 0) return false;
        if (Build.VERSION.SDK_INT >= 24) {
            try { requestDragAndDropPermissions(ev); } catch (Exception ignored) {}
        }
        float density = getResources().getDisplayMetrics().density;
        final float cssX = ev.getX() / Math.max(0.5f, density);
        final float cssY = ev.getY() / Math.max(0.5f, density);

        for (int i = 0; i < clip.getItemCount(); i++) {
            ClipData.Item item = clip.getItemAt(i);
            final Uri uri = item.getUri();
            if (uri != null) {
                final int seq = i;
                new Thread(() -> streamDroppedUri(uri, seq, cssX, cssY), "padrelay-drop").start();
            } else if (item.getText() != null) {
                String txt = item.getText().toString();
                if (!txt.isEmpty()) {
                    evalJs("window.__padrelayOnNativeClipboard && window.__padrelayOnNativeClipboard("
                            + JSONObject.quote(txt) + ")");
                }
            }
        }
        return true;
    }

    private void streamDroppedUri(Uri uri, int seq, float cssX, float cssY) {
        String name = "dropped-file";
        long size = 0;
        try (Cursor c = getContentResolver().query(uri, null, null, null, null)) {
            if (c != null && c.moveToFirst()) {
                int ni = c.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                int si = c.getColumnIndex(OpenableColumns.SIZE);
                if (ni >= 0 && !c.isNull(ni)) name = c.getString(ni);
                if (si >= 0 && !c.isNull(si)) size = c.getLong(si);
            }
        } catch (Exception ignored) {}

        final String dropId = "ad_" + System.currentTimeMillis() + "_" + seq;
        final String qId = JSONObject.quote(dropId);
        final String qName = JSONObject.quote(name);
        evalJs("window.__padrelayAndroidDropBegin && window.__padrelayAndroidDropBegin("
                + qId + "," + qName + "," + size + "," + cssX + "," + cssY + ")");

        byte[] buf = new byte[128 * 1024];
        try (InputStream in = getContentResolver().openInputStream(uri)) {
            if (in != null) {
                int n;
                while ((n = in.read(buf)) > 0) {
                    String b64 = Base64.encodeToString(buf, 0, n, Base64.NO_WRAP);
                    evalJs("window.__padrelayAndroidDropChunk && window.__padrelayAndroidDropChunk("
                            + qId + ",\"" + b64 + "\")");
                }
            }
            evalJs("window.__padrelayAndroidDropEnd && window.__padrelayAndroidDropEnd(" + qId + ")");
        } catch (Exception ignored) {}
    }

    private void evalJs(final String script) {
        runOnUiThread(() -> {
            if (web != null) web.evaluateJavascript(script, null);
        });
    }

    @Override protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        if (requestCode == REQ_PICK_FILES) {
            ValueCallback<Uri[]> cb = pendingFiles;
            pendingFiles = null;
            if (cb == null) return;
            if (resultCode != RESULT_OK || data == null) {
                cb.onReceiveValue(null);
                return;
            }
            if (data.getClipData() != null && data.getClipData().getItemCount() > 0) {
                int count = data.getClipData().getItemCount();
                Uri[] uris = new Uri[count];
                for (int i = 0; i < count; i++) {
                    uris[i] = data.getClipData().getItemAt(i).getUri();
                }
                cb.onReceiveValue(uris);
            } else if (data.getData() != null) {
                cb.onReceiveValue(new Uri[]{data.getData()});
            } else {
                cb.onReceiveValue(null);
            }
            return;
        }
        super.onActivityResult(requestCode, resultCode, data);
    }

    @Override public void onBackPressed() {
        if (web != null && web.canGoBack()) web.goBack();
        else super.onBackPressed();
    }

    @Override protected void onDestroy() {
        if (pendingFiles != null) {
            pendingFiles.onReceiveValue(null);
            pendingFiles = null;
        }
        if (web != null) web.destroy();
        super.onDestroy();
    }
}
