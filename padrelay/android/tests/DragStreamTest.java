package com.padrelay.agent;

import java.util.ArrayList;
import java.util.List;

/** Run on the JVM with javac + java. The fake driver represents Android's asynchronous callback. */
public final class DragStreamTest implements DragStream.Driver {
    private final List<String> events = new ArrayList<>();
    private final DragStream stream = new DragStream(this);
    private DragStream.Completion completion;

    @Override public void dispatch(boolean first, boolean last, int fx, int fy, int x, int y,
                                   DragStream.Completion done) {
        if (completion != null) throw new AssertionError("overlapping strokes");
        events.add((first ? "down" : last ? "up" : "move") + " " + fx + "," + fy + ">" + x + "," + y);
        completion = done;
    }

    private void finish(boolean ok) {
        DragStream.Completion done = completion;
        completion = null;
        done.finish(ok);
    }

    private void expect(String... expected) {
        if (!events.equals(List.of(expected))) throw new AssertionError(events.toString());
        events.clear();
    }

    public static void main(String[] args) {
        DragStreamTest t = new DragStreamTest();
        t.stream.touch("down", 1, 1);
        t.expect("down 1,1>1,1"); // before UP
        t.stream.touch("move", 2, 2);
        t.stream.touch("move", 3, 3);
        t.finish(true);
        t.expect("move 1,1>3,3"); // before UP, latest pending position
        t.stream.touch("up", 4, 4);
        t.stream.touch("down", 8, 9);
        t.stream.touch("up", 8, 9);
        t.finish(true);
        t.finish(true);
        t.finish(true);
        t.finish(true);
        t.expect("up 3,3>4,4", "down 8,9>8,9", "up 8,9>8,9");

        t.stream.touch("down", 2, 4);
        t.stream.touch("move", 3, 5);
        t.stream.touch("down", 7, 8);
        t.stream.release();
        t.finish(true);
        t.finish(true);
        t.stream.touch("up", 9, 8); // ignored once disconnected
        t.expect("down 2,4>2,4", "up 2,4>2,4");

        t.stream.touch("down", 5, 5);
        t.finish(false);
        t.stream.touch("move", 7, 7); // cancelled by Android
        t.stream.touch("up", 8, 8);
        t.stream.touch("down", 1, 2);
        t.finish(true);
        t.stream.release(); // idle or disconnect after callback, at rest
        t.finish(true);
        t.expect("down 5,5>5,5", "down 1,2>1,2", "up 1,2>1,2");
        System.out.println("PASS early down/move, coalescing, endpoint, rapid taps, disconnect, cancellation, idle release");
    }
}
