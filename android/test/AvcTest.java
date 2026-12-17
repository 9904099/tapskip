package app.tapskip.demo;

import java.util.Arrays;

public final class AvcTest {
    private static byte[] bytes(int... values) {
        byte[] result = new byte[values.length];
        for (int i = 0; i < values.length; i++) result[i] = (byte)values[i];
        return result;
    }

    private static void reject(byte[] invalid) {
        try { new AvcPacket().accept(invalid); throw new AssertionError("accepted invalid input"); }
        catch (IllegalArgumentException expected) { }
    }

    public static void main(String[] args) throws InterruptedException {
        AvcPacket packets = new AvcPacket();
        assert packets.accept(bytes(0,0,0,1,0x67,66,224,40)) == null;
        assert packets.accept(bytes(0,0,1,0x68,9)) == null;
        AvcPacket.Frame key = packets.accept(bytes(0,0,1,0x65,3));
        assert key.type == 2;
        assert Arrays.equals(key.data, bytes(0,0,0,1,0x67,66,224,40, 0,0,0,1,0x68,9, 0,0,0,1,0x65,3));
        AvcPacket.Frame lengthKey = new AvcPacket().accept(bytes(0,0,0,4,0x67,66,224,40, 0,0,0,2,0x68,9, 0,0,0,2,0x65,3));
        assert lengthKey.type == 2 && Arrays.equals(lengthKey.data, key.data);
        AvcPacket.Frame multi = packets.accept(bytes(0,0,1,0x41,2, 0,0,0,1,0x41,3));
        assert multi.type == 3 && Arrays.equals(multi.data, bytes(0,0,0,1,0x41,2, 0,0,0,1,0x41,3));
        assert packets.accept(bytes(0x65,3)).type == 2;
        reject(bytes(0,0,1,0x65,3));
        reject(bytes(0,0,0,8,0x41));
        reject(bytes(0,0,1,0x67,100,0,40));
        reject(bytes(0,0,1,0x67,66,0,41));
        reject(new byte[AvcPacket.LIMIT + 1]);
        FrameGate gate = new FrameGate();
        assert gate.needsKey() && !gate.reserve(3);
        assert gate.reserve(2) && gate.reserve(3);
        assert !gate.reserve(3);
        gate.ack();
        assert gate.needsKey() && !gate.reserve(3);
        assert gate.reserve(2);
        Runnable queued = () -> { if (gate.open()) throw new AssertionError("delivered after stop"); };
        Thread stop = new Thread(gate::stop);
        stop.start();
        stop.join();
        queued.run();
        gate.ack();
        gate.stop();
        assert !gate.open() && !gate.reserve(2) && !gate.reserve(3) && !gate.needsKey();
        System.out.println("AVC packet, invalid data, backpressure, IDR recovery and cross-thread stop checks passed");
    }
}
