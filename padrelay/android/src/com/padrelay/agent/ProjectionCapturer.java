package com.padrelay.agent;

import android.content.Context;
import android.hardware.display.DisplayManager;
import android.hardware.display.VirtualDisplay;
import android.media.projection.MediaProjection;
import android.view.Surface;

import org.webrtc.CapturerObserver;
import org.webrtc.SurfaceTextureHelper;
import org.webrtc.VideoCapturer;

/**
 * 复用已有 MediaProjection 的采集器（替代 ScreenCapturerAndroid）。
 *
 * 为什么不用官方的 ScreenCapturerAndroid：它的构造函数会拿投屏授权 Intent 再调一次
 * getMediaProjection()。在这台平板上，第二次调用会让第一个 MediaProjection 失效——
 * 表现就是中继采集直接死掉、WebRTC 收到一排黑帧（实测 5 秒只有 7 帧、5 KB）。
 *
 * 这里直接用 AgentService 已经创建好的 MediaProjection 开虚拟屏，画面经
 * SurfaceTextureHelper 交给 WebRTC，全程只有一次授权。
 */
public class ProjectionCapturer implements VideoCapturer {

    private final MediaProjection projection;
    private final int dpi;
    private SurfaceTextureHelper helper;
    private CapturerObserver observer;
    private VirtualDisplay display;
    private Surface surface;
    private boolean started;

    public ProjectionCapturer(MediaProjection projection, int dpi) {
        this.projection = projection;
        this.dpi = dpi;
    }

    @Override
    public void initialize(SurfaceTextureHelper helper, Context ctx, CapturerObserver observer) {
        this.helper = helper;
        this.observer = observer;
    }

    @Override
    public void startCapture(int width, int height, int framerate) {
        if (started || helper == null || projection == null) return;
        surface = new Surface(helper.getSurfaceTexture());
        display = projection.createVirtualDisplay(
                "padrelay-rtc", width, height, dpi,
                DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,
                surface, null, null);
        helper.setTextureSize(width, height);
        // SurfaceTextureHelper 会把纹理帧包装成 VideoFrame 直接喂给编码器，
        // 不需要自己做 RGBA/YUV 转换，省一大截 CPU。
        helper.startListening(frame -> {
            if (observer != null) observer.onFrameCaptured(frame);
        });
        started = true;
    }

    @Override
    public void stopCapture() {
        if (!started) return;
        started = false;
        try { helper.stopListening(); } catch (Exception ignored) {}
        try { if (display != null) display.release(); } catch (Exception ignored) {}
        display = null;
        try { if (surface != null) surface.release(); } catch (Exception ignored) {}
        surface = null;
    }

    @Override
    public void changeCaptureFormat(int width, int height, int framerate) {
        // 分辨率变化时重建虚拟屏，交给上层 stop/start 处理
    }

    @Override
    public void dispose() {
        stopCapture();
    }

    @Override
    public boolean isScreencast() {
        return true;
    }
}
