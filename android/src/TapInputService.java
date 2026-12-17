package app.tapskip.demo;

import android.accessibilityservice.AccessibilityService;
import android.accessibilityservice.GestureDescription;
import android.graphics.Path;
import android.os.Build;
import android.os.Bundle;
import android.os.SystemClock;
import android.view.accessibility.AccessibilityEvent;
import android.accessibilityservice.AccessibilityServiceInfo;
import android.view.accessibility.AccessibilityNodeInfo;

import org.json.JSONObject;

/**
 * Input service explicitly enabled by the device user in system accessibility
 * settings. Only commands from the foreground TapSkip page carrying a fresh
 * host-issued, session-bound token are executed. No observation of screen
 * content or input content is performed.
 */
public final class TapInputService extends AccessibilityService {
    private static TapInputService live;
    private static String ticket;
    private static final InputLease lease = new InputLease();
    private static volatile boolean pointerDown;
    private static boolean controlDown, altDown, metaDown;
    private static Path pointerPath;
    private static float pointerLastX;
    private static float pointerLastY;
    private static long pointerStart;

    static TapInputService current() { return live; }

    static boolean available() { return live != null; }

    static void arm(String id, String token, long now) {
        lease.arm(id, token, now);
    }

    static void disarm() {
        lease.disarm();
        pointerDown = false;
        pointerPath = null;
        controlDown = altDown = metaDown = false;
    }

    static boolean ready() {
        return live != null && lease.ready(System.currentTimeMillis());
    }

    static void requestOpenSettings(android.app.Activity owner) {
        ticket = java.util.UUID.randomUUID().toString();
        android.content.Intent intent = new android.content.Intent(
                android.provider.Settings.ACTION_ACCESSIBILITY_SETTINGS);
        try { owner.startActivity(intent); }
        catch (RuntimeException ignored) {}
    }

    static boolean authorized(String id, String token, long now) {
        return live != null && lease.authorized(id, token, now);
    }

    /** Entry point called on the main thread by the trusted DemoPage port. */
    static String apply(String id, String token, JSONObject event, int width, int height) {
        if (!authorized(id, token, System.currentTimeMillis())) return "control not authorized";
        try {
            String action = event.getString("action");
            if ("release".equals(action)) {
                disarm();
                pointerDown = false;
                pointerPath = null;
                return "ok";
            }
            if ("pointer".equals(action)) {
                float x = clamp((float)(event.getDouble("x") * width), 0, width - 1);
                float y = clamp((float)(event.getDouble("y") * height), 0, height - 1);
                String phase = event.getString("phase");
                if ("down".equals(phase)) {
                    if (pointerDown) return "pointer already down";
                    pointerDown = true;
                    pointerPath = new Path();
                    pointerPath.moveTo(x, y);
                    pointerLastX = x;
                    pointerLastY = y;
                    pointerStart = SystemClock.uptimeMillis();
                    return "ok";
                }
                if ("move".equals(phase)) {
                    if (!pointerDown || pointerPath == null) return "ok";
                    pointerPath.lineTo(x, y);
                    pointerLastX = x;
                    pointerLastY = y;
                    return "ok";
                }
                if ("up".equals(phase)) {
                    if (!pointerDown || pointerPath == null) return "ok";
                    pointerPath.lineTo(x, y);
                    pointerDown = false;
                    Path path = pointerPath;
                    pointerPath = null;
                    long elapsed = Math.max(40, SystemClock.uptimeMillis() - pointerStart);
                    return dispatchPath(path, Math.min(elapsed, 60000)) ? "ok" : "gesture failed";
                }
                if ("cancel".equals(phase)) {
                    pointerDown = false;
                    pointerPath = null;
                    return "ok";
                }
                return "unknown pointer phase";
            }
            if ("key".equals(action)) {
                boolean down = event.optBoolean("down", false);
                String raw = event.optString("key", "");
                String key = raw.toLowerCase(java.util.Locale.ROOT);
                if ("control".equals(key)) {
                    controlDown = down;
                    return "ok";
                }
                if ("alt".equals(key)) {
                    altDown = down;
                    return "ok";
                }
                if ("meta".equals(key)) {
                    metaDown = down;
                    return "ok";
                }
                if ("shift".equals(key)) return "ok";
                if (!down) return "ok";
                if ("back".equals(key)) {
                    if (live != null) live.performGlobalAction(GLOBAL_ACTION_BACK);
                    return "ok";
                }
                if ("home".equals(key)) {
                    if (live != null) live.performGlobalAction(GLOBAL_ACTION_HOME);
                    return "ok";
                }
                // Do not turn Ctrl/Alt/Meta combinations into literal text.
                if (controlDown || altDown || metaDown) return "ok";
                if ("arrowleft".equals(key)) return moveCaretFocused(false);
                if ("arrowright".equals(key)) return moveCaretFocused(true);
                if ("space".equals(key)) return insertFocused(" ");
                if ("backspace".equals(key)) return backspaceFocused();
                if ("delete".equals(key)) return deleteFocused();
                if ("enter".equals(key)) return enterFocused();
                if (raw.codePointCount(0, raw.length()) == 1 &&
                    !Character.isISOControl(raw.codePointAt(0))) {
                    return insertFocused(raw);
                }
                return "unsupported key";
            }
            if ("text".equals(action)) {
                return setFocusedText(event.optString("text", "")) ? "ok" : "focused editable field unavailable";
            }
            if ("wheel".equals(action)) {
                float[] g = WheelGesture.swipe(
                        (float) event.optDouble("deltaX", 0),
                        (float) event.optDouble("deltaY", 0), width, height);
                if (g == null) return "ok";
                return swipe(g[0], g[1], g[2], g[3]) ? "ok" : "gesture failed";
            }
            return "unsupported action";
        } catch (Exception invalid) {
            return "invalid input";
        }
    }

    private static float clamp(float value, float low, float high) {
        return Math.max(low, Math.min(high, value));
    }

    private static boolean dispatchPath(Path path, long duration) {
        if (live == null || path == null) return false;
        try {
            GestureDescription g = new GestureDescription.Builder()
                    .addStroke(new GestureDescription.StrokeDescription(path, 0, Math.max(40, duration))).build();
            return live.dispatchGesture(g, null, null);
        } catch (RuntimeException failed) {
            return false;
        }
    }

    private static boolean swipe(float x0, float y0, float x1, float y1) {
        Path p = new Path();
        p.moveTo(x0, y0);
        p.lineTo(x1, y1);
        return dispatchPath(p, 180);
    }

    private static AccessibilityNodeInfo focusedEditable() {
        if (live == null) return null;
        AccessibilityNodeInfo root = live.getRootInActiveWindow();
        if (root == null) return null;
        AccessibilityNodeInfo focus = root.findFocus(AccessibilityNodeInfo.FOCUS_INPUT);
        return focus != null && focus.isEditable() ? focus : null;
    }

    private static String focusedText(AccessibilityNodeInfo focus) {
        CharSequence value = focus.getText();
        return value == null ? "" : value.toString();
    }

    private static boolean replaceFocused(AccessibilityNodeInfo focus, String text, int selection) {
        Bundle args = new Bundle();
        args.putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text);
        if (!focus.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args)) return false;
        if (selection >= 0) setFocusedSelection(focus, selection, selection);
        return true;
    }

    private static boolean setFocusedSelection(AccessibilityNodeInfo focus, int start, int end) {
        Bundle caret = new Bundle();
        caret.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_START_INT, start);
        caret.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_END_INT, end);
        return focus.performAction(AccessibilityNodeInfo.ACTION_SET_SELECTION, caret);
    }

    private static String moveCaretFocused(boolean right) {
        AccessibilityNodeInfo focus = focusedEditable();
        if (focus == null) return "focused editable field unavailable";
        String text = focusedText(focus);
        int[] pos = new int[2];
        selection(focus, text, pos);
        int[] next = TextEdit.moveCaret(text, pos[0], pos[1], right);
        if (next == null) return "focused text unavailable";
        return setFocusedSelection(focus, next[0], next[1]) ? "ok" : "input failed";
    }

    private static void selection(AccessibilityNodeInfo focus, String text, int[] result) {
        int start = focus.getTextSelectionStart(), end = focus.getTextSelectionEnd();
        if (start < 0 || end < 0 || start > end || end > text.length()) {
            start = end = text.length();
        }
        result[0] = start;
        result[1] = end;
    }

    private static String insertFocused(String input) {
        AccessibilityNodeInfo focus = focusedEditable();
        if (focus == null) return "focused editable field unavailable";
        String text = focusedText(focus);
        int[] pos = new int[2];
        selection(focus, text, pos);
        String next = TextEdit.replaceSelection(text, pos[0], pos[1], input);
        if (next == null) return "focused text unavailable";
        return replaceFocused(focus, next, pos[0] + input.length()) ? "ok" : "input failed";
    }

    private static String backspaceFocused() {
        AccessibilityNodeInfo focus = focusedEditable();
        if (focus == null) return "focused editable field unavailable";
        String text = focusedText(focus);
        int[] pos = new int[2];
        selection(focus, text, pos);
        String next = TextEdit.backspace(text, pos[0], pos[1]);
        int caret = TextEdit.backspaceCaret(text, pos[0], pos[1]);
        if (next == null || caret < 0) return "no character to delete";
        return replaceFocused(focus, next, caret) ? "ok" : "input failed";
    }


    private static String deleteFocused() {
        AccessibilityNodeInfo focus = focusedEditable();
        if (focus == null) return "focused editable field unavailable";
        String text = focusedText(focus);
        int[] pos = new int[2];
        selection(focus, text, pos);
        String next = TextEdit.deleteForward(text, pos[0], pos[1]);
        if (next == null) return "no character to delete";
        return replaceFocused(focus, next, pos[0]) ? "ok" : "input failed";
    }

    private static String enterFocused() {
        AccessibilityNodeInfo focus = focusedEditable();
        if (focus == null) return "focused editable field unavailable";
        if (Build.VERSION.SDK_INT >= 30) {
            return focus.performAction(AccessibilityNodeInfo.AccessibilityAction.ACTION_IME_ENTER.getId())
                    ? "ok" : "input failed";
        }
        return "unsupported key";
    }

    private static boolean setFocusedText(String text) {
        if (text == null || text.isEmpty() || text.codePointCount(0, text.length()) > 256) return false;
        AccessibilityNodeInfo focus = focusedEditable();
        return focus != null && replaceFocused(focus, text, -1);
    }

    @Override protected void onServiceConnected() {
        super.onServiceConnected();
        live = this;
        AccessibilityServiceInfo info = getServiceInfo();
        if (info != null) {
            info.eventTypes = 0;
            info.flags &= ~AccessibilityServiceInfo.FLAG_REQUEST_FILTER_KEY_EVENTS;
            if (Build.VERSION.SDK_INT >= 24) info.flags |= AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS;
            setServiceInfo(info);
        }
    }

    @Override public void onAccessibilityEvent(AccessibilityEvent event) { /* no observation */ }

    @Override public void onInterrupt() { disarm(); }

    @Override public boolean onUnbind(android.content.Intent intent) {
        disarm();
        live = null;
        return super.onUnbind(intent);
    }
}
