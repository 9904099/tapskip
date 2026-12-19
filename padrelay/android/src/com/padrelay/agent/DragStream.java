package com.padrelay.agent;

import java.util.ArrayDeque;

/** One remotely held finger. All calls, including completion callbacks, run on the main looper. */
final class DragStream {
    interface Completion { void finish(boolean ok); }
    interface Driver {
        void dispatch(boolean first, boolean last, int fromX, int fromY, int toX, int toY,
                      Completion done);
    }

    private static final class Contact {
        int sentX, sentY, x, y;
        boolean started, lifted;
        Contact(int x, int y) {
            sentX = this.x = x;
            sentY = this.y = y;
        }
    }

    private final Driver driver;
    private final ArrayDeque<Contact> queue = new ArrayDeque<>();
    private Contact input;
    private boolean busy;

    DragStream(Driver driver) { this.driver = driver; }

    void touch(String action, int x, int y) {
        if ("down".equals(action)) {
            if (input != null) input.lifted = true;
            // Bound queued taps if the system stops delivering gesture callbacks.
            input = null;
            if (queue.size() < 8) {
                input = new Contact(x, y);
                queue.addLast(input);
            }
        } else if (input != null && ("move".equals(action) || "up".equals(action))) {
            input.x = x;
            input.y = y;
            if ("up".equals(action)) {
                input.lifted = true;
                input = null;
            }
        }
        pump();
    }

    void release() {
        input = null;
        Contact head = queue.peekFirst();
        queue.clear();
        if (head != null && head.started) {
            // Finish at the last submitted position. Discard moves and taps from the old session.
            head.x = head.sentX;
            head.y = head.sentY;
            head.lifted = true;
            queue.addLast(head);
            pump();
        }
    }

    private void pump() {
        Contact head = queue.peekFirst();
        if (busy || head == null) return;
        boolean first = !head.started;
        boolean last = !first && head.lifted;
        int fromX = head.sentX, fromY = head.sentY;
        int toX = first ? fromX : head.x, toY = first ? fromY : head.y;
        if (!first && !last && fromX == toX && fromY == toY) return;
        head.started = busy = true;
        head.sentX = toX;
        head.sentY = toY;
        driver.dispatch(first, last, fromX, fromY, toX, toY, ok -> {
            busy = false;
            if (!ok || last) {
                queue.removeFirst();
                if (input == head) input = null;
            }
            pump();
        });
    }
}
