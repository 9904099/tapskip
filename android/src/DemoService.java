package app.tapskip.demo;

import android.app.*;
import android.content.*;
import android.content.pm.ServiceInfo;
import android.hardware.display.DisplayManager;
import android.hardware.display.VirtualDisplay;
import android.media.projection.*;
import android.os.*;
import android.service.notification.StatusBarNotification;
import android.view.Surface;
import java.lang.ref.WeakReference;
import java.util.UUID;

/** Single-use handoff on the main thread. Authorization data never enters a service intent. */
public final class DemoService extends Service {
    private static final String CHANNEL = "visible-share";
    private static final int NOTICE = 13;
    private static WeakReference<MainActivity> pending = new WeakReference<>(null);
    private static String ticket;
    private final Handler main = new Handler(Looper.getMainLooper());
    private MainActivity owner;
    private MediaProjection projection;
    private VirtualDisplay display;
    private JpegStream frames;
    private AvcStream avc;
    private long lastAvc;
    private long deadline;

    static void launch(MainActivity owner) {
        ticket = UUID.randomUUID().toString();
        pending = new WeakReference<>(owner);
        owner.startForegroundService(new Intent(owner, DemoService.class).setAction(ticket));
    }

    static void cancelPending(MainActivity owner) {
        if (pending.get() == owner) { pending.clear(); ticket = null; }
    }

    static boolean notificationsEnabled(Context context) {
        NotificationManager nm = context.getSystemService(NotificationManager.class);
        if (nm.getNotificationChannel(CHANNEL) == null) {
            nm.createNotificationChannel(new NotificationChannel(CHANNEL, "正在分享屏幕", NotificationManager.IMPORTANCE_DEFAULT));
        }
        return nm.areNotificationsEnabled() && nm.getNotificationChannel(CHANNEL).getImportance() >= NotificationManager.IMPORTANCE_LOW;
    }

    private Notification notification() {
        PendingIntent stop = PendingIntent.getBroadcast(this, 0, new Intent(this, StopReceiver.class), PendingIntent.FLAG_IMMUTABLE);
        Notification.Builder builder = new Notification.Builder(this, CHANNEL)
                .setSmallIcon(android.R.drawable.ic_menu_share)
                .setContentTitle("TapSkip 正在分享屏幕")
                .setContentText("本次演示仅在前台有效，点击立即停止")
                .setOngoing(true).setUsesChronometer(true).setCategory(Notification.CATEGORY_SERVICE)
                .setContentIntent(stop).setDeleteIntent(stop)
                .addAction(new Notification.Action.Builder(null, "停止分享", stop).build());
        if (Build.VERSION.SDK_INT >= 31) builder.setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE);
        return builder.build();
    }

    private boolean noticePresent() {
        if (!notificationsEnabled(this)) return false;
        for (StatusBarNotification notice : getSystemService(NotificationManager.class).getActiveNotifications()) {
            if (notice.getId() == NOTICE) return true;
        }
        return false;
    }

    private final MediaProjection.Callback callback = new MediaProjection.Callback() {
        @Override public void onStop() { stop("系统已停止分享"); }
    };

    @Override public IBinder onBind(Intent intent) { return null; }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent == null || ticket == null || !ticket.equals(intent.getAction()) || pending.get() == null || owner != null) {
            if (owner == null) stopSelf(startId);
            return START_NOT_STICKY;
        }
        owner = pending.get();
        cancelPending(owner);
        Intent result = owner.consumeGrant(this);
        if (result == null) { finishShare(); return START_NOT_STICKY; }
        try {
            startForeground(NOTICE, notification(), ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION);
            deadline = SystemClock.elapsedRealtime() + 600000;
            awaitNotification(result, 20);
        } catch (RuntimeException ex) { stop("前台分享未能启动"); }
        return START_NOT_STICKY;
    }

    private void awaitNotification(Intent result, int retries) {
        if (owner == null) return;
        try {
            if (!owner.canShare()) { stop("分享页面不可见"); return; }
            if (!noticePresent()) {
                if (retries == 0) stop("请开启屏幕分享通知");
                else main.postDelayed(() -> awaitNotification(result, retries - 1), 100);
                return;
            }
            projection = getSystemService(MediaProjectionManager.class).getMediaProjection(Activity.RESULT_OK, result);
            if (projection == null) { stop("授权失效"); return; }
            projection.registerCallback(callback, main);
            if (owner.prefersAVC()) {
                avc = new AvcStream(getResources().getDisplayMetrics(), this);
                lastAvc = SystemClock.elapsedRealtime();
                avc.start();
            } else jpeg();
            check();
        } catch (RuntimeException e) { stop("系统未能开始分享"); }
    }

    private void connectSurface(Surface surface, int width, int height) {
        int dpi = getResources().getDisplayMetrics().densityDpi;
        if (display == null) {
            display = projection.createVirtualDisplay("TapSkip 屏幕演示", width, height, dpi,
                    DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR, surface, null, main);
            if (display == null) stop("设备不支持屏幕演示");
        } else {
            // Android 14 grants one display per consent. Keep that display on codec fallback.
            display.setSurface(null);
            display.resize(width, height, dpi);
            display.setSurface(surface);
        }
    }

    private void jpeg() {
        frames = new JpegStream(getResources().getDisplayMetrics(), this);
        connectSurface(frames.reader.getSurface(), frames.width, frames.height);
    }

    private boolean current(AvcStream candidate) {
        if (avc != candidate || owner == null) return false;
        if (!owner.canShare() || SystemClock.elapsedRealtime() >= deadline) {
            stop("分享已结束");
            return false;
        }
        return true;
    }

    void attach(AvcStream candidate, Surface surface, int width, int height) {
        if (!current(candidate)) return;
        try { connectSurface(surface, width, height); }
        catch (RuntimeException e) { stop("系统显示已关闭"); }
    }

    void fallback(AvcStream candidate) {
        if (!current(candidate)) return;
        avc.close();
        avc = null;
        try { jpeg(); }
        catch (RuntimeException e) { stop("设备未能切换到 JPEG"); }
    }

    void frame(AvcStream candidate, int type, String text) {
        if (!current(candidate)) return;
        lastAvc = SystemClock.elapsedRealtime();
        owner.deliver(type, text);
    }

    void ackAvc() { if (avc != null) avc.ack(); }

    private void check() {
        if (owner == null) return;
        if (SystemClock.elapsedRealtime() >= deadline) { stop("演示已满 10 分钟"); return; }
        if (!owner.canShare() || !noticePresent()) { stop("页面离线或通知关闭"); return; }
        if (avc != null && SystemClock.elapsedRealtime() - lastAvc >= 4000) fallback(avc);
        if (owner == null) return;
        main.postDelayed(this::check, 1000);
    }

    void frame(JpegStream stream, String data) {
        if (stream != frames || owner == null) return;
        if (data == null || SystemClock.elapsedRealtime() >= deadline) { stop("屏幕演示已结束"); return; }
        owner.deliver(1, data);
    }

    private void stop(String reason) {
        if (owner != null) owner.end(reason);
    }

    void finishShare() {
        owner = null;
        if (avc != null) { avc.close(); avc = null; }
        main.removeCallbacksAndMessages(null);
        if (display != null) { display.release(); display = null; }
        if (projection != null) {
            projection.unregisterCallback(callback);
            projection.stop();
            projection = null;
        }
        if (frames != null) { frames.close(); frames = null; }
        stopForeground(STOP_FOREGROUND_REMOVE);
        stopSelf();
    }

    @Override public void onDestroy() { stop("已从通知停止"); super.onDestroy(); }
}
