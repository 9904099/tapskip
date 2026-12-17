package app.tapskip.demo;

/** Single session only. Losing a reference frame invalidates deltas until the next IDR. */
final class FrameGate {
    private boolean stopped, needKey = true;
    private int inFlight;

    synchronized boolean reserve(int type) {
        if (stopped || (type != 2 && type != 3)) return false;
        if (inFlight >= 2) { needKey = true; return false; }
        if (type == 3 && needKey) return false;
        needKey = false;
        inFlight++;
        return true;
    }

    synchronized void ack() { if (inFlight > 0) inFlight--; }
    synchronized boolean open() { return !stopped; }
    synchronized boolean needsKey() { return !stopped && needKey && inFlight < 2; }
    synchronized void stop() { stopped = true; inFlight = 0; }
}
