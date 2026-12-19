package com.padrelay.agent;

import android.content.Context;
import android.media.projection.MediaProjection;
import android.os.Handler;
import android.os.HandlerThread;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONObject;
import org.webrtc.DataChannel;
import org.webrtc.DefaultVideoDecoderFactory;
import org.webrtc.DefaultVideoEncoderFactory;
import org.webrtc.EglBase;
import org.webrtc.IceCandidate;
import org.webrtc.MediaConstraints;
import org.webrtc.MediaStream;
import org.webrtc.PeerConnection;
import org.webrtc.PeerConnectionFactory;
import org.webrtc.RtpReceiver;
import org.webrtc.SdpObserver;
import org.webrtc.SessionDescription;
import org.webrtc.SurfaceTextureHelper;
import org.webrtc.VideoCapturer;
import org.webrtc.VideoSource;
import org.webrtc.VideoTrack;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * 被控端的 WebRTC 会话：ScreenCapturerAndroid 直接采集屏幕，视频走 P2P。
 *
 * 优先级和 EasyTier 一样——先靠 ICE/STUN 打洞直连，打不通由控制端自己决定
 * 回落到 WS 中继（控制端会监听 ICE 状态，超时未 connected 就换链路）。
 *
 * 注意：投屏授权 Intent 是「一次性 token」，被 MediaProjectionManager 用掉就失效，
 * 所以 WebRTC 模式和 WS 中继模式不能同时采集，由设置里的「视频方式」二选一。
 */
public class WebRtcSession {

    private static final String TAG = "PadRelay";

    /** 把信令回给服务端（{t:"rtc", ...}），由 AgentService 转发。 */
    public interface Signal {
        void send(JSONObject msg);
    }

    /** 走 DataChannel 收到的控制指令（触控/按键/文字），直接交给 AgentService 处理。 */
    public interface Control {
        void onControl(String json);
    }

    private static PeerConnectionFactory factory;

    private final Context ctx;
    private final MediaProjection projection;
    private final int width, height, dpi, fps;
    private final Signal signal;
    private final Control control;
    private DataChannel dataChannel;

    private HandlerThread thread;
    private Handler handler;
    private EglBase egl;
    private SurfaceTextureHelper helper;
    private VideoCapturer capturer;
    private VideoSource source;
    private VideoTrack track;
    private PeerConnection pc;
    private boolean closed;

    /** 默认 STUN：双方都出站，能打洞就直连，打不通交给控制端回落中继。 */
    private static final String[] DEFAULT_STUN = {
            "stun:stun.l.google.com:19302",
            "stun:stun.qq.com:3478",
            "stun:stun.miwifi.com:3478",
    };

    public WebRtcSession(Context ctx, MediaProjection projection, int width, int height, int dpi,
                         int fps, Signal signal, Control control) {
        this.ctx = ctx;
        this.projection = projection;
        this.width = width > 0 ? width : 720;
        this.height = height > 0 ? height : 1280;
        this.dpi = dpi > 0 ? dpi : 320;
        this.fps = fps > 0 ? fps : 30;
        this.signal = signal;
        this.control = control;
    }

    public void start() {
        thread = new HandlerThread("padrelay-rtc");
        thread.start();
        handler = new Handler(thread.getLooper());
        handler.post(this::prepareCapture);
    }

    private static synchronized PeerConnectionFactory factory(Context ctx) {
        if (factory != null) return factory;
        PeerConnectionFactory.initialize(
                PeerConnectionFactory.InitializationOptions.builder(ctx.getApplicationContext())
                        .createInitializationOptions());
        EglBase eglTmp = EglBase.create();
        factory = PeerConnectionFactory.builder()
                .setVideoEncoderFactory(new DefaultVideoEncoderFactory(
                        eglTmp.getEglBaseContext(), true, true))
                .setVideoDecoderFactory(new DefaultVideoDecoderFactory(eglTmp.getEglBaseContext()))
                .createPeerConnectionFactory();
        return factory;
    }

    private void prepareCapture() {
        try {
            PeerConnectionFactory f = factory(ctx);
            egl = EglBase.create();
            helper = SurfaceTextureHelper.create("padrelay-capture", egl.getEglBaseContext());
            // 复用已有的 MediaProjection：绝不能再向系统要第二次授权
            capturer = new ProjectionCapturer(projection, dpi);
            source = f.createVideoSource(capturer.isScreencast());
            capturer.initialize(helper, ctx, source.getCapturerObserver());
            capturer.startCapture(width, height, fps);
            track = f.createVideoTrack("screen0", source);
            Log.i(TAG, "rtc: 采集已启动 " + width + "x" + height + "@" + fps);
        } catch (Exception e) {
            Log.e(TAG, "rtc: 采集启动失败", e);
            signal.send(msg("error", String.valueOf(e.getMessage())));
        }
    }

    /** 控制端发来 offer：建 PeerConnection 并回 answer。 */
    public void onOffer(String sdp, JSONArray iceJson) {
        run(() -> {
            try {
                if (track == null) {
                    // 采集还没就绪，稍等再试
                    if (handler != null) handler.postDelayed(() -> onOffer(sdp, iceJson), 300);
                    return;
                }
                closePc();
                List<PeerConnection.IceServer> servers = iceServers(iceJson);
                PeerConnection.RTCConfiguration cfg =
                        new PeerConnection.RTCConfiguration(servers);
                cfg.bundlePolicy = PeerConnection.BundlePolicy.MAXBUNDLE;
                cfg.rtcpMuxPolicy = PeerConnection.RtcpMuxPolicy.REQUIRE;
                cfg.continualGatheringPolicy =
                        PeerConnection.ContinualGatheringPolicy.GATHER_CONTINUALLY;
                pc = factory(ctx).createPeerConnection(cfg, observer);
                if (pc == null) {
                    signal.send(msg("error", "createPeerConnection failed"));
                    return;
                }
                pc.addTrack(track, Collections.singletonList("screen"));
                pc.setRemoteDescription(new SdpAdapter("remote"), new SessionDescription(
                        SessionDescription.Type.OFFER, sdp));
            } catch (Exception e) {
                Log.e(TAG, "rtc: offer 处理失败", e);
                signal.send(msg("error", String.valueOf(e.getMessage())));
            }
        });
    }

    public void onCandidate(String mid, int mline, String cand) {
        run(() -> {
            try {
                if (pc != null) pc.addIceCandidate(new IceCandidate(mid, mline, cand));
            } catch (Exception e) {
                Log.w(TAG, "rtc: addIceCandidate", e);
            }
        });
    }

    public void dispose() {
        closed = true;
        run(() -> {
            try {
                if (capturer != null) capturer.stopCapture();
            } catch (Exception ignored) {}
            closePc();
            try { if (track != null) track.dispose(); } catch (Exception ignored) {}
            try { if (source != null) source.dispose(); } catch (Exception ignored) {}
            try { if (helper != null) helper.dispose(); } catch (Exception ignored) {}
            try { if (egl != null) egl.release(); } catch (Exception ignored) {}
            track = null; source = null; helper = null; egl = null; capturer = null;
            if (thread != null) thread.quitSafely();
        });
    }

    // ---------------------------------------------------------------- 内部

    private void closePc() {
        try { if (dataChannel != null) dataChannel.close(); } catch (Exception ignored) {}
        dataChannel = null;
        if (pc != null) {
            try { pc.close(); } catch (Exception ignored) {}
            try { pc.dispose(); } catch (Exception ignored) {}
            pc = null;
        }
    }

    private void run(Runnable r) {
        if (closed || handler == null) return;
        handler.post(r);
    }

    private JSONObject msg(String a, String v) {
        JSONObject o = new JSONObject();
        try {
            o.put("t", "rtc");
            o.put("a", a);
            if (v != null) o.put("v", v);
        } catch (Exception ignored) {}
        return o;
    }

    private List<PeerConnection.IceServer> iceServers(JSONArray arr) {
        List<PeerConnection.IceServer> out = new ArrayList<>();
        if (arr != null) {
            for (int i = 0; i < arr.length(); i++) {
                try {
                    JSONObject o = arr.getJSONObject(i);
                    JSONArray urls = o.optJSONArray("urls");
                    PeerConnection.IceServer.Builder b = null;
                    if (urls != null) {
                        for (int j = 0; j < urls.length(); j++) {
                            b = PeerConnection.IceServer.builder(urls.getString(j));
                        }
                    }
                    if (b == null) continue;
                    String user = o.optString("username", "");
                    String pass = o.optString("credential", "");
                    if (!user.isEmpty()) b.setUsername(user).setPassword(pass);
                    out.add(b.createIceServer());
                } catch (Exception ignored) {}
            }
        }
        if (out.isEmpty()) {
            for (String u : DEFAULT_STUN) {
                out.add(PeerConnection.IceServer.builder(u).createIceServer());
            }
        }
        return out;
    }

    private final PeerConnection.Observer observer = new PeerConnection.Observer() {
        @Override public void onSignalingChange(PeerConnection.SignalingState s) {}
        @Override public void onIceConnectionReceivingChange(boolean b) {}
        @Override public void onIceGatheringChange(PeerConnection.IceGatheringState s) {}

        @Override public void onIceConnectionChange(PeerConnection.IceConnectionState s) {
            Log.i(TAG, "rtc: ice " + s);
            signal.send(msg("state", String.valueOf(s)));
        }

        @Override public void onIceCandidate(IceCandidate c) {
            JSONObject o = new JSONObject();
            try {
                o.put("t", "rtc");
                o.put("a", "candidate");
                o.put("mid", c.sdpMid);
                o.put("mline", c.sdpMLineIndex);
                o.put("cand", c.sdp);
            } catch (Exception ignored) {}
            signal.send(o);
        }

        @Override public void onIceCandidatesRemoved(IceCandidate[] cs) {}
        @Override public void onAddStream(MediaStream s) {}
        @Override public void onRemoveStream(MediaStream s) {}
        @Override public void onDataChannel(DataChannel d) {
            // 控制端建了 'ctl' 通道：触控/按键走这里，不再排队等 WS 的视频帧。
            // 通道本身是 unordered + maxRetransmits:0，丢包不重传，天然适合输入事件。
            Log.i(TAG, "rtc: datachannel " + d.label());
            dataChannel = d;
            d.registerObserver(new DataChannel.Observer() {
                @Override public void onBufferedAmountChange(long previousAmount) {}

                @Override public void onStateChange() {
                    Log.i(TAG, "rtc: dc state " + (dataChannel == null ? "?" : dataChannel.state()));
                }

                @Override public void onMessage(DataChannel.Buffer buffer) {
                    try {
                        java.nio.ByteBuffer b = buffer.data;
                        byte[] arr = new byte[b.remaining()];
                        b.get(arr);
                        String text = new String(arr, "UTF-8");
                        if (control != null) control.onControl(text);
                    } catch (Exception e) {
                        Log.w(TAG, "rtc: dc message failed", e);
                    }
                }
            });
        }
        @Override public void onRenegotiationNeeded() {}
    };

    private class SdpAdapter implements SdpObserver {
        private final String tag;
        SdpAdapter(String tag) { this.tag = tag; }

        @Override public void onCreateSuccess(SessionDescription sd) {
            Log.i(TAG, "rtc: " + tag + " created");
            if (SessionDescription.Type.ANSWER.equals(sd.type) && pc != null) {
                pc.setLocalDescription(new SdpAdapter("local"), sd);
                JSONObject o = new JSONObject();
                try {
                    o.put("t", "rtc");
                    o.put("a", "answer");
                    o.put("sdp", sd.description);
                } catch (Exception ignored) {}
                signal.send(o);
            }
        }

        @Override public void onSetSuccess() {
            if ("remote".equals(tag) && pc != null) {
                pc.createAnswer(new SdpAdapter("answer"), new MediaConstraints());
            }
        }

        @Override public void onCreateFailure(String s) {
            Log.e(TAG, "rtc: " + tag + " create failed " + s);
            signal.send(msg("error", tag + " create: " + s));
        }

        @Override public void onSetFailure(String s) {
            Log.e(TAG, "rtc: " + tag + " set failed " + s);
            signal.send(msg("error", tag + " set: " + s));
        }
    }
}
