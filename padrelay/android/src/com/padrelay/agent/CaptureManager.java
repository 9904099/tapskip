package com.padrelay.agent;

import android.hardware.display.DisplayManager;
import android.hardware.display.VirtualDisplay;
import android.media.MediaCodec;
import android.media.MediaCodecInfo;
import android.media.MediaFormat;
import android.media.projection.MediaProjection;
import android.view.Surface;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.ByteBuffer;
import java.util.Arrays;

/**
 * H.264 采集，两种实现：
 * - root：su -c screenrecord --output-format=h264 -  （开机自启后无需任何授权，完全无人值守）
 * - 非 root：MediaProjection + MediaCodec（每次重启需用户点一次「允许投屏」）
 *
 * 只用单个 VirtualDisplay：Android 14 起同一个 MediaProjection 不允许重复创建，
 * 快照另走 AccessibilityService.takeScreenshot / screencap，不占用投屏通道。
 */
public class CaptureManager {
    public interface Sink { void onH264(byte[] nal); }

    private final Sink sink;
    private final Runnable onSource;
    private final boolean rootMode;
    private final MediaProjection projection;
    private final int width, height, dpi;

    private volatile boolean active;
    private volatile MediaCodec codec;
    private VirtualDisplay vd;
    private Process rootProc;
    private volatile long lastKickAt;   // root 路径催 IDR 的节流时间戳
    private Thread worker;
    private byte[] csd;

    public CaptureManager(Sink sink, Runnable onSource, boolean rootMode, MediaProjection projection,
                          int width, int height, int dpi) {
        this.sink = sink;
        this.onSource = onSource;
        this.rootMode = rootMode;
        this.projection = projection;
        this.width = width;
        this.height = height;
        this.dpi = dpi;
    }

    public boolean isRootMode() { return rootMode; }

    // 画质档位（借 scrcpy 的 --video-bit-rate / --max-fps）：初值由上层给，
    // 运行中可以用 setQuality 动态改，不用重建编码器。
    private volatile int bitrate = 6_000_000;
    private volatile int fps = 30;

    public void setQuality(int bitrateBps, int fpsValue) {
        if (bitrateBps > 0) bitrate = bitrateBps;
        if (fpsValue > 0) fps = fpsValue;
        applyQuality();
    }

    /** 运行中调码率/帧率；编码器没起来时只记参数，等下 configure 时生效。 */
    public void applyQuality() {
        MediaCodec c = codec;
        if (c == null) return;
        try {
            android.os.Bundle b = new android.os.Bundle();
            // 只动态改码率：帧率没有稳定的运行时参数（OPERATING_RATE 在部分
            // 版本/编码器上不可用），帧率跟随下一次重建编码器生效。
            b.putInt(MediaCodec.PARAMETER_KEY_VIDEO_BITRATE, bitrate);
            c.setParameters(b);
            android.util.Log.i("PadRelay", "quality -> " + bitrate + "bps @" + fps + "fps");
        } catch (Exception e) {
            android.util.Log.w("PadRelay", "setQuality failed", e);
        }
    }

    /** 虚拟屏/编码器初始化失败时置位，上层据此判定「采集其实没跑起来」。 */
    public volatile boolean failed;

    /** 采集是否真的在跑（active 且没失败）。 */
    public boolean isRunning() { return active && !failed; }

    public void start() {
        if (active) return;
        if (!rootMode && projection == null) { failed = true; return; }
        failed = false;
        active = true;
        worker = new Thread(rootMode ? this::rootLoop : this::encodeLoop, "padrelay-capture");
        worker.setDaemon(true);
        worker.start();
    }

    public void stop() {
        active = false;
        failed = false;
        if (rootProc != null) { try { rootProc.destroy(); } catch (Exception ignored) {} rootProc = null; }
        if (vd != null) { try { vd.release(); } catch (Exception ignored) {} vd = null; }
        if (codec != null) {
            try { codec.stop(); codec.release(); } catch (Exception ignored) {}
            codec = null;
        }
        if (worker != null) { try { worker.interrupt(); } catch (Exception ignored) {} worker = null; }
    }

    /**
     * 催一个同步帧（IDR）。控制端刚接上、或长时间没等到关键帧时调用，
     * 解码器有了 IDR 才能开始出画面——静止画面下编码器可能几十秒都不出一个。
     * screenrecord 管道没有 setParameters 入口，只能杀掉进程让常驻循环重起一个：
     * 新进程开头必然是 SPS/PPS+IDR，比等自然关键帧快得多。1.5s 内只踢一次，
     * 避免控制端频繁 attach 时把采集反复重启。
     */
    public void requestKeyFrame() {
        MediaCodec c = codec;
        if (c != null) {
            try {
                android.os.Bundle b = new android.os.Bundle();
                b.putInt(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME, 0);
                c.setParameters(b);
            } catch (Exception e) {
                // 个别解码器不支持同步帧请求，忽略即可（服务端还有 GOP 缓存兜底）
            }
            return;
        }
        if (!rootMode) return;
        long now = android.os.SystemClock.elapsedRealtime();
        if (now - lastKickAt < 1500) return;
        lastKickAt = now;
        // 注意不能只 destroy() 手里这个 su 进程：SuperSU 会 fork 一层 shell 再 exec，
        // 杀掉它只是断了管道，screenrecord 本体变孤儿继续占着编码器，新进程起不来
        // （表现为控制端 attach 后 0 帧、要等 150s 超时才自愈）。按名字 -9 精确杀。
        Root.run("pkill -9 screenrecord");
        Process p = rootProc;
        if (p != null) { try { p.destroy(); } catch (Exception ignored) {} }
    }

    private void encodeLoop() {
        try {
            MediaFormat f = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, width, height);
            f.setInteger(MediaFormat.KEY_COLOR_FORMAT,
                    MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface);
            f.setInteger(MediaFormat.KEY_BIT_RATE, bitrate);
            f.setInteger(MediaFormat.KEY_FRAME_RATE, fps);
            f.setInteger(MediaFormat.KEY_I_FRAME_INTERVAL, 1);
            codec = MediaCodec.createEncoderByType(MediaFormat.MIMETYPE_VIDEO_AVC);
            codec.configure(f, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE);
            Surface surface = codec.createInputSurface();
            codec.start();
            vd = projection.createVirtualDisplay("padrelay", width, height, dpi,
                    DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR, surface, null, null);
            onSource.run();

            MediaCodec.BufferInfo bi = new MediaCodec.BufferInfo();
            ByteArrayOutputStream partial = new ByteArrayOutputStream();
            boolean partialKey = false;
            boolean discardPartial = false;
            while (active) {
                int i = codec.dequeueOutputBuffer(bi, 10000);
                if (i >= 0) {
                    ByteBuffer bb = codec.getOutputBuffer(i);
                    if (bb != null && bi.size > 0) {
                        bb.position(bi.offset);
                        bb.limit(bi.offset + bi.size);
                        byte[] p = new byte[bi.size];
                        bb.get(p);
                        if ((bi.flags & MediaCodec.BUFFER_FLAG_CODEC_CONFIG) != 0) {
                            csd = p;
                        } else {
                            boolean key = (bi.flags & MediaCodec.BUFFER_FLAG_KEY_FRAME) != 0;
                            boolean more = (bi.flags & MediaCodec.BUFFER_FLAG_PARTIAL_FRAME) != 0;
                            if (more || partial.size() > 0 || discardPartial) {
                                if (!discardPartial && p.length <= (4 << 20) - partial.size()) {
                                    partial.write(p, 0, p.length);
                                    partialKey |= key;
                                } else {
                                    discardPartial = true;
                                }
                                if (!more) {
                                    if (!discardPartial) {
                                        p = partial.toByteArray();
                                        sink.onH264(partialKey && csd != null ? concat(csd, p) : p);
                                    }
                                    partial.reset();
                                    partialKey = discardPartial = false;
                                }
                            } else {
                                sink.onH264(key && csd != null ? concat(csd, p) : p);
                            }
                        }
                    }
                    codec.releaseOutputBuffer(i, false);
                } else if (i == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                    MediaFormat output = codec.getOutputFormat();
                    byte[] sps = bytes(output.getByteBuffer("csd-0"));
                    byte[] pps = bytes(output.getByteBuffer("csd-1"));
                    if (sps != null) csd = pps == null ? sps : concat(sps, pps);
                }
            }
        } catch (Exception e) {
            if (active) sink.onH264(new byte[0]);
        }
    }

    private static byte[] bytes(ByteBuffer buffer) {
        if (buffer == null) return null;
        byte[] data = new byte[buffer.remaining()];
        buffer.duplicate().get(data);
        return data;
    }

    private void rootLoop() {
        // screenrecord 有 180 秒硬上限，到点进程会自己退出。无人值守不能靠控制端
        // 重连来续命，所以这里常驻循环：进程一退出立刻再起一个。每次重启都会重新
        // 输出 SPS/PPS + IDR，解码端能自动复位，不影响观看。
        // exec 让 su 进程直接被 screenrecord 替换，p.destroy() 才能杀到采集本身；
        // 否则 root 子进程会变成孤儿，多次重启后几个编码器互相抢，画面直接花掉。
        // 部分 ROM（MT6797/Android 6）的 AVC 编码器只支持 1920x1088 且要求宽高
        // 16 对齐：竖屏按档位算出 720x1280 会超高度上限、304x540 又因 540 不对齐
        // 被拒（"304x540 is not supported by codec, suggest to set it as 304x544"），
        // 表现都是进程秒死、watchdog 无限重启救不回来。这里统一压进编码器能力内
        // 并做 16 对齐，比例基本不变；解码端按 SPS 自适配，注册宽高只影响显示比例。
        int rw = width, rh = height;
        if (rh > 1088) {
            float s = 1088f / rh;
            rw = (int) (rw * s);
            rh = 1088;
        }
        if (rw > 1920) {
            float s = 1920f / rw;
            rh = (int) (rh * s);
            rw = 1920;
        }
        // 取最近的 16 倍数（540 -> 544，比往下取更贴原比例），再兜住上限
        rw = Math.max(16, (rw + 8) / 16 * 16);
        rh = Math.max(16, (rh + 8) / 16 * 16);
        if (rh > 1088) rh = 1088;
        if (rw > 1920) rw = 1920;
        // 清掉历史残留（force-stop 杀不掉 root 子进程，旧版会留下孤儿）
        Root.run("pkill screenrecord");
        while (active) {
            Process p = null;
            long startedAt = android.os.SystemClock.elapsedRealtime();
            try {
                // screenrecord reads its bitrate once per process. Pick up the current preset on launch.
                String cmd = "exec screenrecord --output-format=h264 --time-limit 180 --size "
                        + rw + "x" + rh + " --bit-rate " + bitrate + " -";
                p = Runtime.getRuntime().exec(new String[]{"su", "-c", cmd});
                rootProc = p;
                InputStream is = p.getInputStream();
                byte[] buf = new byte[16384];
                // Android 6.0 / MIUI 的 screenrecord 会在 stdout 先打印几行编码器提示
                // （"The max width/height supported by codec is ..."）再吐 Annex-B。
                // 那些 ASCII 文本混进码流会让解码端一直等不到 SPS，必须同步到第一个
                // 合法起始码再开送。小米 8 等新版本没有这段前缀，命中即直通。
                byte[] pending = new byte[0];
                boolean synced = false;
                int n;
                while (active && (n = is.read(buf)) > 0) {
                    if (synced) {
                        sink.onH264(Arrays.copyOf(buf, n));
                        continue;
                    }
                    // 拼接上一块尾部，避免起始码正好被 read 边界切开
                    byte[] merged = new byte[pending.length + n];
                    System.arraycopy(pending, 0, merged, 0, pending.length);
                    System.arraycopy(buf, 0, merged, pending.length, n);
                    int at = firstStartCode(merged);
                    if (at >= 0) {
                        synced = true;
                        onSource.run();
                        sink.onH264(Arrays.copyOfRange(merged, at, merged.length));
                    } else {
                        int keep = Math.min(4, merged.length);
                        pending = Arrays.copyOfRange(merged, merged.length - keep, merged.length);
                    }
                }
            } catch (Exception ignored) {
            } finally {
                if (p != null) { try { p.destroy(); } catch (Exception ignored) {} }
                rootProc = null;
            }
            if (active && android.os.SystemClock.elapsedRealtime() - startedAt < 3000) {
                // 仅在进程异常秒退（<3s）时退避 400ms，正常 180s 到点轮转时零等待无缝衔接下一轮采集
                try { Thread.sleep(400); } catch (InterruptedException e) { return; }
            }
        }
    }

    /** 找 Annex-B 起始码 00 00 01 / 00 00 00 01，且后面必须跟合法 NAL 类型。 */
    private static int firstStartCode(byte[] b) {
        for (int i = 0; i + 4 < b.length; i++) {
            if (b[i] != 0 || b[i + 1] != 0) continue;
            int nalAt, t;
            if (b[i + 2] == 1) { nalAt = i + 3; }
            else if (b[i + 2] == 0 && b[i + 3] == 1) { nalAt = i + 4; }
            else continue;
            if (nalAt >= b.length) continue;
            t = b[nalAt] & 0x1f;
            if (t >= 1 && t <= 12) return i;
        }
        return -1;
    }

    private static byte[] concat(byte[] a, byte[] b) {
        byte[] o = Arrays.copyOf(a, a.length + b.length);
        System.arraycopy(b, 0, o, a.length, b.length);
        return o;
    }
}
