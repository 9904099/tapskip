package app.tapskip.demo;

import android.graphics.*;
import android.media.*;
import android.os.*;
import android.util.Base64;
import android.util.DisplayMetrics;
import java.io.ByteArrayOutputStream;
import java.nio.ByteBuffer;

/** ImageReader, never a recorder. At most one JPEG pending delivery to the UI. */
final class JpegStream {
    final int width, height;
    final ImageReader reader;
    private final HandlerThread worker = new HandlerThread("TapSkip live JPEG");
    private final Handler main = new Handler(Looper.getMainLooper());
    private final Handler encoder;
    private volatile boolean queued;
    private long last;
    private Bitmap bitmap;

    JpegStream(DisplayMetrics metrics, DemoService service) {
        float scale = Math.min(1f, 960f / Math.max(metrics.widthPixels, metrics.heightPixels));
        width = Math.max(1, Math.round(metrics.widthPixels * scale));
        height = Math.max(1, Math.round(metrics.heightPixels * scale));
        reader = ImageReader.newInstance(width, height, PixelFormat.RGBA_8888, 2);
        worker.start();
        encoder = new Handler(worker.getLooper());
        reader.setOnImageAvailableListener(source -> {
            try (Image image = source.acquireLatestImage()) {
                long now = SystemClock.elapsedRealtime();
                if (image == null || queued || now - last < 200) return;
                last = now;
                String jpeg = compress(image.getPlanes()[0]);
                queued = true;
                main.post(() -> { queued = false; service.frame(this, jpeg); });
            } catch (RuntimeException e) { main.post(() -> service.frame(this, null)); }
        }, encoder);
    }

    private String compress(Image.Plane plane) {
        if (plane.getPixelStride() != 4) return null;
        if (bitmap == null) bitmap = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888);
        ByteBuffer pixels = plane.getBuffer();
        // The last row may have no trailing padding. Never read or encode padding bytes.
        if (plane.getRowStride() == width * 4) bitmap.copyPixelsFromBuffer(pixels);
        else {
            ByteBuffer packed = ByteBuffer.allocate(width * height * 4);
            for (int y = 0; y < height; y++) {
                int offset = y * plane.getRowStride();
                pixels.limit(offset + width * 4);
                pixels.position(offset);
                packed.put(pixels);
            }
            packed.flip();
            bitmap.copyPixelsFromBuffer(packed);
        }
        ByteArrayOutputStream bytes = new ByteArrayOutputStream();
        if (!bitmap.compress(Bitmap.CompressFormat.JPEG, 68, bytes)) return null;
        return Base64.encodeToString(bytes.toByteArray(), Base64.NO_WRAP);
    }

    void close() {
        reader.setOnImageAvailableListener(null, null);
        encoder.post(() -> {
            reader.close();
            if (bitmap != null) bitmap.recycle();
            worker.quitSafely();
        });
    }
}
