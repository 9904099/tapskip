package com.padrelay.agent;

import android.app.Activity;
import android.app.AlarmManager;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.graphics.Bitmap;
import android.graphics.PixelFormat;
import android.hardware.display.DisplayManager;
import android.hardware.display.VirtualDisplay;
import android.media.Image;
import android.media.ImageReader;
import android.media.projection.MediaProjection;
import android.media.projection.MediaProjectionManager;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;
import android.os.SystemClock;
import android.provider.Settings;
import android.util.Base64;
import android.util.DisplayMetrics;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.nio.ByteBuffer;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/** 常驻服务：注册 / 心跳 / 断线重连 / 采集开关 / 指令下行。 */
public class AgentService extends Service {
    public static final String ACTION_BOOT = "com.padrelay.agent.BOOT";
    public static final String ACTION_START = "com.padrelay.agent.START";
    public static final String ACTION_STOP = "com.padrelay.agent.STOP";
    /** AlarmManager 周期唤醒：进程被厂商省电策略冻结时，Java 层定时器不跑，靠系统闹钟兜底。 */
    public static final String ACTION_WATCHDOG = "com.padrelay.agent.WATCHDOG";

    private static final long WS_STALE_MS = 90_000;          // 90s 没收到任何服务端帧视为僵死
    private static final long CONNECT_MIN_GAP_MS = 12_000;   // 建连全局节流，防多实例互相踢
    private static final long CONNECT_INFLIGHT_MS = 30_000;  // 握手卡住最多等 30s 再重试
    private static final long WATCHDOG_INTERVAL_MS = 5 * 60_000;
    private static final int WATCHDOG_REQ = 7;

    private static final String TAG = "PadRelay";

    /** 服务当前是否已经握着可用的投屏授权，MainActivity 用它决定要不要静默补授权。 */
    public static volatile boolean projectionReady = false;
    /** 被控服务是否存活；HealJobService 用它判断要不要兜底拉起（不依赖 root）。 */
    public static volatile boolean alive = false;
    /** 界面只读：当前服务实例与最近一条状态文字（与通知栏一致），不参与任何业务判断。 */
    private static volatile AgentService running;
    public static volatile String lastState = "";
    private static final String CHANNEL = "padrelay";
    private static final int NOTIF_ID = 1;

    private final Handler handler = new Handler(Looper.getMainLooper());
    /**
     * 触控/按键注入专用单线程。su / input / app_process 调用过去直接跑在主线程
     * Handler 里，单次 0.34~1.2s，点击期间消息队列被堵死、连点的 down/up 互相踩掉，
     * 就是「点了没响应」的根因。单线程既保序又彻底不占主线程。
     */
    private final ExecutorService inputExec = Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "padrelay-input");
        t.setDaemon(true);
        return t;
    });
    private Prefs prefs;
    private WsClient ws;
    private CaptureManager capture;
    private MediaProjection projection;
    private WebRtcSession rtc;
    private Intent projectionData;   // 投屏授权 Intent：WebRTC 和 WS 采集都要用
    private volatile boolean stopping;
    private boolean registered;
    private int reconnectTries;
    private volatile long lastPromptAt;
    private boolean injectWarned;
    // 连接看门狗状态：gen 用来作废旧 WsClient 的回调，connecting 防止并发建连。
    private volatile int connGen;
    private volatile boolean connecting;
    private volatile long connectStartedAt;
    private volatile long lastRestoreAt;
    private volatile boolean lastRestoreOk = true;
    private volatile long lastInputAt = System.currentTimeMillis();
    private volatile long lastFrameAt = System.currentTimeMillis();
    private volatile String lastSyncedClip = "";
    private android.content.ClipboardManager.OnPrimaryClipChangedListener clipListener;
    private final java.util.Map<String, IncomingTransfer> activeTransfers =
            new java.util.concurrent.ConcurrentHashMap<>();

    private static final class IncomingTransfer {
        final String id;
        final String safeName;
        final java.io.OutputStream out;
        final android.net.Uri mediaUri;
        final java.io.File legacyFile;
        final boolean targeted;
        final float x, y;
        long written;

        IncomingTransfer(String id, String safeName, java.io.OutputStream out,
                         android.net.Uri mediaUri, java.io.File legacyFile,
                         boolean targeted, float x, float y) {
            this.id = id;
            this.safeName = safeName;
            this.out = out;
            this.mediaUri = mediaUri;
            this.legacyFile = legacyFile;
            this.targeted = targeted;
            this.x = x;
            this.y = y;
        }
    }
    private volatile long frameCount;
    private boolean idleDowngraded;
    private PowerManager.WakeLock wakeLock;
    /**
     * 曾用于「观看期间保亮」的 SCREEN_DIM 锁，2026-11-16 起不再持有：
     * 被控状态也要按用户设定的 30 秒正常熄屏，唤醒改为按需（ensureAwake）。
     */
    /** 上次按需唤醒的时间，用于熄屏期间连点只唤醒一次。 */
    private volatile long lastWakeAt;
    /**
     * 有没有控制端 attach。服务端在 attach 时下发 start、最后一个 detach 时下发 stop
     * （main.go），设备重连且仍有人看时会补发 start，因此这个状态可以自愈。
     * 开机自启被控服务照常注册在线，但无人观看时不采集、不持亮屏锁。
     */
    private volatile boolean watching;
    private android.net.wifi.WifiManager.WifiLock wifiLock;

    private int screenW, screenH, capW, capH, dpi;

    private final Runnable heartbeat = new Runnable() {
        @Override public void run() {
            // 无条件检查链路：不依赖 onClosed 回调。进程被厂商冻结后由 AlarmManager
            // 唤醒时，这一句就能把僵死的长连接拉回来。
            ensureConnection();
            if (ws != null && registered) {
                ws.sendText("{\"t\":\"heartbeat\"}");
                // 无障碍被系统剔除（升级/覆盖安装/进程重启后常见）：先尝试自动补回，
                // 没有 WRITE_SECURE_SETTINGS 权限时退回告警，绝不静默失效。
                try {
                    // root 模式触控/按键走 su input，不依赖无障碍服务实例，不用告警。
                    // 无障碍仍会自动补回（双指手势/剪贴板需要），但缺失不阻断主路径。
                    if (!Root.available() && InjectService.get() == null) {
                        if (!restoreAccessibility() && !injectWarned) {
                            injectWarned = true;
                            sendLog("accessibility disabled: touch/key will not work");
                            foreground("无障碍未开启，触控不可用：请到设置里打开");
                        }
                    } else {
                        injectWarned = false;
                    }
                } catch (Exception ignored) {}
                // 远程可观测：帧数、是否在采集、当前档位、多久没出帧
                try {
                    JSONObject st = new JSONObject();
                    st.put("t", "stat");
                    st.put("frames", frameCount);
                    st.put("capturing", capture != null);
                    st.put("quality", prefs.quality());
                    st.put("max", prefs.maxSize());
                    st.put("idleMs", System.currentTimeMillis() - lastFrameAt);
                    st.put("rtc", rtc != null);
                    st.put("watching", watching);
                    st.put("screenLock", false);
                    st.put("inject", Root.available() || InjectService.enabled());
                    st.put("stream", RootStream.isAlive());   // 实时注入通道是否在线
                    ws.sendText(st.toString());
                } catch (Exception ignored) {}
            }
            // 无人观看：被控服务仍在线注册（开机自启照常），但不占用编码器、不持亮屏锁，
            // 手机按用户设定的超时自动熄屏，恢复成一台正常手机。
            if (!watching) {
                if (capture != null) {
                    Log.i(TAG, "no viewer -> stop capture, release screen lock");
                    stopCapture();
                    foreground("已注册 · 等待连接");
                }
            } else {
                // 采集整个丢了（投屏被系统回收/P2P 用废/screenrecord 退出）：有人看才重建，
                // 别等下一轮 attach。root 模式不需要任何授权。
                if (capture == null && registered) {
                    Log.w(TAG, "watchdog: capture missing, restart");
                    if (Root.available() || projection != null) {
                        startCapture();
                    } else if (System.currentTimeMillis() - lastPromptAt > 60_000) {
                        // 非 root 且没有投屏授权：把主界面拉起来，它会在 onResume
                        // 里静默重新申请（装机脚本已放行 PROJECT_MEDIA，不会弹窗）。限流 60s。
                        lastPromptAt = System.currentTimeMillis();
                        sendLog("capture lost, ask activity to re-auth");
                        try {
                            Intent it = new Intent(AgentService.this, MainActivity.class);
                            it.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP);
                            startActivity(it);
                        } catch (Exception e) {
                            Log.w(TAG, "cannot launch MainActivity", e);
                        }
                    }
                }
            }
            // 看门狗：采集在跑却 20 秒一帧没出（编码器卡死/投屏被回收），直接重建
            if (watching && capture != null && System.currentTimeMillis() - lastFrameAt > 20_000) {
                Log.w(TAG, "watchdog: no frame for 20s, restart capture");
                sendLog("watchdog: restart capture after 20s silence");
                lastFrameAt = System.currentTimeMillis();
                frameCount++;
                stopCapture();
                startCapture();
                foreground("采集已重启");
            }
            // 空闲 3 分钟没人操作：把码率降到 600k，画面还在但不白烧流量；一有输入就恢复
            if (watching && capture != null && !idleDowngraded
                    && System.currentTimeMillis() - lastInputAt > 180_000) {
                idleDowngraded = true;
                capture.setQuality(600_000, prefs.qualityFps());
                Log.i(TAG, "idle 3min -> downgrade bitrate");
            }
            handler.removeCallbacks(this);
            handler.postDelayed(this, 15000);
        }
    };

    @Override public void onCreate() {
        super.onCreate();
        alive = true;
        running = this;
        // 非 root 兜底：登记系统持久化周期任务。即使 /su/su.d 失效、MIUI 拦住开机广播，
        // system_server 也会在重启后按 15 分钟周期把服务拉回来。
        HealJobService.schedule(this);
        // root helper（app_process）需要本机 APK 作为 CLASSPATH，服务创建时缓存一次。
        Root.init(this);
        // 后台预热常驻注入进程，别让第一次点击承担 su + app_process 的启动开销。
        // 开机早期 SuperSU 可能还没就绪，补两次延迟重试；已连上就不再尝试。
        for (long delay : new long[]{0, 5000, 15000}) {
            handler.postDelayed(() -> {
                if (!stopping && !RootStream.isAlive()) {
                    inputExec.execute(() -> { if (Root.available()) RootStream.warmup(); });
                }
            }, delay);
        }
        prefs = new Prefs(this);
        // 坐标与采集必须用同一个坐标系。getResources().getDisplayMetrics() 在 MIUI 上
        // 返回的是「应用可用区」：小米8 UD 实测 1080x2028（已扣掉 130px 状态栏），
        // 而 screenrecord / MediaProjection 采集的是整块逻辑显示区 1080x2158。
        // 控制端按画面百分比发坐标，若用 2028 缩放，落点会越往下偏得越多
        // （30% 处偏 39px、底部偏 130px），表现就是「必须点下面一点才生效」。
        // 这里改用 Display.getRealMetrics()，与采集尺寸保持一致。
        DisplayMetrics dm = getResources().getDisplayMetrics();
        screenW = dm.widthPixels;
        screenH = dm.heightPixels;
        try {
            android.view.WindowManager wm =
                    (android.view.WindowManager) getSystemService(Context.WINDOW_SERVICE);
            android.view.Display display = wm == null ? null : wm.getDefaultDisplay();
            if (display != null) {
                DisplayMetrics real = new DisplayMetrics();
                display.getRealMetrics(real);
                if (real.widthPixels > 0 && real.heightPixels > 0) {
                    Log.i(TAG, "display metrics: config=" + screenW + "x" + screenH
                            + " real=" + real.widthPixels + "x" + real.heightPixels);
                    screenW = real.widthPixels;
                    screenH = real.heightPixels;
                }
            }
        } catch (Throwable t) {
            Log.w(TAG, "getRealMetrics failed, fallback to config metrics", t);
        }
        recomputeCapSize();
        dpi = dm.densityDpi;
        createChannel();
        // 被控端要 7x24 可达：持一个 partial 唤醒锁，避免息屏后系统冻结进程、
        // 把长连接 RST 掉（日志里大量 "connection reset by peer" 就是这个）。
        try {
            PowerManager pm = (PowerManager) getSystemService(Context.POWER_SERVICE);
            if (pm != null) {
                wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "padrelay:agent");
                wakeLock.setReferenceCounted(false);
                wakeLock.acquire();
                Log.i(TAG, "wake lock acquired");
            }
        } catch (Exception e) {
            Log.w(TAG, "wake lock failed", e);
        }
        // Wi-Fi 省电模式会造成周期性 50-200ms 的 RTT 尖刺（802.11 PSM），
        // 实时画面最怕这个。HIGH_PERF 在 API<34 直接生效，34+ 会自动映射成 LOW_LATENCY。
        try {
            android.net.wifi.WifiManager wm = (android.net.wifi.WifiManager)
                    getApplicationContext().getSystemService(Context.WIFI_SERVICE);
            if (wm != null) {
                wifiLock = wm.createWifiLock(
                        android.net.wifi.WifiManager.WIFI_MODE_FULL_HIGH_PERF, "padrelay:wifi");
                wifiLock.setReferenceCounted(false);
                wifiLock.acquire();
                Log.i(TAG, "wifi lock acquired");
            }
        } catch (Exception e) {
            Log.w(TAG, "wifi lock failed", e);
        }
        armWatchdog(this);
        ensureHeartbeat();
        registerClipboardWatch();
        // 组网保活：被控端多是移动使用，WiFi↔4G 切换/运营商 NAT 超时会让 EasyTier 掉线，
        // 掉线后这台设备在 10.42.0.x 上就彻底不可达（中继在 NAT 后没有入站端口，
        // 推不了包也开不了 shell）。守护跟着被控服务一起起停。
        MeshGuard.start(this);
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent != null ? intent.getAction() : null;
        Log.i(TAG, "onStartCommand action=" + action + " startId=" + startId);
        if (ACTION_STOP.equals(action)) {
            InjectService.releaseTouch();
            stopping = true;
            // 用户/运维显式停止：清掉「允许被控」标志，避免下次打开主界面又被自拉起来。
            prefs.setAgentOn(false);
            watching = false;
            cancelWatchdog(this);
            // 用户显式停止：连兜底任务一起撤掉，别去跟用户对着干。
            HealJobService.cancel(this);
            handler.removeCallbacksAndMessages(null);
            if (ws != null) ws.close();
            stopCapture();
            stopForeground(true);
            stopSelf();
            return START_NOT_STICKY;
        }
        if (ACTION_WATCHDOG.equals(action)) {
            // 系统闹钟唤醒（即使进程被冻结过）：续约闹钟、把心跳和连接都拉回来。
            stopping = false;
            // 闹钟可能冷启动服务，必须在 5 秒内 startForeground，否则系统会杀进程。
            foreground(ws != null && registered ? "已注册 · " + prefs.id() : "正在连接中继…");
            armWatchdog(this);
            ensureHeartbeat();
            ensureConnection();
            return START_STICKY;
        }
        stopping = false;
        foreground("正在连接中继…");

        if (ACTION_START.equals(action) && intent != null) {
            Intent data = intent.getParcelableExtra("projection");
            if (data != null) {
                projectionData = data;
                if (projection == null) {
                    try {
                        // Android 14+ 要求 getMediaProjection() 前先有 mediaProjection 类型的
                        // FGS 在跑；走到这里说明用户刚点完系统授权弹窗，此刻切类型不会被
                        // signature 权限检查拦下（有 pending 的授权 token）。
                        if (Build.VERSION.SDK_INT >= 34) {
                            fgWithType("投屏授权中…", ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION);
                        }
                        MediaProjectionManager m = (MediaProjectionManager)
                                getSystemService(Context.MEDIA_PROJECTION_SERVICE);
                        projection = m.getMediaProjection(Activity.RESULT_OK, data);
                        projectionReady = true;
                        foreground("投屏已授权 · 等待连接");
                    } catch (Exception e) {
                        projection = null;
                        projectionReady = false;
                        foreground("投屏授权未生效，请重新授权");
                    }
                }
            }
        }
        if (projection == null && !Root.available()) {
            foreground("需要点一次投屏授权");
        }
        ensureConnection();
        ensureHeartbeat();
        return START_STICKY;
    }

    @Override public void onDestroy() {
        InjectService.releaseTouch();
        stopping = true;
        alive = false;
        watching = false;
        if (running == this) running = null;
        unregisterClipboardWatch();
        abortAllTransfers();
        MeshGuard.stop();
        // 注意：系统杀服务后由 START_STICKY 重建，闹钟不解约；只有显式 STOP 才取消。
        handler.removeCallbacksAndMessages(null);
        inputExec.shutdownNow();
        RootStream.shutdown();
        if (ws != null) ws.close();
        stopRtc();
        stopCapture();
        projectionReady = false;
        try { if (wakeLock != null && wakeLock.isHeld()) wakeLock.release(); } catch (Exception ignored) {}
        try { if (wifiLock != null && wifiLock.isHeld()) wifiLock.release(); } catch (Exception ignored) {}
        super.onDestroy();
    }

    @Override public IBinder onBind(Intent i) { return null; }

    /**
     * 幂等建连。onClosed 回调、心跳看门狗、AlarmManager 唤醒、CMD_START 广播
     * 四条路径都可能同时调到这里：gen 作废旧实例回调，connecting + 最小间隔挡并发，
     * 避免像以前那样两个 WsClient 互相把对方踢下线（日志里的 RST / EOF 就是这么来的）。
     */
    private synchronized void connect() {
        if (stopping || !prefs.configured()) return;
        long now = System.currentTimeMillis();
        if (connecting && now - connectStartedAt < CONNECT_INFLIGHT_MS) return;
        if (now - connectStartedAt < CONNECT_MIN_GAP_MS) return;
        WsClient cur = ws;
        if (cur != null && cur.isRunning() && now - cur.lastReceiveAt() < WS_STALE_MS) return;

        connecting = true;
        connectStartedAt = now;
        registered = false;
        final int gen = ++connGen;
        Log.i(TAG, "connect gen=" + gen + " server=" + prefs.server());
        WsClient old = ws;
        ws = new WsClient(prefs.deviceWsUrl(), new WsClient.Listener() {
            @Override public void onOpen() {
                if (gen != connGen) return;
                connecting = false;
                Log.i(TAG, "onOpen -> register gen=" + gen);
                reconnectTries = 0;   // 连上了才清零，退避才有意义
                handler.post(() -> {
                    if (gen == connGen) { register(); foreground("已连上中继"); }
                });
            }

            @Override public void onText(String text) {
                if (gen != connGen) return;
                Log.i(TAG, "recv: " + text.substring(0, Math.min(160, text.length())));
                handler.post(() -> { if (gen == connGen) handle(text); });
            }

            @Override public void onClosed(String reason) {
                if (gen != connGen) return;   // 已被新连接取代，别覆盖新状态
                Log.w(TAG, "onClosed reason=" + reason + " gen=" + gen);
                registered = false;
                connecting = false;
                // 链路断了就把观看状态清掉：否则一次没送达的 stop 会让屏幕永久常亮。
                // 服务端在设备重连且仍有人观看时会补发 start，观看状态可自愈。
                watching = false;
                handler.post(() -> {
                    if (gen != connGen) return;
                    InjectService.releaseTouch();
                    stopCapture();
                });
                if (!stopping) {
                    // 退避重连：网络真断时别每 3 秒猛敲一次服务端
                    long wait = Math.min(3000L * (1 + reconnectTries), 15000L);
                    reconnectTries++;
                    foreground("连接断开，" + (wait / 1000) + " 秒后重连");
                    handler.postDelayed(AgentService.this::ensureConnection, wait);
                }
            }
        });
        if (old != null) { try { old.close(); } catch (Exception ignored) {} }
        ws.connect();
        ensureHeartbeat();
    }

    /** 不依赖 onClosed 回调的连接看门狗：每轮心跳都跑，僵死/无 ACK 都能自愈。 */
    private void ensureConnection() {
        if (stopping || !prefs.configured()) return;
        long now = System.currentTimeMillis();
        WsClient c = ws;
        boolean alive = c != null && c.isRunning()
                && (now - c.lastReceiveAt()) < WS_STALE_MS;
        boolean ackMissing = alive && !registered
                && (now - connectStartedAt) > 60_000;
        if (alive && !ackMissing) return;
        Log.w(TAG, "watchdog: " + (alive ? "registered ack missing" : "ws not alive")
                + ", force reconnect");
        connect();
    }

    /** 全局只保留一条心跳链；进程被唤醒后重新排队，避免重复 Runnable。 */
    private void ensureHeartbeat() {
        handler.removeCallbacks(heartbeat);
        handler.postDelayed(heartbeat, 15_000);
    }

    private static PendingIntent watchdogIntent(Context c) {
        Intent i = new Intent(c, AgentService.class);
        i.setAction(ACTION_WATCHDOG);
        int flags = PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE;
        // getForegroundService 是 API26 才有；Android 6.0 用 getService 唤醒同一个服务。
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            return PendingIntent.getForegroundService(c, WATCHDOG_REQ, i, flags);
        }
        return PendingIntent.getService(c, WATCHDOG_REQ, i, flags);
    }

    /** 系统级闹钟：厂商把进程冻结（State=D）时 Java 定时器不跑，靠它把服务唤醒。 */
    public static void armWatchdog(Context c) {
        try {
            AlarmManager am = (AlarmManager) c.getSystemService(Context.ALARM_SERVICE);
            if (am == null) return;
            am.setAndAllowWhileIdle(AlarmManager.ELAPSED_REALTIME_WAKEUP,
                    SystemClock.elapsedRealtime() + WATCHDOG_INTERVAL_MS,
                    watchdogIntent(c));
        } catch (Exception e) {
            Log.w(TAG, "arm watchdog failed", e);
        }
    }

    private static void cancelWatchdog(Context c) {
        try {
            AlarmManager am = (AlarmManager) c.getSystemService(Context.ALARM_SERVICE);
            if (am != null) am.cancel(watchdogIntent(c));
        } catch (Exception ignored) {}
    }

    /**
     * 覆盖安装 / 进程重启后系统常把第三方无障碍服务从 enable 列表里剔除。
     * 装机脚本通过 adb 授予 WRITE_SECURE_SETTINGS 后，这里就能自己补回去；
     * 没授权则退回通知栏告警，绝不静默失效。
     */
    private boolean restoreAccessibility() {
        long now = System.currentTimeMillis();
        if (now - lastRestoreAt < 60_000) return lastRestoreOk;
        lastRestoreAt = now;
        try {
            String svc = getPackageName() + "/" + InjectService.class.getName();
            String cur = Settings.Secure.getString(getContentResolver(),
                    Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES);
            if (cur != null && cur.contains(svc)) { lastRestoreOk = true; return true; }
            String merged = (cur == null || cur.isEmpty() || "null".equals(cur))
                    ? svc : cur + ":" + svc;
            Settings.Secure.putString(getContentResolver(),
                    Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES, merged);
            sendLog("watchdog: accessibility service restored");
            lastRestoreOk = true;
            return true;
        } catch (Exception e) {
            Log.w(TAG, "restore accessibility failed (needs WRITE_SECURE_SETTINGS)", e);
            lastRestoreOk = false;
            return false;
        }
    }

    /** 取本机内网 IPv4（wlan/eth 优先），供控制端做同网段直连。 */
    private String lanIp() {
        try {
            String fallback = null;
            java.util.Enumeration<java.net.NetworkInterface> ifs =
                    java.net.NetworkInterface.getNetworkInterfaces();
            while (ifs != null && ifs.hasMoreElements()) {
                java.net.NetworkInterface ni = ifs.nextElement();
                if (ni == null || !ni.isUp() || ni.isLoopback()) continue;
                for (java.net.InterfaceAddress ia : ni.getInterfaceAddresses()) {
                    java.net.InetAddress a = ia.getAddress();
                    if (a == null || !(a instanceof java.net.Inet4Address) || !a.isSiteLocalAddress()) {
                        continue;
                    }
                    String host = a.getHostAddress();
                    String name = ni.getName() == null ? "" : ni.getName();
                    if (name.startsWith("wlan") || name.startsWith("eth") || name.startsWith("ap")) {
                        return host;
                    }
                    if (fallback == null) fallback = host;
                }
            }
            return fallback;
        } catch (Exception e) {
            return null;
        }
    }

    /** 每次收到遥控输入就调用：既用来做「空闲自动降码率」，也用来恢复画质。 */
    private void markInput() {
        lastInputAt = System.currentTimeMillis();
        if (idleDowngraded) {
            idleDowngraded = false;
            if (capture != null) capture.setQuality(prefs.qualityBitrate(), prefs.qualityFps());
        }
    }

    /** 按「长边上限」重算采集尺寸（控制端切分辨率档位时调用），保持偶数对齐编码器要求。 */
    private void recomputeCapSize() {
        int max = prefs.maxSize();
        float scale = Math.min(1f, (float) max / Math.max(screenW, screenH));
        int w = Math.max(320, (int) (screenW * scale / 2) * 2);
        int h = Math.max(240, (int) (screenH * scale / 2) * 2);
        if (w != capW || h != capH) {
            Log.i(TAG, "capture size " + capW + "x" + capH + " -> " + w + "x" + h);
        }
        capW = w;
        capH = h;
    }

    private void register() {
        if (ws == null) return;
        try {
            JSONObject r = new JSONObject();
            r.put("t", "register");
            r.put("username", prefs.username());
            r.put("password", prefs.password());
            r.put("id", prefs.id());
            r.put("name", prefs.name());
            r.put("width", capW > 0 ? capW : screenW);
            r.put("height", capH > 0 ? capH : screenH);
            boolean rooted = Root.available();
            r.put("rooted", rooted);
            JSONArray caps = new JSONArray();
            caps.put("h264").put("touch").put("snapshot").put("clip").put("file");
            if (!rooted) caps.put("h264-au");
            // rtc2 = 已修好「中继采集与 WebRTC 抢同一个投屏授权」的顺序问题；
            // 控制端只对带这个标记的设备发起 P2P，旧版本继续走中继。
            if (projection != null) {
                caps.put("rtc2");
                caps.put("dc");     // 支持走 DataChannel 传控制指令
            }
            if (Root.available()) caps.put("root");
            if (projection == null && !Root.available()) caps.put("need_auth");
            r.put("caps", caps);
            String lan = lanIp();
            if (lan != null) r.put("lan_ip", lan);
            String body = r.toString();
            boolean sent = ws.sendText(body);
            Log.i(TAG, "register sent=" + sent + " bodyLen=" + body.length()
                    + " id=" + prefs.id());
        } catch (Exception e) {
            Log.e(TAG, "register failed", e);
        }
    }

    private void handle(String text) {
        try {
            JSONObject m = new JSONObject(text);
            String t = m.optString("t");
            switch (t) {
                case "registered":
                    registered = true;
                    foreground("已注册 · " + prefs.id());
                    break;
                case "error":
                    foreground("服务端拒绝: " + m.optString("msg"));
                    break;
                case "start":
                    // 有人开始看画面：标记观看中并唤醒屏幕，再启动采集。
                    // 手机可能已经按用户设定熄屏，只发 WAKEUP、不改系统熄屏时长、不绕过锁屏。
                    watching = true;
                    wakeScreen();
                    startCapture();
                    foreground("正在投屏");
                    break;
                case "stop":
                    InjectService.releaseTouch();
                    abortAllTransfers();
                    // 最后一个控制端离开：立刻停采集并释放亮屏锁，屏幕按用户超时自然熄灭。
                    watching = false;
                    if (rtc != null) stopRtc();
                    stopCapture();
                    foreground("已注册 · 等待连接");
                    break;
                case "keyframe":
                    // 控制端刚 attach：立刻吐一个 IDR，避免它等到下一次自然关键帧
                    if (capture != null) capture.requestKeyFrame();
                    break;
                case "file": {
                    handleIncomingFile(m);
                    break;
                }
                case "text": {
                    // 1.3.8：ASCII 走 su input text；中文/任意 Unicode 走剪贴板 + KEYCODE_PASTE。
                    // 两条 root 路径都不需要无障碍；只有非 root 或 root helper 失效才回落 ACTION_SET_TEXT。
                    String payload = m.optString("text", "");
                    boolean done = false;
                    if (Root.available()) {
                        done = RootInput.text(payload);
                        if (!done) done = RootInput.paste(payload);
                    }
                    if (!done) {
                        InjectService i = InjectService.get();
                        if (i != null) i.typeText(payload);
                    }
                    markInput();
                    break;
                }
                case "scroll2": {
                    float x = (float) m.optDouble("x", 0.5);
                    float y = (float) m.optDouble("y", 0.5);
                    float dx = (float) m.optDouble("dx", 0);
                    float dy = (float) m.optDouble("dy", 0);
                    if (Math.abs(dx) < 1 && Math.abs(dy) < 1) dy = 120;
                    boolean done = Math.abs(dx) < Math.abs(dy)
                            && Root.available()
                            && RootInput.scrollTwo(x, y, dy, screenW, screenH);
                    if (!done) {
                        InjectService i = InjectService.get();
                        if (i != null) i.scrollTwo(x, y, dx, dy, screenW, screenH);
                    }
                    markInput();
                    break;
                }
                case "pinch": {
                    float x = (float) m.optDouble("x");
                    float y = (float) m.optDouble("y");
                    float d1 = (float) m.optDouble("d1", 200);
                    float d2 = (float) m.optDouble("d2", 400);
                    float a = (float) m.optDouble("a", 0);
                    boolean done = Root.available()
                            && RootInput.pinch(x, y, d1, d2, a, screenW, screenH);
                    if (!done) {
                        InjectService i = InjectService.get();
                        if (i != null) i.pinch(x, y, d1, d2, a, screenW, screenH);
                    }
                    markInput();
                    break;
                }
                case "clip": {
                    String a = m.optString("a");
                    if ("set".equals(a)) {
                        String payload = m.optString("text", "");
                        lastSyncedClip = payload;
                        boolean done = Root.available() && RootInput.setClipboard(payload);
                        if (!done) {
                            InjectService i = InjectService.get();
                            if (i != null) i.setClipboard(payload);
                        }
                    } else if ("get".equals(a)) {
                        // App 后台读剪贴板在 Android 10+ 会被拒；root helper 通过 IClipboard 读不受限。
                        String clip = readCurrentDeviceClipboard();
                        lastSyncedClip = clip == null ? "" : clip;
                        pushClipboardValue(lastSyncedClip, m.optBoolean("auto", false));
                    }
                    break;
                }
                case "touch": {
                    markInput();
                    final String a = m.optString("a");
                    final int b = m.optInt("b", 0);
                    final float x = (float) m.optDouble("x"), y = (float) m.optDouble("y");
                    if (b == 2) {
                        // Android treats secondary mouse button as system Back.
                        if ("down".equals(a) || "click".equals(a)) dispatchKey("back");
                        break;
                    }
                    if (Root.available()) {
                        // 注入绝不能占主线程 Handler：单线程保序，连点不再互相踩 path。
                        // 熄屏时先唤醒再注入，否则这一次 down 会被系统直接丢弃。
                        inputExec.execute(() -> {
                            ensureAwake();
                            dispatchRootTouch(a, x, y);
                        });
                    } else {
                        ensureAwake();
                        InjectService i = InjectService.get();
                        if (i != null) dispatchA11yTouch(i, a, x, y);
                    }
                    break;
                }
                case "key": {
                    markInput();
                    String phase = m.optString("a", "");
                    if ("up".equalsIgnoreCase(phase)) break;
                    String raw = m.optString("k");
                    org.json.JSONArray mods = m.optJSONArray("mods");
                    if (mods != null && mods.length() > 0 && raw != null && !raw.contains("+")) {
                        StringBuilder sb = new StringBuilder();
                        for (int idx = 0; idx < mods.length(); idx++) {
                            String mod = mods.optString(idx, "");
                            if (!mod.isEmpty()) sb.append(mod.toLowerCase()).append('+');
                        }
                        raw = sb.append(raw).toString();
                    }
                    dispatchKey(raw);
                    break;
                }
                case "cmd": {
                    String c = m.optString("c");
                    if ("snapshot".equals(c)) sendSnapshot();
                    else if ("wake".equals(c) || "power".equals(c)) {
                        if (!Root.available() || !RootInput.key("power")) {
                            InjectService i = InjectService.get();
                            if (i != null) i.key("power");
                        }
                    }
                    break;
                }
                case "quality": {
                    // 控制端切画质档位（流畅/均衡/高清）与分辨率上限，立刻生效并记住
                    int prevBitrate = prefs.qualityBitrate();
                    String q = m.optString("level", "mid");
                    prefs.setQuality(q);
                    int newBitrate = prefs.qualityBitrate();
                    int wantMax = m.optInt("max", 0);
                    boolean resize = false;
                    if (wantMax > 0 && wantMax != prefs.maxSize()) {
                        prefs.setMaxSize(wantMax);
                        int oldW = capW, oldH = capH;
                        recomputeCapSize();
                        resize = (oldW != capW || oldH != capH);
                    }
                    if (capture != null) {
                        if (resize) {
                            // 分辨率变了必须重建编码器，否则画面比例对不上
                            stopCapture();
                            startCapture();
                        } else {
                            capture.setQuality(newBitrate, prefs.qualityFps());
                            // root screenrecord 仅在进程启动时读取 --bit-rate，码率变更时立即轮转使新档位生效
                            if (capture.isRootMode() && capture.isRunning() && prevBitrate != newBitrate) {
                                capture.requestKeyFrame();
                            }
                        }
                    }
                    Log.i(TAG, "quality -> " + q + " (" + newBitrate + "bps)");
                    break;
                }
                case "relay":
                    // 控制端切 P2P 成功后让设备停掉中继采集，别让两路编码同时跑；
                    // 反过来回落中继时，把 WebRTC 会话也收掉，把投屏让回给中继采集。
                    // 两条路径都代表「有人在看」，只是承载通道不同，观看状态保持不变。
                    if (m.optBoolean("on", true)) {
                        watching = true;
                        stopRtc();
                        startCapture();
                        foreground("中继画面已开启");
                    } else {
                        watching = true;   // P2P 直连同样是有人观看，但同样不保亮，照常 30s 熄屏
                        stopCapture();
                        foreground("P2P 直连中");
                    }
                    break;
                case "rtc": {
                    String a = m.optString("a");
                    if ("offer".equals(a)) {
                        // P2P 协商同样按需唤醒，随后遵循系统的熄屏时间。
                        watching = true;
                        wakeScreen();
                        startRtc(m.optString("sdp"), m.optJSONArray("ice"));
                    }
                    else if ("candidate".equals(a) && rtc != null)
                        rtc.onCandidate(m.optString("mid"), m.optInt("mline"), m.optString("cand"));
                    else if ("bye".equals(a)) stopRtc();
                    break;
                }
                default: break;
            }
        } catch (Exception e) {
            Log.e(TAG, "handle failed", e);
        }
    }

    private void dispatchRootTouch(String a, float x, float y) {
        if ("click".equals(a)) {
            RootInput.touch("down", x, y, screenW, screenH);
            RootInput.touch("up", x, y, screenW, screenH);
        } else if ("dblclick".equals(a)) {
            RootInput.touch("down", x, y, screenW, screenH);
            RootInput.touch("up", x, y, screenW, screenH);
            try { Thread.sleep(60); } catch (InterruptedException ignored) {}
            RootInput.touch("down", x, y, screenW, screenH);
            RootInput.touch("up", x, y, screenW, screenH);
        } else {
            RootInput.touch(a, x, y, screenW, screenH);
        }
    }

    private void dispatchA11yTouch(InjectService i, String a, float x, float y) {
        if ("click".equals(a)) {
            i.touch("down", x, y, screenW, screenH);
            i.touch("up", x, y, screenW, screenH);
        } else if ("dblclick".equals(a)) {
            i.touch("down", x, y, screenW, screenH);
            i.touch("up", x, y, screenW, screenH);
            handler.postDelayed(() -> {
                InjectService s = InjectService.get();
                if (s != null) {
                    s.touch("down", x, y, screenW, screenH);
                    s.touch("up", x, y, screenW, screenH);
                }
            }, 90);
        } else {
            i.touch(a, x, y, screenW, screenH);
        }
    }

    private void dispatchKey(final String k) {
        if (k == null || k.isEmpty()) return;
        // power 是亮屏/息屏切换键：息屏时不能先 ensureAwake() 再发 KEYCODE_POWER，否则刚唤醒 180ms 又被立刻按灭。
        final boolean isPower = "power".equalsIgnoreCase(k.trim());
        if (Root.available()) {
            inputExec.execute(() -> {
                if (!isPower) ensureAwake();
                if (!RootInput.key(k)) {
                    handler.post(() -> {
                        InjectService i = InjectService.get();
                        if (i != null) i.key(k);
                    });
                }
            });
        } else {
            if (!isPower) ensureAwake();
            InjectService i = InjectService.get();
            if (i != null) i.key(k);
        }
    }

    /** 控制端发来 offer：起一路 WebRTC（P2P 优先，打不通由控制端自己回落 WS 中继）。 */
    private void startRtc(String sdp, JSONArray ice) {
        if (projection == null) {
            foreground("没有投屏授权，P2P 不可用");
            return;
        }
        if (rtc == null) {
            // 先停中继那路采集：同一个投屏授权上不要同时挂两个虚拟屏。
            // 打洞失败时控制端会发 relay:on=true，再把投屏让回中继。
            stopCapture();
            rtc = new WebRtcSession(this, projection, capW, capH, dpi, 30,
                    msg -> { if (ws != null) ws.sendText(msg.toString()); },
                    json -> handler.post(() -> handle(json)));
            rtc.start();
            foreground("P2P 采集中");
        }
        rtc.onOffer(sdp, ice);
    }

    private String readCurrentDeviceClipboard() {
        String clip = Root.available() ? RootInput.getClipboard() : null;
        if (clip == null) {
            InjectService i = InjectService.get();
            if (i != null) clip = i.getClipboard();
        }
        return clip;
    }

    private void pushClipboardValue(String text, boolean auto) {
        if (ws == null || !registered) return;
        JSONObject o = new JSONObject();
        try {
            o.put("t", "clip");
            o.put("a", "value");
            o.put("text", text == null ? "" : text);
            if (auto) o.put("auto", true);
            ws.sendText(o.toString());
        } catch (Exception ignored) {}
    }

    private void registerClipboardWatch() {
        try {
            final android.content.ClipboardManager cm =
                    (android.content.ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
            if (cm == null) return;
            clipListener = () -> {
                if (!watching || !registered) return;
                inputExec.execute(() -> {
                    String clip = readCurrentDeviceClipboard();
                    if (clip != null && !clip.isEmpty() && !clip.equals(lastSyncedClip)) {
                        lastSyncedClip = clip;
                        pushClipboardValue(clip, true);
                    }
                });
            };
            cm.addPrimaryClipChangedListener(clipListener);
        } catch (Exception e) {
            Log.w(TAG, "registerClipboardWatch failed", e);
        }
    }

    private void unregisterClipboardWatch() {
        try {
            if (clipListener != null) {
                android.content.ClipboardManager cm =
                        (android.content.ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
                if (cm != null) cm.removePrimaryClipChangedListener(clipListener);
                clipListener = null;
            }
        } catch (Exception ignored) {}
    }

    private void abortAllTransfers() {
        for (IncomingTransfer tr : activeTransfers.values()) {
            try { tr.out.close(); } catch (Exception ignored) {}
            try {
                if (tr.mediaUri != null) getContentResolver().delete(tr.mediaUri, null, null);
                if (tr.legacyFile != null) tr.legacyFile.delete();
            } catch (Exception ignored) {}
        }
        activeTransfers.clear();
    }

    private void sendFileAck(String id, String name, String action, String target, String errMsg, long written) {
        if (ws == null || !registered) return;
        try {
            JSONObject o = new JSONObject();
            o.put("t", "file");
            o.put("a", action);
            if (id != null && !id.isEmpty()) o.put("id", id);
            if (name != null) o.put("name", name);
            if (target != null) o.put("target", target);
            if (errMsg != null) o.put("msg", errMsg);
            if (written > 0) o.put("written", written);
            ws.sendText(o.toString());
        } catch (Exception ignored) {}
    }

    private static String guessMimeType(String safeName) {
        int dot = safeName.lastIndexOf('.');
        if (dot >= 0 && dot + 1 < safeName.length()) {
            String ext = safeName.substring(dot + 1).toLowerCase(java.util.Locale.ROOT);
            String mime = android.webkit.MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext);
            if (mime != null && !mime.isEmpty()) return mime;
        }
        return "application/octet-stream";
    }

    private IncomingTransfer openDownloadStream(String id, String rawName, boolean targeted, float x, float y) throws Exception {
        String safe = (rawName == null || rawName.trim().isEmpty() ? "upload.bin" : rawName.trim())
                .replaceAll("[\\\\/:*?\"<>|]", "_");
        if (android.os.Build.VERSION.SDK_INT >= 29) {
            android.content.ContentValues cv = new android.content.ContentValues();
            cv.put(android.provider.MediaStore.Downloads.DISPLAY_NAME, safe);
            cv.put(android.provider.MediaStore.Downloads.MIME_TYPE, guessMimeType(safe));
            cv.put(android.provider.MediaStore.Downloads.IS_PENDING, 1);
            android.net.Uri uri = getContentResolver()
                    .insert(android.provider.MediaStore.Downloads.EXTERNAL_CONTENT_URI, cv);
            if (uri == null) throw new Exception("MediaStore 创建文件失败");
            java.io.OutputStream os = getContentResolver().openOutputStream(uri);
            if (os == null) throw new Exception("打开输出流失败");
            return new IncomingTransfer(id, safe, os, uri, null, targeted, x, y);
        } else {
            java.io.File dir = android.os.Environment.getExternalStoragePublicDirectory(
                    android.os.Environment.DIRECTORY_DOWNLOADS);
            if (!dir.exists()) dir.mkdirs();
            java.io.File dest = new java.io.File(dir, safe);
            return new IncomingTransfer(id, safe, new java.io.FileOutputStream(dest), null, dest, targeted, x, y);
        }
    }

    private void finalizeTransfer(IncomingTransfer tr) throws Exception {
        tr.out.close();
        if (tr.mediaUri != null && android.os.Build.VERSION.SDK_INT >= 29) {
            android.content.ContentValues cv = new android.content.ContentValues();
            cv.put(android.provider.MediaStore.Downloads.IS_PENDING, 0);
            getContentResolver().update(tr.mediaUri, cv, null, null);
        }
        String targetDesc = "Download/" + tr.safeName;
        // 若为拖放目标坐标投递，先将文件 URI 写入系统剪贴板，再激活落点控件并尝试直接粘贴到目标位置
        if (tr.targeted) {
            final float tx = tr.x, ty = tr.y;
            if (tr.mediaUri != null) {
                handler.post(() -> {
                    try {
                        android.content.ClipboardManager cm =
                                (android.content.ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
                        if (cm != null) {
                            cm.setPrimaryClip(android.content.ClipData.newUri(
                                    getContentResolver(), tr.safeName, tr.mediaUri));
                        }
                    } catch (Exception ignored) {}
                });
            }
            if (Root.available()) {
                inputExec.execute(() -> {
                    ensureAwake();
                    dispatchRootTouch("click", tx, ty);
                    try { Thread.sleep(120); } catch (InterruptedException ignored) {}
                    RootInput.key("ctrl+v");
                });
            } else {
                InjectService i = InjectService.get();
                if (i != null) {
                    dispatchA11yTouch(i, "click", tx, ty);
                    handler.postDelayed(() -> dispatchKey("ctrl+v"), 130);
                }
            }
            targetDesc = "Download/" + tr.safeName + "（已投递至目标落点）";
        }
        foreground("已接收文件 " + tr.safeName);
        sendLog("file saved: " + tr.safeName + " " + tr.written + "B");
        sendFileAck(tr.id, tr.safeName, "saved", targetDesc, null, tr.written);
    }

    /** 支持单帧（兼容旧控制端）与 begin/chunk/end 分片流式上传及目标落点投递。 */
    private void handleIncomingFile(JSONObject m) {
        String action = m.optString("a", "");
        String id = m.optString("id", "");
        String name = m.optString("name", "upload.bin");
        boolean targeted = m.optBoolean("targeted", false) || (m.has("x") && m.has("y"));
        float x = (float) m.optDouble("x", 0.5);
        float y = (float) m.optDouble("y", 0.5);

        try {
            if (action.isEmpty() || "put".equals(action)) {
                byte[] data = android.util.Base64.decode(m.optString("data", ""), android.util.Base64.DEFAULT);
                IncomingTransfer tr = openDownloadStream(id, name, targeted, x, y);
                tr.out.write(data);
                tr.written = data.length;
                finalizeTransfer(tr);
            } else if ("begin".equals(action)) {
                if (id.isEmpty()) return;
                IncomingTransfer prev = activeTransfers.remove(id);
                if (prev != null) {
                    try { prev.out.close(); } catch (Exception ignored) {}
                }
                IncomingTransfer tr = openDownloadStream(id, name, targeted, x, y);
                activeTransfers.put(id, tr);
            } else if ("chunk".equals(action)) {
                IncomingTransfer tr = activeTransfers.get(id);
                if (tr == null) return;
                byte[] chunk = android.util.Base64.decode(m.optString("data", ""), android.util.Base64.DEFAULT);
                tr.out.write(chunk);
                tr.written += chunk.length;
                if (m.optBoolean("ack", false)) {
                    sendFileAck(id, tr.safeName, "ack", null, null, tr.written);
                }
            } else if ("end".equals(action)) {
                IncomingTransfer tr = activeTransfers.remove(id);
                if (tr == null) return;
                finalizeTransfer(tr);
            } else if ("abort".equals(action)) {
                IncomingTransfer tr = activeTransfers.remove(id);
                if (tr != null) {
                    try { tr.out.close(); } catch (Exception ignored) {}
                    try {
                        if (tr.mediaUri != null) getContentResolver().delete(tr.mediaUri, null, null);
                        if (tr.legacyFile != null) tr.legacyFile.delete();
                    } catch (Exception ignored) {}
                }
            }
        } catch (Exception e) {
            IncomingTransfer tr = id.isEmpty() ? null : activeTransfers.remove(id);
            if (tr != null) {
                try { tr.out.close(); } catch (Exception ignored) {}
            }
            Log.w(TAG, "save file failed", e);
            sendLog("file save failed: " + e.getMessage());
            sendFileAck(id, name, "error", null, e.getMessage(), 0);
        }
    }

    /** 把关键事件回传服务端，排查不用再靠 adb 抓 logcat。 */
    private void sendLog(String msg) {
        if (ws == null || !registered) return;
        try {
            JSONObject o = new JSONObject();
            o.put("t", "log");
            o.put("msg", msg);
            ws.sendText(o.toString());
        } catch (Exception ignored) {}
    }

    private void stopRtc() {
        if (rtc != null) {
            rtc.dispose();
            rtc = null;
            // WebRTC 在同一 MediaProjection 上建了虚拟屏，释放后该投影在本机已不可复用。
            // 不作废的话，回落中继时 startCapture 会静默失败，表现就是「连着但一帧都没有」。
            projection = null;
            projectionReady = false;
        }
    }

    private void startCapture() {
        if (capture != null) return;
        Log.i(TAG, "startCapture root=" + Root.available() + " projection=" + (projection != null));
        boolean root = Root.available();
        if (!root && projection == null) {
            foreground("缺少投屏授权，请在 App 里点一次");
            return;
        }
        capture = new CaptureManager(nal -> {
            lastFrameAt = System.currentTimeMillis();
            frameCount++;
            if (ws != null && nal.length > 0) {
                // 写队列满了会丢帧；丢了 P 帧解码端就花屏，所以立刻要一个 IDR 复位
                if (!ws.sendBinary(nal) && capture != null) capture.requestKeyFrame();
            }
        }, () -> {
            WsClient client = ws;
            if (client != null) client.sendText("{\"t\":\"video-source\",\"complete\":" + !root + "}");
        }, root, projection, capW, capH, dpi);
        capture.setQuality(prefs.qualityBitrate(), prefs.qualityFps());
        capture.start();
        if (!capture.isRunning()) {
            // 虚拟屏起不来（投屏对象已被 WebRTC 用掉/被系统回收）：
            // 立刻作废授权，MainActivity 下次回到前台会静默重新申请，采集自然恢复。
            Log.w(TAG, "startCapture failed, invalidate projection");
            sendLog("capture start failed, projection invalidated");
            capture = null;
            projection = null;
            projectionReady = false;
            foreground("投屏已失效，打开 App 自动恢复");
        }
    }

    /**
     * 控制端有输入且屏幕已熄灭时，先唤醒再注入 —— 熄屏状态下注入会被系统丢弃。
     * 只在真正熄屏时才有额外开销（一次 WAKEUP + 180ms 等待），亮屏时零成本。
     * 不刷新 screen_off_timeout：唤醒后仍按用户设定的 30 秒自然熄灭。
     */
    private void ensureAwake() {
        long now = System.currentTimeMillis();
        if (now - lastWakeAt < 1500) return;
        try {
            PowerManager pm = (PowerManager) getSystemService(Context.POWER_SERVICE);
            if (pm == null || pm.isInteractive()) return;
            lastWakeAt = now;
            wakeScreen();
            try { Thread.sleep(180); } catch (InterruptedException ignored) {}
            Log.i(TAG, "screen off -> wakeup before inject");
        } catch (Exception e) {
            Log.w(TAG, "ensureAwake failed: " + e);
        }
    }

    /**
     * 控制端刚 attach 时手机可能已经按用户设定熄屏。只发一次短促唤醒，
     * 不改 screen_off_timeout、不绕过锁屏；观看结束仍按用户超时自动休眠。
     * 与昨天 Web 版 / InjectService 的唤醒方式一致。
     */
    private void wakeScreen() {
        try {
            PowerManager pm = (PowerManager) getSystemService(Context.POWER_SERVICE);
            if (pm == null) return;
            PowerManager.WakeLock wl = pm.newWakeLock(
                    PowerManager.SCREEN_BRIGHT_WAKE_LOCK
                            | PowerManager.ACQUIRE_CAUSES_WAKEUP
                            | PowerManager.ON_AFTER_RELEASE, "padrelay:wake");
            wl.acquire(1500);
        } catch (Exception ignored) {}
    }

    private void stopCapture() {
        if (capture != null) { capture.stop(); capture = null; }
    }

    private void sendSnapshot() {
        boolean root = Root.available();
        InjectService i = InjectService.get();
        Log.i(TAG, "sendSnapshot root=" + root + " a11y=" + (i != null)
                + " projection=" + (projection != null));
        if (root) {
            // root 抓图不该依赖无障碍服务是否开启
            new Thread(() -> pushSnapshot(InjectService.rootScreencap()), "padrelay-snap").start();
            return;
        }
        if (i == null) {
            new Thread(() -> pushSnapshot(snapshotViaProjection()), "padrelay-snap-fb").start();
            return;
        }
        i.screenshot(jpg -> {
            if (jpg != null && jpg.length > 0) {
                pushSnapshot(jpg);
            } else {
                Log.w(TAG, "a11y screenshot empty -> fallback to MediaProjection");
                new Thread(() -> pushSnapshot(snapshotViaProjection()), "padrelay-snap-fb").start();
            }
        });
    }

    private void pushSnapshot(byte[] jpg) {
        if (jpg == null || jpg.length == 0) {
            Log.w(TAG, "snapshot empty, nothing to push");
            return;
        }
        try {
            JSONObject o = new JSONObject();
            o.put("t", "snapshot");
            o.put("jpg", Base64.encodeToString(jpg, Base64.NO_WRAP));
            boolean ok = ws != null && ws.sendText(o.toString());
            Log.i(TAG, "snapshot pushed ok=" + ok + " jpegBytes=" + jpg.length);
        } catch (Exception e) {
            Log.e(TAG, "snapshot push failed", e);
        }
    }

    /**
     * 非 root 兜底抓图：用已有 MediaProjection 再挂一个 ImageReader 取一帧。
     * API 31 允许同一个 MediaProjection 创建多个 VirtualDisplay（API 34+ 才限制），
     * 因此这里只作为无障碍 takeScreenshot 失败时的回落通道。
     */
    private byte[] snapshotViaProjection() {
        if (projection == null) {
            Log.w(TAG, "no projection, cannot fallback snapshot");
            return null;
        }
        ImageReader ir = null;
        VirtualDisplay vd = null;
        try {
            ir = ImageReader.newInstance(capW, capH, PixelFormat.RGBA_8888, 2);
            vd = projection.createVirtualDisplay("padrelay-snap", capW, capH, dpi,
                    DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,
                    ir.getSurface(), null, null);
            if (vd == null) return null;
            Image img = null;
            for (int k = 0; k < 25 && img == null; k++) {
                img = ir.acquireLatestImage();
                if (img == null) Thread.sleep(80);
            }
            if (img == null) {
                Log.w(TAG, "projection snapshot: no image");
                return null;
            }
            Image.Plane plane = img.getPlanes()[0];
            ByteBuffer buf = plane.getBuffer();
            int pixelStride = plane.getPixelStride();
            int rowStride = plane.getRowStride();
            int paddedW = rowStride / Math.max(1, pixelStride);
            Bitmap raw = Bitmap.createBitmap(paddedW, capH, Bitmap.Config.ARGB_8888);
            raw.copyPixelsFromBuffer(buf);
            img.close();
            Bitmap crop = Bitmap.createBitmap(raw, 0, 0, Math.min(capW, paddedW), capH);
            int w = 480, h = Math.max(1, Math.round(w * (float) capH / capW));
            Bitmap small = Bitmap.createScaledBitmap(crop, w, h, true);
            ByteArrayOutputStream o = new ByteArrayOutputStream();
            small.compress(Bitmap.CompressFormat.JPEG, 55, o);
            raw.recycle();
            crop.recycle();
            small.recycle();
            Log.i(TAG, "projection snapshot ok bytes=" + o.size());
            return o.toByteArray();
        } catch (Exception e) {
            Log.e(TAG, "projection snapshot failed", e);
            return null;
        } finally {
            if (vd != null) { try { vd.release(); } catch (Exception ignored) {} }
            if (ir != null) { try { ir.close(); } catch (Exception ignored) {} }
        }
    }

    private void createChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            NotificationManager nm = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
            NotificationChannel ch = new NotificationChannel(CHANNEL,
                    "PadRelay 常驻服务", NotificationManager.IMPORTANCE_LOW);
            ch.setDescription("被控端在线状态");
            nm.createNotificationChannel(ch);
        }
    }

    private void foreground(String text) {
        int type = 0;
        if (Build.VERSION.SDK_INT >= 34) {
            // Android 14+：mediaProjection 类型要求「用户已授权且投影存活」，否则按
            // signature 权限（CAPTURE_VIDEO_OUTPUT / project_media）校验直接 SecurityException。
            // root 设备（screenrecord）和还没拿到投影的设备一律用 specialUse 顶着，
            // 拿到投影后的第一次 foreground() 自然切换成 mediaProjection 类型。
            type = (projection != null && projectionReady)
                    ? ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION
                    : ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE;
        }
        fgWithType(text, type);
    }

    /** 界面只读：已向中继注册。 */
    public static boolean isRegistered() {
        AgentService s = running;
        return s != null && s.registered;
    }

    /** 界面只读：有控制端正在观看 / 控制本机。 */
    public static boolean isWatching() {
        AgentService s = running;
        return s != null && s.watching;
    }

    private void fgWithType(String text, int type) {
        Log.i(TAG, "state: " + text);
        lastState = text == null ? "" : text;
        Intent i = new Intent(this, SettingsActivity.class);
        int f = PendingIntent.FLAG_UPDATE_CURRENT;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) f |= PendingIntent.FLAG_IMMUTABLE;
        PendingIntent pi = PendingIntent.getActivity(this, 0, i, f);
        // Builder(Context, String channelId) 是 API26 才有的构造；Android 6.0 必须用单参数版。
        Notification.Builder b = Build.VERSION.SDK_INT >= Build.VERSION_CODES.O
                ? new Notification.Builder(this, CHANNEL)
                : new Notification.Builder(this);
        Notification n = b.setSmallIcon(android.R.drawable.ic_dialog_info)
                .setContentTitle("PadRelay 被控端")
                .setColor(0xFF3B7CF6)
                .setContentText(text)
                .setContentIntent(pi)
                .setOngoing(true)
                .build();
        try {
            if (Build.VERSION.SDK_INT >= 29 && type != 0) {
                startForeground(NOTIF_ID, n, type);
            } else {
                startForeground(NOTIF_ID, n);
            }
        } catch (Exception e) {
            // 类型校验没过（比如刚重启 projection 已死）：退 specialUse，再不行退无类型。
            // 绝不让 startForeground 的异常把服务进程带崩——闪退比没有前台通知严重得多。
            Log.w(TAG, "startForeground(type=" + type + ") failed: " + e);
            if (type != 0 && Build.VERSION.SDK_INT >= 29) {
                try {
                    if (Build.VERSION.SDK_INT >= 34) {
                        startForeground(NOTIF_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
                    } else {
                        startForeground(NOTIF_ID, n);
                    }
                } catch (Exception ignored) { }
            }
        }
    }
}
