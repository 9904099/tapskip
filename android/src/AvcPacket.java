package app.tapskip.demo;

import java.io.ByteArrayOutputStream;
import java.util.Arrays;

/** Convert one complete codec access unit to the browser's Annex B format. */
final class AvcPacket {
    static final int LIMIT = 2 << 20;
    private static final byte[] PREFIX = {0, 0, 0, 1};
    private byte[] sps, pps;

    static final class Frame {
        final int type;
        final byte[] data;
        Frame(int type, byte[] data) { this.type = type; this.data = data; }
    }

    private static int prefix(byte[] bytes, int i) {
        if (i + 2 >= bytes.length || bytes[i] != 0 || bytes[i + 1] != 0) return 0;
        if (bytes[i + 2] == 1) return 3;
        return i + 3 < bytes.length && bytes[i + 2] == 0 && bytes[i + 3] == 1 ? 4 : 0;
    }

    private static void write(ByteArrayOutputStream out, byte[] bytes, int start, int size) {
        if (out.size() + size + 4 > LIMIT) throw new IllegalArgumentException("large access unit");
        out.write(PREFIX, 0, 4);
        out.write(bytes, start, size);
    }

    private static boolean lengthPrefixed(byte[] b) {
        for (int i = 0; i < b.length;) {
            if (i + 4 >= b.length || b[i] != 0) return false;
            int length = length(b, i);
            if (length < 1 || i + 4 + length > b.length) return false;
            i += length + 4;
        }
        return true;
    }

    private static int length(byte[] b, int i) {
        return ((b[i + 1] & 255) << 16) | ((b[i + 2] & 255) << 8) | (b[i + 3] & 255);
    }

    Frame accept(byte[] b) {
        if (b.length == 0 || b.length > LIMIT) throw new IllegalArgumentException("bad buffer size");
        boolean avcc = lengthPrefixed(b);
        boolean annex = !avcc && prefix(b, 0) != 0;
        boolean key = false, slice = false;
        ByteArrayOutputStream body = new ByteArrayOutputStream();
        for (int i = 0; i < b.length;) {
            int start = i + (avcc ? 4 : prefix(b, i));
            int end = b.length;
            if (avcc) end = start + length(b, i);
            else if (annex) {
                end = start;
                while (end < b.length && prefix(b, end) == 0) end++;
            }
            if (end <= start || (b[start] & 128) != 0) throw new IllegalArgumentException("bad NAL");
            int type = b[start] & 31;
            if (type == 0 || type >= 24) throw new IllegalArgumentException("unsupported NAL");
            if (type == 7) {
                if (end - start < 4 || b[start + 1] != 66 || (b[start + 3] & 255) > 40)
                    throw new IllegalArgumentException("expected AVC baseline <= 4.0");
                sps = Arrays.copyOfRange(b, start, end);
            } else if (type == 8) pps = Arrays.copyOfRange(b, start, end);
            else if (type != 9) {
                if (type == 5) key = true;
                if (type == 1) slice = true;
                write(body, b, start, end - start);
            }
            i = end;
        }
        if (!key) return slice ? new Frame(3, body.toByteArray()) : null;
        if (sps == null || pps == null) throw new IllegalArgumentException("missing AVC config");
        ByteArrayOutputStream unit = new ByteArrayOutputStream();
        write(unit, sps, 0, sps.length);
        write(unit, pps, 0, pps.length);
        if (unit.size() + body.size() > LIMIT) throw new IllegalArgumentException("large keyframe");
        unit.write(body.toByteArray(), 0, body.size());
        return new Frame(2, unit.toByteArray());
    }
}
