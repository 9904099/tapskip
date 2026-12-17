package app.tapskip.demo;

import android.Manifest;
import android.app.*;
import android.content.*;
import android.content.pm.PackageManager;
import android.graphics.Color;
import android.media.projection.MediaProjectionManager;
import android.os.*;
import android.text.InputType;
import android.view.*;
import android.webkit.WebView;
import android.widget.*;
import static android.view.ViewGroup.LayoutParams.*;

public final class MainActivity extends Activity {
    private enum Step { IDLE, CONFIRM, NOTIFY, PICK, READY, STARTING, LIVE }
    private Step step = Step.IDLE;
    private final Handler main = new Handler(Looper.getMainLooper());
    private final Runnable expired = () -> end("授权已超时，请重新点击分享");
    private boolean resumed;
    private DemoPage page;
    private TextView status;
    private Button action;
    private AlertDialog dialog;
    private Intent grant;
    private DemoService service;
    private int requestId;
    private boolean waitingAck;
    private boolean preferAVC;
    private long lastPulse;
    private final BroadcastReceiver screenOff = new BroadcastReceiver() {
        @Override public void onReceive(Context context, Intent intent) { end("屏幕已关闭"); }
    };

    @Override public void onCreate(Bundle saved) {
        super.onCreate(saved);
        WebView.setWebContentsDebuggingEnabled(false);
        IntentFilter filter = new IntentFilter(Intent.ACTION_SCREEN_OFF);
        if (Build.VERSION.SDK_INT >= 33) registerReceiver(screenOff, filter, RECEIVER_NOT_EXPORTED);
        else registerReceiver(screenOff, filter);
        home();
    }

    private LinearLayout column() {
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(Color.rgb(245, 248, 252));
        return root;
    }

    private Button button(String label, View.OnClickListener handler) {
        Button b = new Button(this);
        b.setText(label);
        b.setOnClickListener(handler);
        b.setFilterTouchesWhenObscured(true);
        return b;
    }

    private void home() {
        LinearLayout root = column();
        int p = (int)(24 * getResources().getDisplayMetrics().density);
        root.setPadding(p, p, p, p);
        root.setGravity(Gravity.CENTER_VERTICAL);
        TextView title = new TextView(this);
        title.setText("TapSkip  2.0");
        title.setTextColor(Color.rgb(14, 72, 119));
        title.setTextSize(28);
        root.addView(title);
        TextView tip = new TextView(this);
        tip.setText("\n连接自己的协作服务\n\n只填写可信的 HTTPS 站点，不含路径。站点管理者与对端可能看到你主动分享的内容。\n");
        tip.setTextSize(16);
        root.addView(tip);
        EditText input = new EditText(this);
        input.setSingleLine();
        input.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        input.setHint("https://demo.example.org");
        root.addView(input);
        root.addView(button("进入协作", v -> {
            Origin origin;
            try { origin = new Origin(input.getText().toString()); }
            catch (IllegalArgumentException invalid) {
                input.setError("请输入 https://主机名 或 https://主机名:端口");
                return;
            }
            open(origin);
        }));
        root.addView(button("开启系统触控输入服务", v -> TapInputService.requestOpenSettings(this)));
        TextView apps = new TextView(this);
        apps.setText("\n本机应用 · 独立登录、配对和结束会话");
        root.addView(apps);
        root.addView(button("使用 Windows App 连接电脑 ↗", v ->
                openInstalled("com.microsoft.rdc.androidx", "Windows App")));
        root.addView(button("打开原 PadRelay ↗", v ->
                openInstalled("com.padrelay.agent", "PadRelay")));
        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.addView(root);
        setContentView(scroll);
    }

    private void openInstalled(String packageName, String title) {
        if (page != null || step != Step.IDLE) return;
        new AlertDialog.Builder(this).setTitle("打开 " + title + "？")
                .setMessage("仅打开已安装应用的首页。设备、登录与控制权限由该应用独立管理。请在该应用中自行确认与结束。")
                .setNegativeButton("取消", null)
                .setPositiveButton("打开应用", (d, w) -> {
                    if (page != null || step != Step.IDLE || !resumed) return;
                    Intent intent = getPackageManager().getLaunchIntentForPackage(packageName);
                    if (intent != null && intent.getComponent() != null &&
                            packageName.equals(intent.getComponent().getPackageName())) {
                        try { startActivity(intent); return; }
                        catch (ActivityNotFoundException | SecurityException ex) { /* surface the failure below */ }
                    }
                    Toast.makeText(this, "未找到可打开的 " + title + "，请确认本机已安装。", Toast.LENGTH_LONG).show();
                }).show();
    }

    private void open(Origin origin) {
        LinearLayout root = column();
        LinearLayout bar = new LinearLayout(this);
        bar.setGravity(Gravity.CENTER_VERTICAL);
        status = new TextView(this);
        status.setText(origin.value);
        status.setPadding(20, 8, 8, 8);
        bar.addView(status, new LinearLayout.LayoutParams(0, WRAP_CONTENT, 1));
        action = button("退出", v -> leaveOrStop());
        bar.addView(action);
        bar.addView(button("系统输入设置", v -> TapInputService.requestOpenSettings(this)));
        root.addView(bar);
        page = new DemoPage(this, origin);
        root.addView(page, MATCH_PARENT, MATCH_PARENT);
        setContentView(root);
        page.loadUrl(origin.value + "/");
    }

    private void leaveOrStop() {
        if (step != Step.IDLE) end("已手动停止");
        else if (page == null) finish();
        else { closePage(); home(); }
    }

    private void closePage() {
        end("已退出协作");
        if (page == null) return;
        ((ViewGroup)page.getParent()).removeView(page);
        page.closePage();
        page = null;
    }

    void pageFailed(DemoPage source) {
        if (source != page) return;
        closePage();
        home();
        Toast.makeText(this, "连接中断，请检查地址、证书和网络", Toast.LENGTH_LONG).show();
    }

    @Override public void onBackPressed() { leaveOrStop(); }

    private boolean unlocked() {
        return getSystemService(PowerManager.class).isInteractive()
                && !getSystemService(KeyguardManager.class).isKeyguardLocked();
    }

    private boolean visible() {
        return resumed && hasWindowFocus() && unlocked() && page != null && page.isShown() && page.trusted();
    }

    boolean inputForeground() {
        return step == Step.LIVE && visible();
    }

    int[] screenSize() {
        android.util.DisplayMetrics size = getResources().getDisplayMetrics();
        return new int[]{size.widthPixels, size.heightPixels};
    }

    void requestShare(boolean tapped, boolean avc) {
        if (step != Step.IDLE) return;
        if (!tapped || !visible()) {
            page.send("end:请在前台点击分享");
            return;
        }
        preferAVC = avc;
        step = Step.CONFIRM;
        requestId = requestId % 65534 + 1;
        action.setText("取消分享");
        main.postDelayed(expired, 90000);
        dialog = new AlertDialog.Builder(this)
                .setTitle("允许这一次屏幕演示？")
                .setMessage(page.origin.value + "\n\n所选内容会实时发送给此站点的当前会话，可能包含通知和私人信息。请先核对对端，优先选择单个应用。\n\n仅在 TapSkip 前台分享，最长 10 分钟。可随时点顶栏或通知停止。")
                .setNegativeButton("取消", (d, which) -> end("已取消"))
                .setOnCancelListener(d -> end("已取消"))
                .setPositiveButton("继续到系统选择", (d, which) -> {
                    if (step != Step.CONFIRM || !resumed || !unlocked()) { end("授权失效"); return; }
                    if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)
                            != PackageManager.PERMISSION_GRANTED) {
                        step = Step.NOTIFY;
                        requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, requestId);
                    } else pick();
                }).show();
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setFilterTouchesWhenObscured(true);
    }

    @Override public void onRequestPermissionsResult(int code, String[] names, int[] results) {
        super.onRequestPermissionsResult(code, names, results);
        if (step != Step.NOTIFY || code != requestId) return;
        if (results.length != 1 || results[0] != PackageManager.PERMISSION_GRANTED) end("需要启用通知才能分享");
        else pick();
    }

    private void pick() {
        try {
            if (!unlocked() || !DemoService.notificationsEnabled(this)) { end("请解锁并开启分享通知"); return; }
            step = Step.PICK;
            MediaProjectionManager manager = getSystemService(MediaProjectionManager.class);
            startActivityForResult(manager.createScreenCaptureIntent(), requestId);
        } catch (RuntimeException unavailable) { end("此设备未提供系统分享，请继续使用协作功能"); }
    }

    @Override public void onActivityResult(int code, int result, Intent data) {
        super.onActivityResult(code, result, data);
        if (step != Step.PICK || code != requestId) return;
        if (result != RESULT_OK || data == null) { end("系统分享已取消"); return; }
        grant = data;
        step = Step.READY;
        main.removeCallbacks(expired);
        main.postDelayed(expired, 5000);
        startIfReady();
    }

    private void startIfReady() {
        if (step != Step.READY || !visible()) return;
        step = Step.STARTING;
        try { DemoService.launch(this); }
        catch (RuntimeException e) { end("前台演示启动失败"); }
    }

    Intent consumeGrant(DemoService caller) {
        if (step != Step.STARTING || !visible()) { end("分享已失效"); return null; }
        step = Step.LIVE;
        service = caller;
        lastPulse = SystemClock.elapsedRealtime();
        status.setTextColor(Color.rgb(181, 28, 39));
        status.setText("● 正在分享屏幕\n" + page.origin.value);
        action.setText("停止分享");
        main.removeCallbacks(expired);
        Intent result = grant;
        grant = null;
        return result;
    }

    boolean prefersAVC() { return preferAVC; }

    void pulse(String kind) {
        if (step != Step.LIVE) return;
        lastPulse = SystemClock.elapsedRealtime();
        if ("ack".equals(kind)) waitingAck = false;
        if ("ack:avc".equals(kind)) service.ackAvc();
    }

    boolean canShare() {
        return step == Step.LIVE && visible() && SystemClock.elapsedRealtime() - lastPulse < 5000;
    }

    void deliver(int codec, String payload) {
        if (!canShare()) { end("页面已离线或离开前台"); return; }
        if (codec == 1) {
            if (waitingAck) return;
            waitingAck = true;
        }
        if (!page.send(codec + ":" + payload)) end("页面已断开");
    }

    void end(String reason) {
        if (step == Step.IDLE) return;
        TapInputService.disarm();
        step = Step.IDLE;
        main.removeCallbacks(expired);
        grant = null;
        waitingAck = false;
        preferAVC = false;
        if (dialog != null) { dialog.dismiss(); dialog = null; }
        DemoService.cancelPending(this);
        if (service != null) { service.finishShare(); service = null; }
        status.setTextColor(Color.DKGRAY);
        status.setText(page.origin.value);
        action.setText("退出");
        page.send("end:" + reason);
    }

    @Override protected void onResume() { super.onResume(); resumed = true; startIfReady(); }

    @Override public void onWindowFocusChanged(boolean focused) {
        super.onWindowFocusChanged(focused);
        if (focused) startIfReady();
        else if (step == Step.LIVE || step == Step.STARTING) end("窗口失去焦点");
    }

    @Override protected void onPause() {
        resumed = false;
        if (step != Step.PICK && step != Step.NOTIFY) end("已离开前台");
        super.onPause();
    }

    @Override protected void onDestroy() {
        unregisterReceiver(screenOff);
        closePage();
        super.onDestroy();
    }
}
