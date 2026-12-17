package app.tapskip.demo;

import android.media.*;
import android.os.*;
import android.util.Base64;
import android.util.DisplayMetrics;
import android.view.Surface;
import java.io.IOException;
import java.nio.ByteBuffer;

/** Single-use surface encoder. All codec operations run on one short-lived worker. */
final class AvcStream {
    private final Handler main = new Handler(Looper.getMainLooper());
    private final DemoService service;
    private final AvcPacket packets = new AvcPacket();
    private final FrameGate gate = new FrameGate();
    private final int width, height;
    private long lastRequest;

    AvcStream(DisplayMetrics metrics, DemoService service) {
        this.service = service;
        int w = metrics.widthPixels, h = metrics.heightPixels;
        double scale = Math.min(1, Math.min(1920.0 / Math.max(w,h), 1080.0 / Math.min(w,h)));
        width = ((int)(w * scale)) & ~1;
        height = ((int)(h * scale)) & ~1;
    }

    void start() { new Thread(this::run, "TapSkip live AVC").start(); }
    void ack() { gate.ack(); }
    void close() { gate.stop(); }

    private MediaFormat format() {
        MediaFormat format = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, width, height);
        format.setInteger(MediaFormat.KEY_COLOR_FORMAT, MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface);
        format.setInteger(MediaFormat.KEY_PROFILE, MediaCodecInfo.CodecProfileLevel.AVCProfileBaseline);
        format.setInteger(MediaFormat.KEY_LEVEL, MediaCodecInfo.CodecProfileLevel.AVCLevel4);
        format.setInteger(MediaFormat.KEY_BIT_RATE, Math.min(4500000, Math.max(900000, width * height * 2)));
        format.setInteger(MediaFormat.KEY_FRAME_RATE, 30);
        format.setFloat(MediaFormat.KEY_MAX_FPS_TO_ENCODER, 30f);
        format.setInteger(MediaFormat.KEY_I_FRAME_INTERVAL, 1);
        format.setInteger(MediaFormat.KEY_REPEAT_PREVIOUS_FRAME_AFTER, 500000);
        return format;
    }

    private void run() {
        MediaCodec encoder = null;
        Surface input = null;
        try {
            MediaFormat format = format();
            String name = new MediaCodecList(MediaCodecList.REGULAR_CODECS).findEncoderForFormat(format);
            if (name == null) throw new IOException("no compatible encoder");
            encoder = MediaCodec.createByCodecName(name);
            encoder.configure(format, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE);
            input = encoder.createInputSurface();
            encoder.start();
            Surface ready = input;
            main.post(() -> { if (gate.open()) service.attach(this, ready, width, height); });
            drain(encoder);
        } catch (IOException | RuntimeException failed) {
            if (gate.open()) main.post(() -> service.fallback(this));
        } finally {
            gate.stop();
            if (encoder != null) {
                try { encoder.release(); } catch (RuntimeException ignored) { }
            }
            if (input != null) input.release();
        }
    }

    private void drain(MediaCodec encoder) {
        MediaCodec.BufferInfo info = new MediaCodec.BufferInfo();
        while (gate.open()) {
            int idx = encoder.dequeueOutputBuffer(info, 25000);
            if (idx == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                MediaFormat output = encoder.getOutputFormat();
                for (String key : new String[]{"csd-0", "csd-1"}) {
                    ByteBuffer config = output.getByteBuffer(key);
                    if (config != null) parse(config.duplicate());
                }
            } else if (idx >= 0) {
                try {
                    if ((info.flags & (MediaCodec.BUFFER_FLAG_END_OF_STREAM | MediaCodec.BUFFER_FLAG_PARTIAL_FRAME)) != 0)
                        throw new IllegalStateException("incomplete AVC access unit");
                    if (info.size > 0) {
                        ByteBuffer data = encoder.getOutputBuffer(idx);
                        data.limit(info.offset + info.size);
                        data.position(info.offset);
                        AvcPacket.Frame frame = parse(data);
                        if (frame != null && gate.reserve(frame.type)) {
                            String text = Base64.encodeToString(frame.data, Base64.NO_WRAP);
                            int type = frame.type;
                            main.post(() -> { if (gate.open()) service.frame(this, type, text); });
                        }
                    }
                } finally { encoder.releaseOutputBuffer(idx, false); }
            }
            long now = SystemClock.elapsedRealtime();
            if (gate.needsKey() && now - lastRequest >= 500) {
                Bundle params = new Bundle();
                params.putInt(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME, 0);
                encoder.setParameters(params);
                lastRequest = now;
            }
        }
    }

    private AvcPacket.Frame parse(ByteBuffer data) {
        if (data.remaining() > AvcPacket.LIMIT) throw new IllegalArgumentException("oversized AVC frame");
        byte[] bytes = new byte[data.remaining()];
        data.get(bytes);
        return packets.accept(bytes);
    }
}
