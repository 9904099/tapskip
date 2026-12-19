package com.padrelay.agent;

import android.app.Activity;
import android.app.AppOpsManager;
import android.content.Context;
import android.content.Intent;
import android.media.projection.MediaProjectionManager;
import android.os.Build;
import android.os.Process;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Color;
import android.graphics.drawable.GradientDrawable;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.text.InputType;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.Iterator;
import java.util.List;
import java.util.Map;

import org.json.JSONArray;
import org.json.JSONObject;

/**
 * 主界面 = 控制端（参考无界趣连）：登录同一账号 → 显示该账号注册上来的设备清单 →
 * 点一台设备进入远控。被控端的所有配置都收进「设置 → 被控端」(SettingsActivity)。
 */
public class MainActivity extends Activity {
    private static final int POLL_MS = 5000;
    private static final int STATUS_MS = 2000;   // 本机被控状态卡片只读静态标志，刷新很便宜
    private static final int REQ_SILENT_CAP = 71;
    // 用时间戳而不是布尔闩锁：投屏被系统回收后必须能再次静默补授权，
    // 老实现里 capRequested 成功后永不复位，采集一旦失效就永久救不回来。
    private long lastCapAt;

    private final Handler handler = new Handler(Looper.getMainLooper());
    private Prefs prefs;
    private LinearLayout loginCard, deviceBox;
    private Ui ui;
    private TextView tvAccount, tvHint, tvCount, tvCountHint;
    private Ui.Pill connPill;
    private View devSection;
    private Button btnRefresh, btnLogout;
    private final List<View> regOnly = new ArrayList<>();
    // 本机（被控端）状态卡片
    private Ui.Pill agentPill;
    private TextView tvAgentSub, tvAgentState;
    private LinearLayout agentRows;
    private Ui.StatusRow rowLink, rowCap, rowA11y;
    private Button btnAgentSetup, btnAgentSettings;
    private boolean listBuilt;          // 设备清单是否已真正渲染过（区别于加载中 / 错误占位）
    private TextView tvUpdate;          // 升级提示条，平时 GONE
    private java.io.File pendingApk;    // 已下载待安装的包
    private boolean updateChecked;
    private EditText etUser, etPass, etPass2, etInvite;
    private Button btnAuth, tabLogin, tabReg;
    private boolean regMode = false, resumed = false, busy = false;

    // ---- 设备墙（参考雷电/小米云手机的缩略图卡片）：每张卡按 id 注册一份
    // 图像槽位，抓图线程回来时按 id 找槽位贴图，避免列表重建后贴错设备。
    private final Map<String, ImageView> thumbViews = new HashMap<>();
    private final Map<String, TextView> thumbPlaceholder = new HashMap<>();
    private final Map<String, Boolean> onlineMap = new HashMap<>();
    private final Map<String, Bitmap> thumbCache = new HashMap<>();
    private final Map<String, Integer> thumbFails = new HashMap<>();
    private String lastSig = "";        // 设备清单签名：没变化就不重建布局，省得滚动跳回顶部
    private long lastThumbAt;
    private int cardH;
    private volatile boolean thumbRunning;

    private final Runnable poll = new Runnable() {
        @Override public void run() {
            if (resumed && !prefs.session().isEmpty() && !busy) loadDevices();
            handler.removeCallbacks(this);
            handler.postDelayed(this, POLL_MS);
        }
    };

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        prefs = new Prefs(this);
        buildUi();
        handleDeployExtras(getIntent());
        // 只要用户打开过一次 App，就把系统持久化任务登记上（幂等）。
        // 之后即使 /su/su.d 失效、开机广播被 MIUI 拦掉，系统也会按周期把服务拉回来。
        if (prefs.configured() && prefs.agentOn()) HealJobService.schedule(this);
        refresh();
    }

    @Override protected void onResume() {
        super.onResume();
        resumed = true;
        refresh();
        ensureProjection();
        ensureAgent();
        checkUpdate(false);
        handler.removeCallbacks(poll);
        handler.postDelayed(poll, 1200);
        handler.removeCallbacks(statusTick);
        handler.postDelayed(statusTick, STATUS_MS);
    }

    @Override protected void onPause() {
        resumed = false;
        handler.removeCallbacks(poll);
        handler.removeCallbacks(statusTick);
        super.onPause();
    }

    /**
     * 静默补投屏授权：只要安装时用 adb 放行了 PROJECT_MEDIA（deploy/install-apk-ng.py 会自动做），
     * createScreenCaptureIntent 就不会弹窗，直接返回结果——用户从此不用再点「允许投屏」。
     * 没放行的设备（比如别人手动装的）就跳过，交回设置页让用户手点一次。
     */
    private void ensureProjection() {
        if (AgentService.projectionReady) return;
        if (System.currentTimeMillis() - lastCapAt < 3000) return;  // 节流，别刷屏
        if (!projectionAppOpAllowed()) return;
        try {
            MediaProjectionManager m = (MediaProjectionManager)
                    getSystemService(Context.MEDIA_PROJECTION_SERVICE);
            if (m == null) return;
            lastCapAt = System.currentTimeMillis();
            startActivityForResult(m.createScreenCaptureIntent(), REQ_SILENT_CAP);
        } catch (Exception ignored) {
        }
    }

    /**
     * MIUI 的 AutoStartManagerService 会拒绝外部 CMD_START 广播（日志里是
     * "Reject RestartService"），只靠广播在开机后拉不起服务。主界面一旦被
     * launcher / 开机脚本唤起，就由前台进程自己把常驻服务拉起来；startService
     * 幂等，已在跑不会重复建连。root 设备配好账号后，开机唤醒一次即无人值守。
     */
    private void ensureAgent() {
        if (!prefs.configured()) return;
        // 只做主控端的手机不该被注册成被控端：用户没点过「启用被控」就不拉。
        if (!prefs.agentOn()) return;
        try {
            Intent i = new Intent(this, AgentService.class);
            i.setAction(AgentService.ACTION_START);
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) startForegroundService(i);
            else startService(i);
        } catch (Exception ignored) {}
    }

    private boolean projectionAppOpAllowed() {
        if (Build.VERSION.SDK_INT < 29) return false;
        try {
            AppOpsManager am = (AppOpsManager) getSystemService(Context.APP_OPS_SERVICE);
            if (am == null) return false;
            // 注意：没有 AppOpsManager.OPSTR_PROJECT_MEDIA 这个常量，字符串就是它
            int mode = am.unsafeCheckOpNoThrow("android:project_media",
                    Process.myUid(), getPackageName());
            if (mode != AppOpsManager.MODE_ALLOWED) return false;
            return getPackageManager().checkPermission(
                    "android.permission.FOREGROUND_SERVICE_MEDIA_PROJECTION",
                    getPackageName()) == 0
                    || Build.VERSION.SDK_INT < 34;
        } catch (Exception e) {
            return false;
        }
    }

    @Override protected void onActivityResult(int req, int res, Intent data) {
        super.onActivityResult(req, res, data);
        if (req != REQ_SILENT_CAP) return;
        if (res != RESULT_OK || data == null) {
            lastCapAt = 0;   // 失败后允许立刻重试
            return;
        }
        Intent i = new Intent(this, AgentService.class);
        i.setAction(AgentService.ACTION_START);
        i.putExtra("projection", data);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) startForegroundService(i);
        else startService(i);
        handler.postDelayed(this::updateAgentCard, 800);
    }

    /** 应用自升级：进前台就查一次 /api/app，有新版自动下好，点提示条即可安装。 */
    private void checkUpdate(boolean manual) {
        if (updateChecked && !manual) return;
        updateChecked = true;
        String base = Updater.baseUrl(prefs.server());
        if (base == null) return;
        Updater.checkAndFetch(this, base, (text, percent, done) -> runOnUiThread(() -> {
            if (text == null) {
                if (manual) ui.toast("已是最新版本");
                return;
            }
            // 「检查更新…」只是过程态，别把它做成一条蓝横幅占着列表顶部
            if (!done && !text.contains("新版本")) return;
            tvUpdate.setText("↑  " + text + "  ▸");
            tvUpdate.setVisibility(View.VISIBLE);
            if (done) {
                java.io.File dir = ApkProvider.updateDir(this);
                java.io.File[] fs = dir.listFiles((d, n) -> n.endsWith(".apk"));
                if (fs != null && fs.length > 0) {
                    java.util.Arrays.sort(fs, (a, b) -> Long.compare(b.lastModified(), a.lastModified()));
                    pendingApk = fs[0];
                }
            }
        }));
    }

    // ---------------------------------------------------------------- UI

    private void buildUi() {
        ui = new Ui(this);
        ui.applyWindow(this);

        LinearLayout page = new LinearLayout(this);
        page.setOrientation(LinearLayout.VERTICAL);
        page.setBackgroundColor(ui.bg);

        // ---- 顶栏：品牌 + 设置
        LinearLayout top = new LinearLayout(this);
        top.setOrientation(LinearLayout.HORIZONTAL);
        top.setGravity(Gravity.CENTER_VERTICAL);
        top.setPadding(ui.dp(16), ui.dp(10), ui.dp(12), ui.dp(10));
        top.setMinimumHeight(ui.dp(60));
        TextView mark = ui.brandMark();
        top.addView(mark, new LinearLayout.LayoutParams(ui.dp(36), ui.dp(36)));
        LinearLayout brandBox = new LinearLayout(this);
        brandBox.setOrientation(LinearLayout.VERTICAL);
        brandBox.setPadding(ui.dp(12), 0, 0, 0);
        brandBox.addView(ui.text("PadRelay", 20, ui.text, true));
        brandBox.addView(ui.text("同一账号 · 我的设备", 12, ui.text3, false));
        top.addView(brandBox, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        Button bSettings = ui.smallButton("设置", Ui.BTN_SECONDARY,
                v -> startActivity(new Intent(this, SettingsActivity.class)));
        top.addView(bSettings, ui.smallLp());
        page.addView(top);

        // ---- 升级提示条：平时 GONE
        tvUpdate = ui.text("", 13, ui.accent, true);
        tvUpdate.setPadding(ui.dp(16), ui.dp(10), ui.dp(16), ui.dp(10));
        tvUpdate.setMinHeight(ui.dp(44));
        tvUpdate.setGravity(Gravity.CENTER_VERTICAL);
        tvUpdate.setVisibility(View.GONE);
        ui.clickable(tvUpdate, ui.rounded(ui.accentSoft, 0, 0), 0, v -> {
            if (pendingApk != null && pendingApk.exists()) {
                if (!Updater.install(this, pendingApk)) {
                    ui.toast("无法拉起安装器，请检查「安装未知应用」权限", true, Toast.LENGTH_LONG);
                }
            } else {
                checkUpdate(true);
            }
        });
        page.addView(tvUpdate);

        // ---- 账号条：连接状态 + 刷新 / 退出
        LinearLayout acctBar = new LinearLayout(this);
        acctBar.setOrientation(LinearLayout.HORIZONTAL);
        acctBar.setGravity(Gravity.CENTER_VERTICAL);
        acctBar.setPadding(ui.dp(16), ui.dp(2), ui.dp(12), ui.dp(2));
        connPill = ui.pill("未登录", ui.text3);
        acctBar.addView(connPill);
        tvAccount = ui.text("", 13, ui.text2, false);
        tvAccount.setSingleLine(true);
        tvAccount.setEllipsize(TextUtils.TruncateAt.END);
        tvAccount.setPadding(ui.dp(8), 0, ui.dp(8), 0);
        acctBar.addView(tvAccount, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        btnRefresh = ui.smallButton("刷新", Ui.BTN_TEXT, v -> loadDevices());
        acctBar.addView(btnRefresh, ui.smallLp());
        btnLogout = ui.smallButton("退出", Ui.BTN_TEXT, v -> logout());
        LinearLayout.LayoutParams llp = ui.smallLp();
        llp.leftMargin = ui.dp(4);
        acctBar.addView(btnLogout, llp);
        page.addView(acctBar);

        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        LinearLayout body = new LinearLayout(this);
        body.setOrientation(LinearLayout.VERTICAL);
        body.setPadding(ui.dp(16), ui.dp(8), ui.dp(16), ui.dp(24));
        scroll.addView(body);
        page.addView(scroll, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, 0, 1));

        // ---- 登录卡片
        loginCard = ui.card();
        loginCard.setPadding(ui.dp(18), ui.dp(20), ui.dp(18), ui.dp(18));
        loginCard.addView(ui.text("登录中继账号", 20, ui.text, true));
        TextView lsub = ui.helper("控制端与被控端使用同一个账号，设备会自动出现在这里。");
        lsub.setPadding(0, ui.dp(4), 0, 0);
        loginCard.addView(lsub);

        // 分段切换：登录 / 注册账号
        LinearLayout tabs = new LinearLayout(this);
        tabs.setOrientation(LinearLayout.HORIZONTAL);
        tabs.setBackground(ui.rounded(ui.surface2, 10, 0));
        tabs.setPadding(ui.dp(4), ui.dp(4), ui.dp(4), ui.dp(4));
        tabLogin = tabButton("登录");
        tabReg = tabButton("注册账号");
        tabLogin.setOnClickListener(v -> setAuthMode(false));
        tabReg.setOnClickListener(v -> setAuthMode(true));
        tabs.addView(tabLogin, new LinearLayout.LayoutParams(0, ui.dp(40), 1));
        LinearLayout.LayoutParams tlp = new LinearLayout.LayoutParams(0, ui.dp(40), 1);
        tlp.leftMargin = ui.dp(4);
        tabs.addView(tabReg, tlp);
        loginCard.addView(tabs, ui.fullWidth(16));

        etUser = ui.field(loginCard, "账号", "", null,
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        etPass = ui.field(loginCard, "密码", "", null,
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        etPass2 = ui.field(loginCard, "确认密码", "", null,
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        etInvite = ui.field(loginCard, "邀请码", "", "服务端要求时才需要填写",
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        // 注册专用的两项：标签、输入框、说明文字一起显隐
        regOnly.add(labelOf(loginCard, etPass2));
        regOnly.add(etPass2);
        regOnly.add(labelOf(loginCard, etInvite));
        regOnly.add(etInvite);
        regOnly.add(loginCard.getChildAt(loginCard.indexOfChild(etInvite) + 1));
        btnAuth = ui.button("登录", Ui.BTN_PRIMARY, v -> auth());
        loginCard.addView(btnAuth, ui.fullWidth(20));
        body.addView(loginCard, ui.cardLp(8));

        // ---- 本机（被控端）状态卡片
        body.addView(buildAgentCard(), ui.cardLp(12));

        // ---- 我的设备
        LinearLayout devHead = new LinearLayout(this);
        devHead.setOrientation(LinearLayout.HORIZONTAL);
        devHead.setGravity(Gravity.CENTER_VERTICAL);
        devHead.setPadding(ui.dp(4), ui.dp(22), ui.dp(4), ui.dp(10));
        tvCount = ui.text("我的设备", 17, ui.text, true);
        devHead.addView(tvCount, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        tvCountHint = ui.text("点设备开始远控", 12, ui.text3, false);
        devHead.addView(tvCountHint);
        devSection = devHead;
        body.addView(devHead);

        deviceBox = new LinearLayout(this);
        deviceBox.setOrientation(LinearLayout.VERTICAL);
        body.addView(deviceBox);

        // 提示跟着内容走（放在 body 里），别用权重把 ScrollView 顶高、把这行甩到屏幕最底部
        tvHint = ui.text("", 12, ui.text3, false);
        tvHint.setPadding(ui.dp(4), ui.dp(16), ui.dp(4), 0);
        tvHint.setLineSpacing(ui.dp(2), 1f);
        tvHint.setText("其他设备在「设置 → 被控端」用同一账号启用后，会自动出现在「我的设备」里。");
        body.addView(tvHint);

        setContentView(page);
        setAuthMode(false);
    }

    /** 本机作为被控端的状态：注册 / 连接 / 投屏授权 / 无障碍，每项不正常时给出修复按钮。 */
    private View buildAgentCard() {
        LinearLayout c = ui.card();
        agentPill = ui.pill("未启用", ui.text3);
        LinearLayout head = ui.cardHeader("本机 · 被控端", null, agentPill);
        c.addView(head);
        tvAgentSub = ui.text("", 13, ui.text2, false);
        tvAgentSub.setSingleLine(true);
        tvAgentSub.setEllipsize(TextUtils.TruncateAt.END);
        tvAgentSub.setPadding(0, ui.dp(2), 0, 0);
        c.addView(tvAgentSub);

        agentRows = new LinearLayout(this);
        agentRows.setOrientation(LinearLayout.VERTICAL);
        agentRows.addView(ui.divider());
        rowLink = ui.statusRow("中继连接");
        rowCap = ui.statusRow("投屏授权");
        rowA11y = ui.statusRow("触控注入");
        agentRows.addView(rowLink);
        agentRows.addView(rowCap);
        agentRows.addView(rowA11y);
        tvAgentState = ui.text("", 12, ui.text3, false);
        tvAgentState.setSingleLine(true);
        tvAgentState.setEllipsize(TextUtils.TruncateAt.END);
        tvAgentState.setPadding(ui.dp(18), ui.dp(2), 0, 0);
        agentRows.addView(tvAgentState);
        c.addView(agentRows);

        btnAgentSetup = ui.button("设置被控端", Ui.BTN_PRIMARY,
                v -> startActivity(new Intent(this, SettingsActivity.class)));
        c.addView(btnAgentSetup, ui.fullWidth(14));
        btnAgentSettings = ui.button("被控端设置", Ui.BTN_SECONDARY,
                v -> startActivity(new Intent(this, SettingsActivity.class)));
        c.addView(btnAgentSettings, ui.fullWidth(10));
        return c;
    }

    private final Runnable statusTick = new Runnable() {
        @Override public void run() {
            updateAgentCard();
            handler.removeCallbacks(this);
            if (resumed) handler.postDelayed(this, STATUS_MS);
        }
    };

    /** 只读服务的静态状态，不发网络请求、不探测 root，可以频繁刷新。 */
    private void updateAgentCard() {
        if (agentPill == null) return;
        ui.applyAgentState(agentPill, prefs);
        boolean enabled = prefs.agentOn() && prefs.configured();
        btnAgentSetup.setVisibility(enabled ? View.GONE : View.VISIBLE);
        btnAgentSettings.setVisibility(enabled ? View.VISIBLE : View.GONE);
        agentRows.setVisibility(enabled ? View.VISIBLE : View.GONE);
        if (!enabled) {
            tvAgentSub.setSingleLine(false);
            tvAgentSub.setText(prefs.configured()
                    ? "本机目前不作为被控端。启用后，同账号的其他设备就能远控它。"
                    : "本机还没有被控端配置。填好中继地址和账号后启用，其他设备就能远控它。");
            return;
        }
        tvAgentSub.setSingleLine(true);
        String nm = prefs.name(), id = prefs.id();
        StringBuilder sub = new StringBuilder();
        if (nm != null && !nm.isEmpty()) sub.append(nm);
        if (id != null && !id.isEmpty()) sub.append(sub.length() > 0 ? " · " : "").append(id);
        if (sub.length() == 0) sub.append("账号 ").append(prefs.username());
        tvAgentSub.setText(sub);

        boolean alive = AgentService.alive;
        boolean root = Boolean.TRUE.equals(Root.known());
        if (AgentService.isRegistered()) {
            rowLink.set(AgentService.isWatching() ? "已注册 · 正在被远控" : "已注册 · 等待控制端连接",
                    AgentService.isWatching() ? ui.danger : ui.ok, null, null);
        } else if (alive) {
            rowLink.set("正在连接中继…", ui.warn, null, null);
        } else {
            rowLink.set("被控服务未运行", ui.warn, "启动", v -> {
                ensureAgent();
                ui.toast("正在启动被控服务");
                handler.postDelayed(this::updateAgentCard, 800);
            });
        }
        if (root) rowCap.set("root 模式，无需投屏授权", ui.ok, null, null);
        else if (AgentService.projectionReady) rowCap.set("已授权", ui.ok, null, null);
        else rowCap.set("未授权，控制端看不到画面", ui.warn, "去授权", v -> requestProjection());
        if (InjectService.enabled()) rowA11y.set("无障碍服务已开启", ui.ok, null, null);
        else if (root) rowA11y.set("root 注入，无障碍可不开启", ui.ok, null, null);
        else rowA11y.set("无障碍未开启，无法远程触控", ui.warn, "去开启", v -> {
            try { startActivity(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS)); }
            catch (Exception e) { ui.toast("无法打开设置", true, Toast.LENGTH_SHORT); }
        });
        String st = AgentService.lastState;
        tvAgentState.setText(st == null || st.isEmpty() ? "" : "服务状态：" + st);
        tvAgentState.setVisibility(st == null || st.isEmpty() ? View.GONE : View.VISIBLE);
    }

    /** 手动补投屏授权：结果走与静默补授权相同的 onActivityResult 分支。 */
    private void requestProjection() {
        try {
            MediaProjectionManager m = (MediaProjectionManager)
                    getSystemService(Context.MEDIA_PROJECTION_SERVICE);
            if (m == null) { ui.toast("设备不支持投屏", true, Toast.LENGTH_SHORT); return; }
            lastCapAt = System.currentTimeMillis();
            startActivityForResult(m.createScreenCaptureIntent(), REQ_SILENT_CAP);
        } catch (Exception e) {
            ui.toast("无法打开投屏授权", true, Toast.LENGTH_SHORT);
        }
    }

    private void setAuthMode(boolean reg) {
        regMode = reg;
        styleTab(tabLogin, !reg);
        styleTab(tabReg, reg);
        for (View v : regOnly) if (v != null) v.setVisibility(reg ? View.VISIBLE : View.GONE);
        btnAuth.setText(reg ? "注册并登录" : "登录");
    }

    private void refresh() {
        boolean logged = !prefs.session().isEmpty();
        loginCard.setVisibility(logged ? View.GONE : View.VISIBLE);
        deviceBox.setVisibility(logged ? View.VISIBLE : View.GONE);
        devSection.setVisibility(logged ? View.VISIBLE : View.GONE);
        tvHint.setVisibility(logged ? View.VISIBLE : View.GONE);
        btnRefresh.setVisibility(logged ? View.VISIBLE : View.GONE);
        btnLogout.setVisibility(logged ? View.VISIBLE : View.GONE);
        if (logged) setConn(ui.ok, "已连接", hostOf(prefs.httpBase()));
        else setConn(ui.text3, "未登录", "登录后查看同账号下的设备");
        tvCount.setText("我的设备");
        updateAgentCard();
        if (logged) {
            if (!listBuilt) showLoading();
            loadDevices();
        }
    }

    private void setConn(int color, String state, String detail) {
        connPill.set(state, color);
        tvAccount.setText(detail);
    }

    // ---------------------------------------------------------------- 账号

    private void auth() {
        String u = etUser.getText().toString().trim();
        String p = etPass.getText().toString();
        if (u.isEmpty() || p.isEmpty()) { toast("请填写账号和密码"); return; }
        String body;
        try {
            JSONObject o = new JSONObject();
            o.put("username", u);
            o.put("password", p);
            if (regMode) {
                if (!p.equals(etPass2.getText().toString())) { toast("两次密码不一致"); return; }
                o.put("invite", etInvite.getText().toString().trim());
            }
            body = o.toString();
        } catch (Exception e) { return; }
        final String path = regMode ? "/api/register" : "/api/login";
        busy = true;
        btnAuth.setEnabled(false);
        btnAuth.setText(regMode ? "正在注册…" : "正在登录…");
        final String payload = body;
        new Thread(() -> {
            Http.Result r = Http.post(prefs.httpBase(), path, payload);
            String err = null, sess = "", user = "";
            if (!r.ok()) {
                err = r.body.trim().isEmpty() ? ("HTTP " + r.code) : r.body.trim();
            } else {
                try {
                    JSONObject j = new JSONObject(r.body);
                    sess = j.optString("session", "");
                    user = j.optString("username", u);
                } catch (Exception e) { err = "服务端返回异常"; }
            }
            final String e = err, s = sess, who = user;
            handler.post(() -> {
                busy = false;
                btnAuth.setEnabled(true);
                btnAuth.setText(regMode ? "注册并登录" : "登录");
                if (e != null) { ui.toast(e, true, Toast.LENGTH_LONG); return; }
                prefs.setSession(s);
                // 控制端登录后，把同一账号写回被控配置，省得在设置页再填一遍
                prefs.saveAccount(prefs.server(), who.equals("*") ? prefs.username() : who,
                        p, prefs.id(), prefs.name());
                toast("已登录" + (who.equals("*") ? "（运维管理员）" : "：" + who));
                refresh();
            });
        }, "padrelay-auth").start();
    }

    private void logout() {
        prefs.clearSession();
        deviceBox.removeAllViews();
        listBuilt = false;
        refresh();
        toast("已退出");
    }

    // ---------------------------------------------------------------- 设备清单

    private volatile boolean loadingDevices;

    private void loadDevices() {
        // 双线路重试可能要几秒，5s 轮询不能叠请求；否则一次网络抖动就把队列堆满。
        if (prefs.session().isEmpty() || busy || loadingDevices) return;
        loadingDevices = true;
        new Thread(() -> {
            Http.Result r = Http.get(prefs.httpBase(), "/api/devices?s="
                    + android.net.Uri.encode(prefs.session()));
            String err = null;
            JSONArray list = null;
            if (r.code == 401) {
                err = "UNAUTHORIZED";
            } else if (!r.ok()) {
                err = r.body.trim().isEmpty() ? ("HTTP " + r.code) : r.body.trim();
            } else {
                try { list = new JSONObject(r.body).optJSONArray("devices"); }
                catch (Exception e) { err = "设备列表解析失败"; }
            }
            final String e = err;
            final JSONArray arr = list;
            handler.post(() -> {
                loadingDevices = false;
                if (e != null) {
                    if ("UNAUTHORIZED".equals(e)) { prefs.clearSession(); refresh(); }
                    else {
                        setConn(ui.danger, "刷新失败", e);
                        if (!listBuilt) showError(e);
                    }
                    return;
                }
                // 之前只有 refresh() 会写这行：一次超时后即使恢复，「刷新失败」也会一直挂着。
                setConn(ui.ok, "已连接", hostOf(prefs.httpBase()));
                renderDevices(arr);
            });
        }, "padrelay-devices").start();
    }

    private void renderDevices(JSONArray arr) {
        int n = arr == null ? 0 : arr.length();
        tvCount.setText("我的设备（" + n + "）");

        // 清单没变化就不重建：5s 一轮轮询，重建会让滚动位置和已抓到的缩略图全部重来
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < n; i++) {
            try {
                JSONObject d = arr.getJSONObject(i);
                sb.append(d.optString("id", "")).append('|').append(d.optString("name", ""))
                        .append('|').append(d.optBoolean("online", false))
                        .append('|').append(d.optInt("width", 0)).append('x').append(d.optInt("height", 0))
                        .append('|').append(d.optInt("viewers", 0)).append(d.optBoolean("controlled", false))
                        .append(';');
            } catch (Exception ignored) { }
        }
        String sig = sb.toString();
        if (sig.equals(lastSig) && listBuilt && deviceBox.getChildCount() > 0) {
            refreshThumbs(false);
            return;
        }
        lastSig = sig;
        deviceBox.removeAllViews();
        thumbViews.clear();
        thumbPlaceholder.clear();
        onlineMap.clear();
        thumbFails.clear();
        listBuilt = true;
        tvCountHint.setVisibility(n == 0 ? View.GONE : View.VISIBLE);

        if (n == 0) { deviceBox.addView(emptyCard()); return; }

        // 两列竖屏卡片：跟雷电 / 小米云手机的设备墙一个思路——先看图，再看名字
        final int cols = 2;
        int screenW = getResources().getDisplayMetrics().widthPixels;
        int cardW = (screenW - ui.dp(16) * 2 - ui.dp(12) * (cols - 1)) / cols;
        // 缩略图区按竖屏比例，下方再留一条信息栏（名称 + 状态标签）
        cardH = Math.round(cardW * 1.3f) + ui.dp(70);

        LinearLayout rowBox = null;
        for (int i = 0; i < n; i++) {
            if (i % cols == 0) {
                rowBox = new LinearLayout(this);
                rowBox.setOrientation(LinearLayout.HORIZONTAL);
                LinearLayout.LayoutParams rp = new LinearLayout.LayoutParams(
                        LinearLayout.LayoutParams.MATCH_PARENT, cardH);
                rp.topMargin = i == 0 ? 0 : ui.dp(12);
                deviceBox.addView(rowBox, rp);
            }
            View card = null;
            try { card = deviceCard(arr.getJSONObject(i)); } catch (Exception ignored) { }
            if (card == null) card = new View(this);
            LinearLayout.LayoutParams cp = new LinearLayout.LayoutParams(0, cardH, 1);
            if (i % cols == 0 && i + 1 < n) cp.rightMargin = ui.dp(6);
            else if (i % cols == 1) cp.leftMargin = ui.dp(6);
            rowBox.addView(card, cp);
            if (i == n - 1 && i % cols == 0) {
                // 奇数台时补个空位，别让最后一张卡被拉成整行
                rowBox.addView(new View(this), new LinearLayout.LayoutParams(0, cardH, 1));
            }
        }
        refreshThumbs(true);
    }

    /** 一张设备缩略图卡片：画面铺满 + 底部名称条 + 右上角在线角标。 */
    /** 一张设备卡片：上半部分是缩略图，下半部分是类型图标 + 名称 + 状态标签 + 分辨率；整张卡可点。 */
    private View deviceCard(JSONObject d) {
        final String id = d.optString("id", "");
        String nm = d.optString("name", id);
        final boolean online = d.optBoolean("online", false);
        // 被控端自己也在同一账号里，点它会 attach 到自己的屏，画面套画面还白烧一帧流
        final boolean self = !id.isEmpty() && id.equalsIgnoreCase(prefs.id());
        boolean root = d.optBoolean("rooted", false);
        int w = d.optInt("width", 0), h = d.optInt("height", 0);
        // 服务端如果带了观看人数 / 被控标记就显示「被控中」，没有这个字段时不影响
        final boolean controlled = online && (d.optInt("viewers", 0) > 0 || d.optBoolean("controlled", false));
        int kind = Ui.deviceKind(id, w, h);

        LinearLayout card = new LinearLayout(this);
        card.setOrientation(LinearLayout.VERTICAL);
        card.setBackground(ui.cardBg());
        if (!ui.dark) card.setElevation(ui.dp(1));
        card.setClipToOutline(true);   // 让缩略图跟着卡片圆角一起裁
        // 前景水波纹：盖在缩略图之上也能看到按压反馈
        card.setForeground(ui.ripple(null, 14, Ui.alpha(ui.text, 0x1F)));
        card.setClickable(true);
        card.setFocusable(true);

        FrameLayout thumb = new FrameLayout(this);
        thumb.setBackgroundColor(ui.surface2);
        ImageView img = new ImageView(this);
        img.setScaleType(ImageView.ScaleType.CENTER_CROP);
        if (!online) img.setAlpha(0.45f);
        thumb.addView(img, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));

        Bitmap cached = self ? null : thumbCache.get(id);
        if (cached != null && !cached.isRecycled()) img.setImageBitmap(cached);

        TextView ph = ui.text(self ? "本机屏幕" : (online ? "正在取画面…" : "离线"), 12, ui.text3, false);
        ph.setGravity(Gravity.CENTER);
        ph.setCompoundDrawablesWithIntrinsicBounds(null, ui.deviceIcon(kind, ui.text3, 40), null, null);
        ph.setCompoundDrawablePadding(ui.dp(8));
        ph.setVisibility(cached != null ? View.GONE : View.VISIBLE);
        thumb.addView(ph, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));
        card.addView(thumb, new LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, 0, 1));

        View sep = new View(this);
        sep.setBackgroundColor(ui.line);
        card.addView(sep, new LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, 1));

        LinearLayout info = new LinearLayout(this);
        info.setOrientation(LinearLayout.VERTICAL);
        info.setPadding(ui.dp(10), ui.dp(8), ui.dp(10), ui.dp(10));
        LinearLayout r1 = new LinearLayout(this);
        r1.setOrientation(LinearLayout.HORIZONTAL);
        r1.setGravity(Gravity.CENTER_VERTICAL);
        ImageView kindIcon = new ImageView(this);
        kindIcon.setImageDrawable(ui.deviceIcon(kind, ui.text2, 18));
        kindIcon.setContentDescription(Ui.kindName(kind));
        r1.addView(kindIcon, new LinearLayout.LayoutParams(ui.dp(18), ui.dp(18)));
        TextView name = ui.text(nm, 14, ui.text, true);
        name.setSingleLine(true);
        name.setEllipsize(TextUtils.TruncateAt.END);
        name.setPadding(ui.dp(6), 0, 0, 0);
        r1.addView(name, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        info.addView(r1);

        LinearLayout r2 = new LinearLayout(this);
        r2.setOrientation(LinearLayout.HORIZONTAL);
        r2.setGravity(Gravity.CENTER_VERTICAL);
        r2.setPadding(0, ui.dp(6), 0, 0);
        Ui.Pill st = self ? ui.pill("本机", ui.accent)
                : controlled ? ui.pill("被控中", ui.danger)
                : online ? ui.pill("在线", ui.ok) : ui.pill("离线", ui.text3);
        r2.addView(st);
        String meta = (w > 0 ? w + "×" + h : "分辨率未知") + (root ? " · root" : "");
        TextView m = ui.text(meta, 11, ui.text3, false);
        m.setSingleLine(true);
        m.setEllipsize(TextUtils.TruncateAt.END);
        m.setPadding(ui.dp(6), 0, 0, 0);
        r2.addView(m, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        info.addView(r2);
        card.addView(info);
        card.setContentDescription(nm + "，" + Ui.kindName(kind) + "，"
                + (self ? "本机" : controlled ? "被控中" : online ? "在线" : "离线"));

        thumbViews.put(id, img);
        thumbPlaceholder.put(id, ph);
        onlineMap.put(id, online);

        card.setOnClickListener(v -> {
            if (self) { toast("这是本机，远控自己会画面套画面"); return; }
            if (!online) { toast("设备当前不在线"); return; }
            Intent in = new Intent(this, ControlActivity.class);
            in.putExtra("device", id);
            startActivity(in);
        });
        return card;
    }

    private void refreshThumbs(boolean force) {
        if (thumbViews.isEmpty() || thumbRunning) return;
        long now = System.currentTimeMillis();
        if (!force && now - lastThumbAt < 12000) return;
        final String base = prefs.httpBase(), sess = prefs.session();
        final List<String> ids = new ArrayList<>();
        final String selfId = prefs.id() == null ? "" : prefs.id();
        for (Map.Entry<String, Boolean> e : onlineMap.entrySet()) {
            if (!Boolean.TRUE.equals(e.getValue())) {
                TextView ph = thumbPlaceholder.get(e.getKey());
                if (ph != null) ph.setText("离线");
            } else if (e.getKey().equalsIgnoreCase(selfId)) {
                // 本机自拍永远是「屏幕里套着这个列表」，没有信息量，也不去唤醒自己
                continue;
            } else {
                ids.add(e.getKey());
            }
        }
        if (ids.isEmpty() || base == null || base.isEmpty() || sess.isEmpty()) return;
        lastThumbAt = now;
        thumbRunning = true;
        new Thread(() -> {
            try {
                for (String id : ids) {
                    if (!resumed) break;
                    String path = "/api/snapshot?id=" + android.net.Uri.encode(id)
                            + "&r=1&s=" + android.net.Uri.encode(sess)
                            + "&t=" + System.currentTimeMillis();
                    byte[] b = Http.getBytes(base, path);
                    if (b == null || b.length < 1024) { bumpThumbFail(id); continue; }
                    Bitmap bm = BitmapFactory.decodeByteArray(b, 0, b.length);
                    if (bm == null) { bumpThumbFail(id); continue; }
                    final String fid = id;
                    handler.post(() -> applyThumb(fid, bm));
                }
            } finally {
                thumbRunning = false;
            }
        }, "padrelay-thumbs").start();
    }

    private void applyThumb(String id, Bitmap bm) {
        ImageView iv = thumbViews.get(id);
        if (iv == null) return;
        iv.setImageBitmap(bm);
        thumbFails.remove(id);
        TextView ph = thumbPlaceholder.get(id);
        if (ph != null) ph.setVisibility(View.GONE);
        thumbCache.put(id, bm);
        // 只留最近 8 张；旧图直接丢给 GC，不 recycle——可能还有 ImageView 在显示它
        while (thumbCache.size() > 8) {
            Iterator<Map.Entry<String, Bitmap>> it = thumbCache.entrySet().iterator();
            while (it.hasNext()) {
                Map.Entry<String, Bitmap> e = it.next();
                if (e.getKey().equals(id)) continue;
                it.remove();
                break;
            }
            if (thumbCache.size() <= 8) break;
        }
    }

    /** 连续两次拿不到图就别一直挂着「正在取画面」，明确告诉用户没画面。 */
    private void bumpThumbFail(String id) {
        handler.post(() -> {
            TextView ph = thumbPlaceholder.get(id);
            if (ph == null || ph.getVisibility() != View.VISIBLE) return;
            Integer n = thumbFails.get(id);
            int v = (n == null ? 0 : n) + 1;
            thumbFails.put(id, v);
            ph.setText(v >= 2 ? "暂无画面" : "正在取画面…");
        });
    }

    /** 空状态：图标 + 一句说明 + 下一步。 */
    private View emptyCard() {
        LinearLayout c = stateCard();
        ImageView icon = new ImageView(this);
        icon.setImageDrawable(ui.deviceIcon(Ui.KIND_PHONE, ui.accent, 44));
        c.addView(icon, new LinearLayout.LayoutParams(ui.dp(44), ui.dp(44)));
        TextView t1 = ui.text("此账号下还没有设备", 16, ui.text, true);
        t1.setPadding(0, ui.dp(12), 0, 0);
        c.addView(t1);
        TextView t = ui.helper("在要被远控的设备上打开「设置 → 被控端」，用同一账号启用，注册后会自动出现在这里。");
        t.setPadding(0, ui.dp(6), 0, 0);
        t.setGravity(Gravity.CENTER);
        c.addView(t);
        Button b = ui.button("把本机设为被控端", Ui.BTN_SECONDARY,
                v -> startActivity(new Intent(this, SettingsActivity.class)));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = ui.dp(16);
        c.addView(b, lp);
        return c;
    }

    /** 首次进入、清单还没拉回来时的加载态。 */
    private void showLoading() {
        deviceBox.removeAllViews();
        listBuilt = false;
        LinearLayout c = stateCard();
        ProgressBar pb = new ProgressBar(this);
        pb.setIndeterminate(true);
        if (pb.getIndeterminateDrawable() != null) pb.getIndeterminateDrawable().setTint(ui.accent);
        c.addView(pb, new LinearLayout.LayoutParams(ui.dp(32), ui.dp(32)));
        TextView t = ui.text("正在加载设备…", 14, ui.text2, false);
        t.setPadding(0, ui.dp(12), 0, 0);
        c.addView(t);
        deviceBox.addView(c);
    }

    /** 清单从没拉成功过时的错误态（之后的刷新失败只在账号条上提示，不打掉已有列表）。 */
    private void showError(String err) {
        deviceBox.removeAllViews();
        listBuilt = false;
        LinearLayout c = stateCard();
        TextView t1 = ui.text("无法获取设备列表", 16, ui.text, true);
        c.addView(t1);
        TextView t = ui.helper(err);
        t.setPadding(0, ui.dp(6), 0, 0);
        t.setGravity(Gravity.CENTER);
        t.setMaxLines(4);
        t.setEllipsize(TextUtils.TruncateAt.END);
        c.addView(t);
        Button b = ui.button("重试", Ui.BTN_PRIMARY, v -> { showLoading(); loadDevices(); });
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ui.dp(120), LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = ui.dp(16);
        c.addView(b, lp);
        deviceBox.addView(c);
    }

    private LinearLayout stateCard() {
        LinearLayout c = ui.card();
        c.setPadding(ui.dp(20), ui.dp(28), ui.dp(20), ui.dp(24));
        c.setGravity(Gravity.CENTER_HORIZONTAL);
        return c;
    }

    // ---------------------------------------------------------------- 批量部署

    /** adb shell am start --es server ... --es username ... --es password ... --ez autostart true */
    private void handleDeployExtras(Intent in) {
        if (in == null || !in.hasExtra("server")) return;
        String s = in.getStringExtra("server");
        String u = in.hasExtra("username") ? in.getStringExtra("username") : prefs.username();
        String p = in.hasExtra("password") ? in.getStringExtra("password") : prefs.password();
        // 兼容旧脚本：--es token "账号:密码"
        if (in.hasExtra("token") && (u == null || u.isEmpty())) {
            String t = in.getStringExtra("token");
            int i = t == null ? -1 : t.indexOf(':');
            if (i > 0) { u = t.substring(0, i); p = t.substring(i + 1); }
        }
        String id = in.hasExtra("id") ? in.getStringExtra("id") : prefs.id();
        String nm = in.hasExtra("name") ? in.getStringExtra("name") : prefs.name();
        prefs.saveAccount(s == null ? prefs.server() : s,
                u == null ? "" : u, p == null ? "" : p,
                id == null ? "" : id, nm == null ? "" : nm);
        etUser.setText(prefs.username());
        etPass.setText(prefs.password());
        toast("已导入配置");
        if (in.getBooleanExtra("autostart", false)) {
            handler.postDelayed(() -> {
                Intent svc = new Intent(this, AgentService.class);
                svc.setAction(AgentService.ACTION_START);
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) startForegroundService(svc);
                else startService(svc);
            }, 500);
        }
    }

    // ---------------------------------------------------------------- 控件工厂

    private Button tabButton(String s) {
        Button b = ui.button(s, Ui.BTN_TEXT, null);
        b.setTextSize(14);
        b.setMinHeight(ui.dp(40));
        b.setMinimumHeight(ui.dp(40));
        b.setPadding(0, 0, 0, 0);
        return b;
    }

    /** 分段切换里被选中的一项用 surface 底 + 主色字，未选中的透明。 */
    private void styleTab(Button b, boolean selected) {
        GradientDrawable base = ui.rounded(selected ? ui.surface : Color.TRANSPARENT, 8,
                selected && ui.dark ? ui.line : 0);
        b.setBackground(ui.ripple(base, 8, Ui.alpha(ui.text, 0x1F)));
        b.setTextColor(selected ? ui.accent : ui.text2);
        b.setElevation(selected && !ui.dark ? ui.dp(1) : 0);
    }

    /** 输入框上方的标签（Ui.field 先加标签再加输入框）。 */
    private static View labelOf(LinearLayout parent, View field) {
        int i = parent.indexOfChild(field);
        return i > 0 ? parent.getChildAt(i - 1) : null;
    }

    /** 账号条只放主机名，别把 http:// 摆到界面上。 */
    private static String hostOf(String base) {
        if (base == null) return "";
        String s = base.trim();
        int i = s.indexOf("://");
        if (i >= 0) s = s.substring(i + 3);
        int j = s.indexOf('/');
        if (j >= 0) s = s.substring(0, j);
        return s;
    }

    private void toast(String s) { ui.toast(s); }
}
