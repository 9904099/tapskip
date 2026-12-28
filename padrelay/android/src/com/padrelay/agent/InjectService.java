package com.padrelay.agent;

import android.accessibilityservice.AccessibilityService;
import android.accessibilityservice.GestureDescription;
import android.view.accessibility.AccessibilityNodeInfo;
import android.os.Bundle;
import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Path;
import android.graphics.PointF;
import android.os.Build;
import android.os.PowerManager;
import android.view.Display;
import android.view.accessibility.AccessibilityEvent;
import android.util.Log;

import java.io.ByteArrayOutputStream;
import java.util.ArrayList;

/**
 * 触控与按键注入。
 * - root 模式：直接 input tap / swipe / keyevent，开机自启后完全无人值守。
 * - 非 root：AccessibilityService.dispatchGesture，需在系统无障碍设置里开启一次。
 */
public class InjectService extends AccessibilityService {
    private static volatile InjectService self;
    private final ArrayList<PointF> path = new ArrayList<>();
    private long downAt;
    private OreoDrag liveDrag;

    public static InjectService get() { return self; }
    public static boolean enabled() { return self != null; }

    @Override public void onServiceConnected() { super.onServiceConnected(); self = this; }
    @Override public void onDestroy() { releaseTouch(); self = null; super.onDestroy(); }
    @Override public void onAccessibilityEvent(AccessibilityEvent event) {}
    @Override public void onInterrupt() { releaseTouch(); }

    static void releaseTouch() {
        InjectService service = self;
        if (service == null) return;
        service.path.clear();
        if (service.liveDrag != null) service.liveDrag.release();
    }

    public void touch(String action, float nx, float ny, int w, int h) {
        int px = Math.max(0, Math.min(w - 1, Math.round(nx * w)));
        int py = Math.max(0, Math.min(h - 1, Math.round(ny * h)));
        if (Build.VERSION.SDK_INT >= 26) {
            if (liveDrag == null) liveDrag = new OreoDrag(this);
            liveDrag.touch(action, px, py);
            return;
        }
        if ("down".equals(action)) {
            path.clear();
            path.add(new PointF(px, py));
            downAt = System.currentTimeMillis();
        } else if ("move".equals(action)) {
            if (!path.isEmpty()) {
                if (path.size() < 120) path.add(new PointF(px, py));
            }
        } else if ("up".equals(action)) {
            commit();
        }
    }

    private void commit() {
        if (path.isEmpty()) return;
        ArrayList<PointF> pts = new ArrayList<>(path);
        path.clear();
        long dur = Math.max(60, Math.min(1200, System.currentTimeMillis() - downAt));

        if (Root.available()) {
            PointF a = pts.get(0), b = pts.get(pts.size() - 1);
            if (pts.size() <= 1 || (Math.abs(a.x - b.x) < 6 && Math.abs(a.y - b.y) < 6)) {
                Root.run("input tap " + Math.round(a.x) + " " + Math.round(a.y));
            } else {
                Root.run("input swipe " + Math.round(a.x) + " " + Math.round(a.y)
                        + " " + Math.round(b.x) + " " + Math.round(b.y) + " " + dur);
            }
            return;
        }

        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N || self == null) return;
        Path p = new Path();
        p.moveTo(pts.get(0).x, pts.get(0).y);
        for (int i = 1; i < pts.size(); i++) p.lineTo(pts.get(i).x, pts.get(i).y);
        try {
            GestureDescription.Builder gb = new GestureDescription.Builder();
            gb.addStroke(new GestureDescription.StrokeDescription(p, 0, dur));
            dispatchGesture(gb.build(), null, null);
        } catch (Exception ignored) {}
    }


    /**
     * 双指缩放：一次派发两条对称的 StrokeDescription（从 startDist 张到 endDist）。
     * 无障碍手势没法做「实时跟随的连续多指」，所以按手势整体动画一次——
     * 缩放手感够用，又不会像单指那样把缩放识别成拖动。
     */
    public void pinch(float cx, float cy, float startDist, float endDist, float angleDeg, int w, int h) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N || self == null) return;
        float angle = (float) Math.toRadians(angleDeg);
        double dx = Math.cos(angle) * startDist / 2.0, dy = Math.sin(angle) * startDist / 2.0;
        double ex = Math.cos(angle) * endDist / 2.0, ey = Math.sin(angle) * endDist / 2.0;
        float ccx = cx * w, ccy = cy * h;

        Path a = new Path();
        a.moveTo(ccx - (float) dx, ccy - (float) dy);
        a.lineTo(ccx - (float) ex, ccy - (float) ey);
        Path b = new Path();
        b.moveTo(ccx + (float) dx, ccy + (float) dy);
        b.lineTo(ccx + (float) ex, ccy + (float) ey);

        try {
            GestureDescription.Builder gb = new GestureDescription.Builder();
            gb.addStroke(new GestureDescription.StrokeDescription(a, 0, 260));
            gb.addStroke(new GestureDescription.StrokeDescription(b, 0, 260));
            dispatchGesture(gb.build(), null, null);
        } catch (Exception ignored) {}
    }

    /**
     * 把整段文本填进当前输入框（控制端「发送文本」）。
     * 用 ACTION_SET_TEXT 而不是逐字符模拟按键：中文、粘贴长文本都能一次进去，
     * 也不受当前输入法状态影响。失败时（节点不支持）返回 false。
     */
    public boolean typeText(String text) {
        try {
            AccessibilityNodeInfo node = findFocus(AccessibilityNodeInfo.FOCUS_INPUT);
            if (node == null) {
                AccessibilityNodeInfo root = getRootInActiveWindow();
                if (root != null) node = root.findFocus(AccessibilityNodeInfo.FOCUS_INPUT);
            }
            if (node == null) return false;
            Bundle args = new Bundle();
            args.putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text);
            return node.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args);
        } catch (Exception e) {
            return false;
        }
    }

    /** 双指滑动（支持垂直与水平）：两条平行 stroke 一起移动。 */
    public void scrollTwo(float cx, float cy, float dyPx, int w, int h) {
        scrollTwo(cx, cy, 0f, dyPx, w, h);
    }

    public void scrollTwo(float cx, float cy, float dxPx, float dyPx, int w, int h) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N || self == null) return;
        float x = cx * w, y = cy * h;
        boolean horiz = Math.abs(dxPx) > Math.abs(dyPx);
        float spread = Math.max(54, (horiz ? h : w) * 0.07f);
        float x2 = Math.max(w * 0.04f, Math.min(w * 0.96f, x + dxPx));
        float y2 = Math.max(h * 0.04f, Math.min(h * 0.96f, y + dyPx));
        Path a = new Path();
        Path b = new Path();
        if (horiz) {
            a.moveTo(x, Math.max(10, y - spread));
            a.lineTo(x2, Math.max(10, y2 - spread));
            b.moveTo(x, Math.min(h - 10, y + spread));
            b.lineTo(x2, Math.min(h - 10, y2 + spread));
        } else {
            a.moveTo(Math.max(10, x - spread), y);
            a.lineTo(Math.max(10, x2 - spread), y2);
            b.moveTo(Math.min(w - 10, x + spread), y);
            b.lineTo(Math.min(w - 10, x2 + spread), y2);
        }
        try {
            GestureDescription.Builder gb = new GestureDescription.Builder();
            gb.addStroke(new GestureDescription.StrokeDescription(a, 0, 220));
            gb.addStroke(new GestureDescription.StrokeDescription(b, 0, 220));
            dispatchGesture(gb.build(), null, null);
        } catch (Exception ignored) {}
    }

    /** 把文本写进系统剪贴板（控制端「发送剪贴板」）。 */
    public boolean setClipboard(String text) {
        try {
            android.content.ClipboardManager cm = (android.content.ClipboardManager)
                    getSystemService(android.content.Context.CLIPBOARD_SERVICE);
            if (cm == null) return false;
            cm.setPrimaryClip(android.content.ClipData.newPlainText("PadRelay", text));
            return true;
        } catch (Exception e) {
            return false;
        }
    }

    /** 读系统剪贴板（控制端「获取剪贴板」）。Android 10+ 要求本服务在前台可见，失败返回 null。 */
    public String getClipboard() {
        try {
            android.content.ClipboardManager cm = (android.content.ClipboardManager)
                    getSystemService(android.content.Context.CLIPBOARD_SERVICE);
            if (cm == null || !cm.hasPrimaryClip() || cm.getPrimaryClip() == null) return null;
            CharSequence cs = cm.getPrimaryClip().getItemAt(0).coerceToText(this);
            return cs == null ? null : cs.toString();
        } catch (Exception e) {
            return null;
        }
    }

    public void key(String k) {
        if (k == null || k.isEmpty()) return;
        if (k.length() == 1) {
            insertIntoFocused(k);
            return;
        }
        String norm = k.trim().toLowerCase();
        switch (norm) {
            case "back": case "escape": case "esc":
                performGlobalAction(GLOBAL_ACTION_BACK);
                break;
            case "home":
                performGlobalAction(GLOBAL_ACTION_HOME);
                break;
            case "recents": case "alt+tab":
                performGlobalAction(GLOBAL_ACTION_RECENTS);
                break;
            case "power": {
                if (Root.available()) {
                    Root.run("input keyevent 26");
                } else {
                    PowerManager pm = (PowerManager) getSystemService(Context.POWER_SERVICE);
                    if (pm != null && pm.isInteractive() && Build.VERSION.SDK_INT >= 28) {
                        performGlobalAction(GLOBAL_ACTION_LOCK_SCREEN);
                    } else {
                        wakeScreen();
                    }
                }
                break;
            }
            case "space":
                insertIntoFocused(" ");
                break;
            case "enter":
                editFocusedNode("enter");
                break;
            case "backspace":
                editFocusedNode("backspace");
                break;
            case "delete":
                editFocusedNode("delete");
                break;
            case "arrowleft": case "left":
                editFocusedNode("left");
                break;
            case "arrowright": case "right":
                editFocusedNode("right");
                break;
            case "key_home": case "nav_home":
                editFocusedNode("home");
                break;
            case "end":
                editFocusedNode("end");
                break;
            case "ctrl+a":
                editFocusedNode("select_all");
                break;
            case "ctrl+c":
                editFocusedNode("copy");
                break;
            case "ctrl+v":
                editFocusedNode("paste");
                break;
            case "ctrl+x":
                editFocusedNode("cut");
                break;
            default: break;
        }
    }

    private AccessibilityNodeInfo findEditableFocus() {
        try {
            AccessibilityNodeInfo node = findFocus(AccessibilityNodeInfo.FOCUS_INPUT);
            if (node == null) {
                AccessibilityNodeInfo root = getRootInActiveWindow();
                if (root != null) node = root.findFocus(AccessibilityNodeInfo.FOCUS_INPUT);
            }
            return node;
        } catch (Exception e) {
            return null;
        }
    }

    private String currentNodeText(AccessibilityNodeInfo node) {
        if (node == null || node.isShowingHintText()) return "";
        CharSequence cs = node.getText();
        return cs == null ? "" : cs.toString();
    }

    private void setNodeTextAndCursor(AccessibilityNodeInfo node, String text, int cursor) {
        Bundle args = new Bundle();
        args.putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text);
        if (node.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args)) {
            int pos = Math.max(0, Math.min(text.length(), cursor));
            Bundle sel = new Bundle();
            sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_START_INT, pos);
            sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_END_INT, pos);
            node.performAction(AccessibilityNodeInfo.ACTION_SET_SELECTION, sel);
        }
    }

    private void insertIntoFocused(String ins) {
        AccessibilityNodeInfo node = findEditableFocus();
        if (node == null || !node.isEditable()) return;
        String cur = currentNodeText(node);
        int a = node.getTextSelectionStart(), b = node.getTextSelectionEnd();
        if (a < 0 || b < 0 || a > cur.length() || b > cur.length()) {
            a = b = cur.length();
        }
        int lo = Math.min(a, b), hi = Math.max(a, b);
        String next = cur.substring(0, lo) + ins + cur.substring(hi);
        setNodeTextAndCursor(node, next, lo + ins.length());
    }

    private void editFocusedNode(String op) {
        AccessibilityNodeInfo node = findEditableFocus();
        if (node == null) return;
        String cur = currentNodeText(node);
        int a = node.getTextSelectionStart(), b = node.getTextSelectionEnd();
        if (a < 0 || b < 0 || a > cur.length() || b > cur.length()) {
            a = b = cur.length();
        }
        int lo = Math.min(a, b), hi = Math.max(a, b);
        switch (op) {
            case "copy":
                node.performAction(AccessibilityNodeInfo.ACTION_COPY);
                return;
            case "paste":
                node.performAction(AccessibilityNodeInfo.ACTION_PASTE);
                return;
            case "cut":
                node.performAction(AccessibilityNodeInfo.ACTION_CUT);
                return;
            case "select_all": {
                Bundle sel = new Bundle();
                sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_START_INT, 0);
                sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_END_INT, cur.length());
                node.performAction(AccessibilityNodeInfo.ACTION_SET_SELECTION, sel);
                return;
            }
            case "enter":
                if (Build.VERSION.SDK_INT >= 30) {
                    if (node.performAction(0x01020054)) return; // ACTION_IME_ENTER
                }
                if (node.isEditable() && node.isMultiLine()) insertIntoFocused("\n");
                return;
            case "backspace":
                if (!node.isEditable()) return;
                if (lo != hi) {
                    setNodeTextAndCursor(node, cur.substring(0, lo) + cur.substring(hi), lo);
                } else if (lo > 0) {
                    int prev = Character.offsetByCodePoints(cur, lo, -1);
                    setNodeTextAndCursor(node, cur.substring(0, prev) + cur.substring(lo), prev);
                }
                return;
            case "delete":
                if (!node.isEditable()) return;
                if (lo != hi) {
                    setNodeTextAndCursor(node, cur.substring(0, lo) + cur.substring(hi), lo);
                } else if (lo < cur.length()) {
                    int nxt = Character.offsetByCodePoints(cur, lo, 1);
                    setNodeTextAndCursor(node, cur.substring(0, lo) + cur.substring(nxt), lo);
                }
                return;
            case "left": {
                int pos = (lo != hi) ? lo : (lo > 0 ? Character.offsetByCodePoints(cur, lo, -1) : 0);
                Bundle sel = new Bundle();
                sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_START_INT, pos);
                sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_END_INT, pos);
                node.performAction(AccessibilityNodeInfo.ACTION_SET_SELECTION, sel);
                return;
            }
            case "right": {
                int pos = (lo != hi) ? hi : (hi < cur.length() ? Character.offsetByCodePoints(cur, hi, 1) : cur.length());
                Bundle sel = new Bundle();
                sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_START_INT, pos);
                sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_END_INT, pos);
                node.performAction(AccessibilityNodeInfo.ACTION_SET_SELECTION, sel);
                return;
            }
            case "home": {
                Bundle sel = new Bundle();
                sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_START_INT, 0);
                sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_END_INT, 0);
                node.performAction(AccessibilityNodeInfo.ACTION_SET_SELECTION, sel);
                return;
            }
            case "end": {
                Bundle sel = new Bundle();
                sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_START_INT, cur.length());
                sel.putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_END_INT, cur.length());
                node.performAction(AccessibilityNodeInfo.ACTION_SET_SELECTION, sel);
                return;
            }
        }
    }

    private void wakeScreen() {
        try {
            PowerManager pm = (PowerManager) getSystemService(Context.POWER_SERVICE);
            if (pm == null) return;
            PowerManager.WakeLock wl = pm.newWakeLock(
                    PowerManager.SCREEN_BRIGHT_WAKE_LOCK
                            | PowerManager.ACQUIRE_CAUSES_WAKEUP
                            | PowerManager.ON_AFTER_RELEASE, "padrelay:wake");
            wl.acquire(1500);
        } catch (Exception ignored) {}
    }

    /** 快照：root 走 screencap，免 root 走无障碍截图，都不占用 MediaProjection 通道。 */
    public interface JpegCallback { void onJpeg(byte[] jpg); }

    public void screenshot(final JpegCallback cb) {
        if (Root.available()) {
            new Thread(() -> cb.onJpeg(rootScreencap()), "padrelay-snap").start();
            return;
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            try {
                takeScreenshot(Display.DEFAULT_DISPLAY, getMainExecutor(),
                        new AccessibilityService.TakeScreenshotCallback() {
                            @Override
                            public void onSuccess(AccessibilityService.ScreenshotResult r) {
                                Log.i("PadRelay", "a11y takeScreenshot success");
                                Bitmap hw = null, soft = null, small = null;
                                try {
                                    hw = Bitmap.wrapHardwareBuffer(r.getHardwareBuffer(), r.getColorSpace());
                                    soft = hw.copy(Bitmap.Config.ARGB_8888, false);
                                    r.getHardwareBuffer().close();
                                    small = scale(soft);
                                    ByteArrayOutputStream o = new ByteArrayOutputStream();
                                    small.compress(Bitmap.CompressFormat.JPEG, 55, o);
                                    cb.onJpeg(o.toByteArray());
                                } catch (Exception e) {
                                    Log.e("PadRelay", "a11y screenshot convert failed", e);
                                    cb.onJpeg(null);
                                } finally {
                                    if (hw != null) hw.recycle();
                                    if (soft != null) soft.recycle();
                                    if (small != null) small.recycle();
                                }
                            }

                            @Override
                            public void onFailure(int errorCode) {
                                Log.w("PadRelay", "a11y takeScreenshot failed code=" + errorCode);
                                cb.onJpeg(null);
                            }
                        });
            } catch (Exception e) {
                Log.e("PadRelay", "a11y takeScreenshot threw", e);
                cb.onJpeg(null);
            }
        } else {
            Log.w("PadRelay", "a11y screenshot unsupported on this API");
            cb.onJpeg(null);
        }
    }

    public static byte[] rootScreencap() {
        byte[] png = Root.execBinary("screencap -p");
        if (png.length == 0) return null;
        Bitmap b = BitmapFactory.decodeByteArray(png, 0, png.length);
        if (b == null) return null;
        Bitmap s = scale(b);
        ByteArrayOutputStream o = new ByteArrayOutputStream();
        s.compress(Bitmap.CompressFormat.JPEG, 55, o);
        b.recycle();
        s.recycle();
        return o.toByteArray();
    }

    private static Bitmap scale(Bitmap b) {
        int w = 480;
        int h = Math.max(1, Math.round(w * (float) b.getHeight() / b.getWidth()));
        return Bitmap.createScaledBitmap(b, w, h, true);
    }
}
