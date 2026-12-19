package com.padrelay.agent;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.media.projection.MediaProjectionManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

/**
 * 被控端设置（从主界面进入的二级页）：
 * 使用 Ui 组件体系（跟随系统浅色/深色主题），分组卡片组织账号、被控启停、权限、组网与升级。
 */
public class SettingsActivity extends Activity {
    private static final int REQ_CAPTURE = 1001;

    private Ui ui;
    private Ui.Pill statePill;
    private EditText etServer, etUser, etPass, etId, etName;
    private TextView tvStatus, tvVersion, tvUpdateState, tvMesh, tvEasyTier;
    private Button btnCheck, btnInstall, btnEasyTier;
    private boolean preparingEasyTier;
    private java.io.File pendingApk;

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        ui = new Ui(this);
        ui.applyWindow(this);
        Prefs p = new Prefs(this);

        LinearLayout page = new LinearLayout(this);
        page.setOrientation(LinearLayout.VERTICAL);
        page.setBackgroundColor(ui.bg);

        // 顶栏：返回按钮 + 标题 + 被控状态胶囊
        LinearLayout bar = new LinearLayout(this);
        bar.setOrientation(LinearLayout.HORIZONTAL);
        bar.setGravity(Gravity.CENTER_VERTICAL);
        bar.setBackgroundColor(ui.surface);
        bar.setPadding(ui.dp(12), ui.dp(10), ui.dp(16), ui.dp(10));
        Button backBtn = ui.smallButton("‹ 返回", Ui.BTN_SECONDARY, v -> finish());
        bar.addView(backBtn, ui.smallLp());
        TextView barTitle = ui.text("被控端与系统设置", 17, ui.text, true);
        barTitle.setPadding(ui.dp(12), 0, ui.dp(8), 0);
        bar.addView(barTitle, new LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1));
        statePill = ui.new Pill("未启用", ui.text3);
        bar.addView(statePill);
        page.addView(bar, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT));
        View barLine = new View(this);
        barLine.setBackgroundColor(ui.line);
        page.addView(barLine, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, Math.max(1, ui.dp(1))));

        ScrollView sv = new ScrollView(this);
        sv.setFillViewport(true);
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setPadding(ui.dp(16), ui.dp(12), ui.dp(16), ui.dp(32));
        sv.addView(root);
        page.addView(sv, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, 0, 1));

        // ---- 1. 被控开关与权限卡片 ----
        LinearLayout ctlCard = ui.card();
        ctlCard.addView(ui.cardHeader("允许控制本设备",
                "启用后，同账号的电脑、平板或浏览器可在清单里接管本机画面", null));
        tvStatus = ui.helper("");
        tvStatus.setPadding(0, ui.dp(10), 0, ui.dp(4));
        ctlCard.addView(tvStatus);
        Button bStart = ui.button("启用被控", Ui.BTN_PRIMARY, v -> startControlled());
        Button bStop = ui.button("停止被控", Ui.BTN_DANGER, v -> {
            new Prefs(this).setAgentOn(false);
            Intent i = new Intent(this, AgentService.class);
            i.setAction(AgentService.ACTION_STOP);
            startService(i);
            toast("已停止被控，本机不再对外共享画面", false);
            refreshStatus();
        });
        ctlCard.addView(ui.buttonRow(bStart, bStop, 10));
        ctlCard.addView(ui.divider());
        Button bA11y = ui.button("无障碍触控权限", Ui.BTN_SECONDARY, v -> {
            try { startActivity(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS)); }
            catch (Exception e) { toast("无法打开系统无障碍设置", true); }
        });
        Button bBattery = ui.button("忽略电池优化", Ui.BTN_SECONDARY, v -> {
            try {
                Intent i = new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS);
                i.setData(Uri.parse("package:" + getPackageName()));
                startActivity(i);
            } catch (Exception e) { toast("无法打开电池优化设置", true); }
        });
        ctlCard.addView(ui.buttonRow(bA11y, bBattery, 8));
        root.addView(ctlCard, ui.cardLp(4));

        // ---- 2. 账号与设备身份卡片 ----
        root.addView(ui.sectionLabel("账号与设备身份"));
        LinearLayout acctCard = ui.card();
        acctCard.addView(ui.cardHeader("中继与登录凭据",
                "请填写与控制端一致的中继地址和账号；修改后点「保存配置」生效", null));
        etServer = ui.field(acctCard, "中继地址", p.server(),
                "示例：wss://relay.example.com/ws/device",
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        etUser = ui.field(acctCard, "账号", p.username(), null,
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        etPass = ui.field(acctCard, "密码", p.password(), null,
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        etId = ui.field(acctCard, "设备 ID（同账号内唯一）", p.id(), null,
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        etName = ui.field(acctCard, "设备显示名称", p.name(),
                "显示在电脑、网页与其他手机的设备列表中",
                InputType.TYPE_CLASS_TEXT);
        Button bSave = ui.button("保存配置", Ui.BTN_PRIMARY, v -> {
            save();
            toast("配置已保存", false);
            refreshStatus();
            refreshVersion();
        });
        acctCard.addView(bSave, ui.fullWidth(14));
        root.addView(acctCard);

        // ---- 3. 组网（EasyTier）卡片 ----
        root.addView(ui.sectionLabel("私有组网"));
        LinearLayout meshCard = ui.card();
        meshCard.addView(ui.cardHeader("EasyTier 组网守护",
                "开机与切网后自动检查组网连通性；连续三次失败会尝试拉起客户端", null));
        tvMesh = ui.text("尚未检查", 13.5f, ui.text, false);
        tvMesh.setPadding(0, ui.dp(10), 0, ui.dp(4));
        meshCard.addView(tvMesh);
        tvEasyTier = ui.helper("");
        meshCard.addView(tvEasyTier);
        Button bCheckMesh = ui.button("检查 / 重连", Ui.BTN_SECONDARY, v -> {
            tvMesh.setText("正在检查…");
            MeshGuard.checkNow(this, () -> runOnUiThread(() -> tvMesh.setText(MeshGuard.statusLine(this))));
        });
        btnEasyTier = ui.button("安装 EasyTier", Ui.BTN_SECONDARY, v -> openOrInstallEasyTier());
        meshCard.addView(ui.buttonRow(bCheckMesh, btnEasyTier, 10));
        root.addView(meshCard);

        // ---- 4. 应用升级卡片 ----
        root.addView(ui.sectionLabel("版本与自升级"));
        LinearLayout updCard = ui.card();
        updCard.addView(ui.cardHeader("应用升级",
                "从当前中继的 /api/app 下载升级包，校验 SHA-256 后调用系统安装器", null));
        tvVersion = ui.text("", 14, ui.text, true);
        tvVersion.setPadding(0, ui.dp(10), 0, ui.dp(2));
        updCard.addView(tvVersion);
        tvUpdateState = ui.helper("");
        updCard.addView(tvUpdateState);
        btnInstall = ui.button("安装新版本", Ui.BTN_PRIMARY, v -> installUpdate());
        btnInstall.setVisibility(View.GONE);
        updCard.addView(btnInstall, ui.fullWidth(10));
        btnCheck = ui.button("检查升级", Ui.BTN_SECONDARY, v -> checkUpdate());
        Button bUnknownSrc = ui.button("允许安装未知应用", Ui.BTN_SECONDARY, v -> {
            try {
                Intent i = new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES);
                i.setData(Uri.parse("package:" + getPackageName()));
                startActivity(i);
            } catch (Exception e) { toast("无法打开安装权限设置", true); }
        });
        updCard.addView(ui.buttonRow(btnCheck, bUnknownSrc, 10));
        root.addView(updCard);

        // ---- 5. 模式说明卡片 ----
        root.addView(ui.sectionLabel("模式说明"));
        LinearLayout tipCard = ui.card();
        tipCard.addView(ui.helper(
                "• root 设备：开机自启后自动注册被控，全程无需手工点投屏授权。无人观看时不采集、不保亮；有控制端连入才临时唤醒屏幕。\n\n"
                + "• 非 root 设备：重启后点一次「启用被控」完成系统投屏授权；开启无障碍服务后支持远程触控、手势与输入。\n\n"
                + "• 跨端互通：登录同一账号的 Windows 客户端、网页控制台与手机 App 可互相查看和操作。"));
        root.addView(tipCard);

        setContentView(page);
        refreshStatus();
        refreshVersion();
        refreshEasyTier();
    }

    @Override protected void onResume() {
        super.onResume();
        refreshStatus();
        refreshVersion();
        refreshMesh();
        refreshEasyTier();
    }

    private void refreshEasyTier() {
        if (btnEasyTier == null || preparingEasyTier) return;
        PackageInfo installed = EasyTier.installed(this);
        boolean supported = EasyTier.compatibleAsset() != null;
        btnEasyTier.setEnabled(installed != null || supported);
        btnEasyTier.setText(installed == null ? "安装 EasyTier" : "打开 EasyTier");
        if (installed != null) {
            tvEasyTier.setText("EasyTier " + installed.versionName + " 已安装，可打开客户端查看组网节点。");
        } else if (supported) {
            tvEasyTier.setText("如需跨网私网直连，可安装官方 EasyTier 并导入组网配置。");
        } else if (Build.VERSION.SDK_INT < EasyTier.MIN_SDK) {
            tvEasyTier.setText("官方客户端需 Android 7+；Android 6 root 设备沿用内置组件。");
        } else {
            tvEasyTier.setText("当前处理器架构暂不匹配内置 EasyTier 安装包。");
        }
    }

    private void openOrInstallEasyTier() {
        if (EasyTier.installed(this) != null) {
            Intent app = EasyTier.launchIntent(this);
            if (app == null) toast("请从系统桌面打开 EasyTier", false);
            else startActivity(app);
            return;
        }
        EasyTier.Asset asset = EasyTier.compatibleAsset();
        if (asset == null || preparingEasyTier) return;
        if (Build.VERSION.SDK_INT >= 26 && !getPackageManager().canRequestPackageInstalls()) {
            try {
                startActivity(new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                        Uri.parse("package:" + getPackageName())));
                toast("允许安装未知应用后，返回再次点击", false);
            } catch (Exception e) { toast("请在系统设置中允许安装未知应用", true); }
            return;
        }
        preparingEasyTier = true;
        btnEasyTier.setEnabled(false);
        tvEasyTier.setText("正在下载并校验官方 EasyTier 安装包…");
        Context app = getApplicationContext();
        new Thread(() -> {
            java.io.File apk = null;
            String error = null;
            try { apk = EasyTier.prepareInstall(app, asset); }
            catch (Exception e) { error = e.getMessage(); }
            java.io.File result = apk;
            String failure = error;
            onMain(() -> {
                preparingEasyTier = false;
                if (isFinishing() || isDestroyed()) return;
                refreshEasyTier();
                if (result == null) tvEasyTier.setText(failure == null ? "EasyTier 安装包准备失败" : failure);
                else if (!Updater.install(this, result)) tvEasyTier.setText("无法打开系统安装器");
            });
        }, "padrelay-easytier-install").start();
    }

    private void refreshMesh() {
        if (tvMesh == null) return;
        new Thread(() -> {
            String s = MeshGuard.statusLine(this);
            onMain(() -> tvMesh.setText(s));
        }, "mesh-status").start();
    }

    private void save() {
        new Prefs(this).saveAccount(
                etServer.getText().toString(), etUser.getText().toString(),
                etPass.getText().toString(), etId.getText().toString(),
                etName.getText().toString());
    }

    private void refreshVersion() {
        String base = Updater.baseUrl(new Prefs(this).server());
        tvVersion.setText("当前版本 v" + Updater.localVersionName(this)
                + "（build " + Updater.localVersionCode(this) + "）");
        tvUpdateState.setTextColor(ui.text2);
        tvUpdateState.setText("更新源：" + (base == null ? "未配置中继地址" : base));
        java.io.File cached = Updater.cachedApk(this);
        if (cached != null && cached.exists()) {
            pendingApk = cached;
            btnInstall.setText("安装已下载的安装包");
            btnInstall.setVisibility(View.VISIBLE);
        }
    }

    private void checkUpdate() {
        String base = Updater.baseUrl(new Prefs(this).server());
        btnCheck.setEnabled(false);
        btnInstall.setVisibility(View.GONE);
        pendingApk = null;
        state("正在检查升级…", ui.text2);
        Updater.check(this, base, new Updater.Result() {
            @Override public void onChecking(String b) {
                onMain(() -> state("正在连接 " + b, ui.text2));
            }
            @Override public void onUpToDate(String lv, int lc, String sv, int sc) {
                onMain(() -> {
                    state("已是最新版本 v" + lv + " (" + lc + ") · 服务端 v" + sv + " (" + sc + ")", ui.ok);
                    btnCheck.setEnabled(true);
                });
            }
            @Override public void onProgress(String text, int percent) {
                onMain(() -> state(text + (percent >= 0 ? "  " + percent + "%" : ""), ui.text2));
            }
            @Override public void onReady(String version, java.io.File apk) {
                onMain(() -> {
                    pendingApk = apk;
                    state("新版本 v" + version + " 已下载并校验通过，点下方按钮安装", ui.ok);
                    btnInstall.setText("安装 v" + version);
                    btnInstall.setVisibility(View.VISIBLE);
                    btnCheck.setEnabled(true);
                });
            }
            @Override public void onError(String message) {
                onMain(() -> {
                    state("检查失败：" + message + " · 更新源 " + (base == null ? "未配置" : base), ui.danger);
                    btnCheck.setEnabled(true);
                });
            }
        });
    }

    private void installUpdate() {
        if (pendingApk == null || !pendingApk.exists()) {
            toast("安装包不存在，请先点「检查升级」", true);
            return;
        }
        if (!Updater.install(this, pendingApk)) {
            toast("无法拉起安装器，请先点「允许安装未知应用」", true);
        }
    }

    private void onMain(Runnable r) { runOnUiThread(r); }

    private void state(String s, int color) {
        tvUpdateState.setText(s);
        tvUpdateState.setTextColor(color);
    }

    private void refreshStatus() {
        Prefs p = new Prefs(this);
        if (statePill != null) ui.applyAgentState(statePill, p);
        boolean a11y = InjectService.enabled();
        Boolean rootKnown = Root.known();
        String modeTxt = Boolean.TRUE.equals(rootKnown) ? "root（无人值守）"
                : (rootKnown == null ? "检测中…" : "非 root（需投屏与无障碍授权）");
        tvStatus.setText("工作模式：" + modeTxt
                + "  ·  无障碍：" + (a11y ? "已开启" : "未开启")
                + (p.configured() ? "  ·  账号：" + p.username() : "  ·  尚未填写账号密码"));
        if (rootKnown == null) {
            new Thread(() -> {
                Root.available();
                onMain(() -> {
                    if (!isFinishing() && !isDestroyed()) refreshStatus();
                });
            }, "root-probe").start();
        }
    }

    private void startControlled() {
        save();
        Prefs p = new Prefs(this);
        if (!p.configured()) { toast("请先在下方填写中继地址、账号与密码", true); return; }
        p.setAgentOn(true);
        new Thread(() -> {
            boolean rooted = Root.available();
            onMain(() -> {
                if (isFinishing() || isDestroyed()) return;
                if (rooted) {
                    Intent i = new Intent(this, AgentService.class);
                    i.setAction(AgentService.ACTION_START);
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) startForegroundService(i);
                    else startService(i);
                    toast("root 模式已启动，无需投屏授权", false);
                    refreshStatus();
                    return;
                }
                MediaProjectionManager m = (MediaProjectionManager)
                        getSystemService(Context.MEDIA_PROJECTION_SERVICE);
                if (m == null) { toast("当前设备不支持屏幕投屏", true); return; }
                startActivityForResult(m.createScreenCaptureIntent(), REQ_CAPTURE);
            });
        }, "start-controlled").start();
    }

    @Override protected void onActivityResult(int req, int result, Intent data) {
        super.onActivityResult(req, result, data);
        if (req != REQ_CAPTURE) return;
        if (result != RESULT_OK || data == null) { toast("已取消投屏授权", true); return; }
        Intent i = new Intent(this, AgentService.class);
        i.setAction(AgentService.ACTION_START);
        i.putExtra("projection", data);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) startForegroundService(i);
        else startService(i);
        toast("已授权，正在注册到账号", false);
        refreshStatus();
    }

    private void toast(String s, boolean error) {
        if (ui != null) ui.toast(s, error, android.widget.Toast.LENGTH_SHORT);
    }
}
