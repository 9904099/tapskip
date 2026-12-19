package com.padrelay.agent;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.graphics.Color;
import android.os.Build;
import android.os.Bundle;
import android.view.Window;
import android.view.WindowManager;
import android.webkit.WebChromeClient;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;

/**
 * 远控画面页：直接复用服务端 Web 前端（MSE H.264 / 无 MSE 时 JPEG 快照降级）。
 * 主界面点击设备时把设备 ID 传进来，URL 带上 session 与 device，页面自动登录并 attach。
 */
public class ControlActivity extends Activity {
    private WebView web;

    @SuppressLint("SetJavaScriptEnabled")
    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        // 系统标题栏（HarmonyOS 会把 activity label 渲染成一大块「PadRelay 远控」）
        // 必须彻底去掉，WebView 才能从状态栏下方一直铺到屏底。主题已在 Manifest 指定，
        // 这里再显式关一次 FEATURE_NO_TITLE，兼容会覆盖主题的部分 EMUI/HarmonyOS 版本。
        requestWindowFeature(Window.FEATURE_NO_TITLE);
        getWindow().setStatusBarColor(Color.BLACK);
        getWindow().setNavigationBarColor(Color.BLACK);
        // 让画面延伸到刘海两侧（网页用 viewport-fit=cover + safe-area-inset 自行避让）
        if (Build.VERSION.SDK_INT >= 28) {
            WindowManager.LayoutParams lp = getWindow().getAttributes();
            lp.layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
            getWindow().setAttributes(lp);
        }
        web = new WebView(this);
        web.setBackgroundColor(Color.BLACK);
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setMediaPlaybackRequiresUserGesture(false);
        s.setUseWideViewPort(true);
        s.setLoadWithOverviewMode(true);
        web.setWebChromeClient(new WebChromeClient());
        web.setWebViewClient(new WebViewClient());
        setContentView(web);
        String device = getIntent() == null ? null : getIntent().getStringExtra("device");
        web.loadUrl(new Prefs(this).controlPage(device));
    }

    @Override public void onBackPressed() {
        if (web.canGoBack()) web.goBack();
        else super.onBackPressed();
    }

    @Override protected void onDestroy() {
        if (web != null) web.destroy();
        super.onDestroy();
    }
}
