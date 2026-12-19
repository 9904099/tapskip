package com.padrelay.agent;

import android.accessibilityservice.AccessibilityService;
import android.accessibilityservice.GestureDescription;
import android.accessibilityservice.GestureDescription.StrokeDescription;
import android.graphics.Path;
import android.os.Handler;
import android.os.Looper;

/** Isolated from the pre-26 path. The user has already enabled this accessibility service. */
@android.annotation.TargetApi(26)
final class OreoDrag implements DragStream.Driver {
    private final AccessibilityService service;
    private final Handler main = new Handler(Looper.getMainLooper());
    private final DragStream stream = new DragStream(this);
    private final Runnable idleRelease = stream::release;
    private StrokeDescription previous;

    OreoDrag(AccessibilityService service) { this.service = service; }

    void touch(String action, int x, int y) {
        main.removeCallbacks(idleRelease);
        if (!"up".equals(action)) main.postDelayed(idleRelease, 30_000);
        stream.touch(action, x, y);
    }

    void release() {
        main.removeCallbacks(idleRelease);
        stream.release();
    }

    @Override public void dispatch(boolean first, boolean last, int fromX, int fromY, int toX, int toY,
                                   DragStream.Completion done) {
        Path path = new Path();
        path.moveTo(fromX, fromY);
        if (fromX != toX || fromY != toY) path.lineTo(toX, toY);
        try {
            int duration = first || (fromX == toX && fromY == toY) ? 1 : 12;
            StrokeDescription next = first
                    ? new StrokeDescription(path, 0, duration, true)
                    : previous.continueStroke(path, 0, duration, !last);
            GestureDescription gesture = new GestureDescription.Builder().addStroke(next).build();
            previous = last ? null : next;
            if (service.dispatchGesture(gesture, new AccessibilityService.GestureResultCallback() {
                @Override public void onCompleted(GestureDescription g) { done.finish(true); }
                @Override public void onCancelled(GestureDescription g) {
                    previous = null;
                    done.finish(false);
                }
            }, main)) return;
        } catch (RuntimeException ignored) {
            // The service can be revoked while a continuation is pending.
        }
        previous = null;
        done.finish(false);
    }
}
