package com.padrelay.agent;

import android.content.ClipData;
import android.os.IBinder;
import android.os.SystemClock;
import android.util.Base64;
import android.view.InputDevice;
import android.view.MotionEvent;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.lang.reflect.Method;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;

/**
 * root 侧输入注入 helper：由
 *   CLASSPATH=&lt;apk&gt; app_process /system/bin com.padrelay.agent.RootInject &lt;cmd&gt; [args]
 * 在 root shell 中启动。
 *
 * 已安装的 App 进程没有 INJECT_EVENTS 签名权限，且受 hidden API 限制；
 * 而 root/shell 进程可以通过 InputManager.injectInputEvent 直接派发任意 MotionEvent，
 * 包括 shell input 做不到的多点触控。这里只引用 public SDK 类型，
 * InputManager 走反射，避免编译期依赖 hidden API。
 *
 * 由 1.3.8 引入：让双指缩放 / 双指滚动在无障碍完全关闭时也可用。
 */
public final class RootInject {
    /** INJECT_INPUT_EVENT_MODE_ASYNC */
    private static final int MODE_ASYNC = 0;

    private RootInject() {}

    public static void main(String[] args) {
        try {
            if (args.length == 0) throw new IllegalArgumentException("missing cmd");
            String cmd = args[0];
            if ("stream".equals(cmd)) {
                stream();
                return;                       // 长驻进程，不要走下面的 "OK" 输出
            } else if ("selftest".equals(cmd)) {
                selfTest();
            } else if ("pinch".equals(cmd)) {
                // args: cx cy d1 d2 angle w h  (cx/cy 归一化，d1/d2/像素)
                float cx = f(args, 1), cy = f(args, 2), d1 = f(args, 3), d2 = f(args, 4);
                float angle = f(args, 5), w = f(args, 6), h = f(args, 7);
                float ccx = cx * w, ccy = cy * h;
                double ang = Math.toRadians(angle);
                float ux = (float) Math.cos(ang), uy = (float) Math.sin(ang);
                float[] a0 = {ccx - ux * d1 / 2f, ccy - uy * d1 / 2f};
                float[] b0 = {ccx + ux * d1 / 2f, ccy + uy * d1 / 2f};
                float[] a1 = {ccx - ux * d2 / 2f, ccy - uy * d2 / 2f};
                float[] b1 = {ccx + ux * d2 / 2f, ccy + uy * d2 / 2f};
                gesture(a0, b0, a1, b1, 260);
            } else if ("scroll2".equals(cmd)) {
                // args: cx cy dy w h  (cx/cy 归一化，dy 像素)
                float cx = f(args, 1), cy = f(args, 2), dy = f(args, 3);
                float w = f(args, 4), h = f(args, 5);
                float x = cx * w, y = cy * h, y2 = Math.max(h * 0.02f, Math.min(h * 0.98f, y + dy));
                float spread = Math.max(60, w * 0.08f);
                gesture(new float[]{x - spread, y}, new float[]{x + spread, y},
                        new float[]{x - spread, y2}, new float[]{x + spread, y2}, 240);
            } else if ("clipset".equals(cmd)) {
                // args: base64(utf8 text)。用 base64 是为了让中文、换行、引号都能安全穿过 shell。
                String text = new String(Base64.decode(args[1], Base64.DEFAULT), StandardCharsets.UTF_8);
                Object ic = clipboard();
                Method set = pickMethod(ic, "setPrimaryClip");
                ClipData clip = ClipData.newPlainText("PadRelay", text);
                set.invoke(ic, fillArgs(set, clip));
            } else if ("clipget".equals(cmd)) {
                Object ic = clipboard();
                Method get = pickMethod(ic, "getPrimaryClip");
                ClipData clip = (ClipData) get.invoke(ic, fillArgs(get, null));
                String s = "";
                if (clip != null && clip.getItemCount() > 0 && clip.getItemAt(0).getText() != null) {
                    s = clip.getItemAt(0).getText().toString();
                }
                System.out.println("CLIP:"
                        + Base64.encodeToString(s.getBytes(StandardCharsets.UTF_8), Base64.NO_WRAP));
            } else {
                throw new IllegalArgumentException("unknown cmd: " + cmd);
            }
            System.out.println("OK");
        } catch (Throwable t) {
            System.out.println("ERR " + t);
            t.printStackTrace(System.err);
            System.exit(1);
        }
    }

    private static float f(String[] a, int i) {
        if (i >= a.length) throw new IllegalArgumentException("missing arg " + i);
        return Float.parseFloat(a[i]);
    }

    /**
     * 拿系统剪贴板服务。App 进程在 Android 10+ 后台读剪贴板会被拒，
     * 但 root/shell 进程通过 IClipboard 直接读写没有这个限制。
     */
    private static Object clipboard() throws Exception {
        Class<?> sm = Class.forName("android.os.ServiceManager");
        IBinder b = (IBinder) sm.getMethod("getService", String.class).invoke(null, "clipboard");
        if (b == null) throw new IllegalStateException("clipboard service not available");
        Class<?> stub = Class.forName("android.content.IClipboard$Stub");
        return stub.getMethod("asInterface", IBinder.class).invoke(null, b);
    }

    /** AIDL 签名在 API 29/30/31 之间会多出 attributionTag 等参数，挑参数最少的重载。 */
    private static Method pickMethod(Object o, String name) throws Exception {
        Method best = null;
        for (Method m : o.getClass().getMethods()) {
            if (!m.getName().equals(name)) continue;
            if (best == null || m.getParameterTypes().length < best.getParameterTypes().length) best = m;
        }
        if (best == null) throw new NoSuchMethodException(name);
        return best;
    }

    private static Object[] fillArgs(Method m, ClipData clip) {
        Class<?>[] t = m.getParameterTypes();
        Object[] a = new Object[t.length];
        for (int i = 0; i < t.length; i++) {
            if (ClipData.class.isAssignableFrom(t[i])) a[i] = clip;
            else if (t[i] == String.class) a[i] = "com.android.shell";
            else if (t[i] == int.class || t[i] == Integer.class) a[i] = 0;
            else if (t[i] == long.class || t[i] == Long.class) a[i] = 0L;
            else if (t[i] == boolean.class || t[i] == Boolean.class) a[i] = false;
            else a[i] = null;
        }
        return a;
    }

    /**
     * 长驻实时注入通道（1.3.16）。从 stdin 逐行读指令：
     *   d &lt;x&gt; &lt;y&gt;  按下；若上一条手势还没抬起，先补一个 UP
     *   m &lt;x&gt; &lt;y&gt;  移动
     *   u          抬起
     *   q          退出
     *
     * 旧路径每次点击都要 fork 一次 `su -c 'input tap'`，实测 0.34s(小米8) /
     * 1.2s(Note4)，且是同步跑在 App 主线程上：点击期间消息队列被堵住，
     * 连点的 down/up 被下一次 down 清空，就会出现「点了没响应」。
     * 常驻进程里单条指令只剩一次 InputManager Binder 调用，滑动也无需重放。
     *
     * 用 localhost socket 而不是 stdin：MagiskSU 会透传 stdin，SuperSU 的
     * `su -c` 直接给 EOF，helper 一启动就退出。端口由父进程读 "PORT n" 拿到。
     */
    private static void stream() throws Exception {
        Object im = inputManager();
        Method inject = injectMethod(im.getClass());
        // getByName("127.0.0.1") 在老 MIUI 上会往 stdout 打一行
        // "[CDS][DNS] getAllByNameImpl netId = 0"，污染父进程的 PORT 握手。
        // getByAddress 用字面地址，不做任何名字解析。
        ServerSocket server = new ServerSocket(0, 1,
                InetAddress.getByAddress(new byte[]{127, 0, 0, 1}));
        System.out.println("PORT " + server.getLocalPort());
        System.out.flush();
        Socket sock = server.accept();
        server.close();
        BufferedReader in = new BufferedReader(
                new InputStreamReader(sock.getInputStream(), StandardCharsets.UTF_8));

        boolean pressed = false;
        long downTime = 0;
        float px = 0, py = 0;
        String line;
        while ((line = in.readLine()) != null) {
            line = line.trim();
            if (line.isEmpty()) continue;
            try {
                char op = line.charAt(0);
                if (op == 'q') break;
                if (op == 'd') {
                    String[] p = line.substring(1).trim().split("\\s+");
                    if (p.length < 2) continue;
                    if (pressed) {
                        send(im, inject, downTime, MotionEvent.ACTION_UP,
                                new float[][]{{px, py}});
                    }
                    px = Float.parseFloat(p[0]);
                    py = Float.parseFloat(p[1]);
                    downTime = SystemClock.uptimeMillis();
                    send(im, inject, downTime, MotionEvent.ACTION_DOWN,
                            new float[][]{{px, py}});
                    pressed = true;
                } else if (op == 'm') {
                    if (!pressed) continue;
                    String[] p = line.substring(1).trim().split("\\s+");
                    if (p.length < 2) continue;
                    px = Float.parseFloat(p[0]);
                    py = Float.parseFloat(p[1]);
                    send(im, inject, downTime, MotionEvent.ACTION_MOVE,
                            new float[][]{{px, py}});
                } else if (op == 'u') {
                    if (!pressed) continue;
                    send(im, inject, downTime, MotionEvent.ACTION_UP,
                            new float[][]{{px, py}});
                    pressed = false;
                }
            } catch (Throwable t) {
                System.err.println("stream: " + t);
            }
        }
        // 进程退出前收掉悬空的手指，避免设备一直处于按下状态。
        if (pressed) {
            try {
                send(im, inject, downTime, MotionEvent.ACTION_UP,
                        new float[][]{{px, py}});
            } catch (Exception ignored) {}
        }
    }

    /** 只探测能力，不真正派发事件，避免自检误触屏幕。 */
    private static void selfTest() throws Exception {
        Object im = inputManager();
        Method m = injectMethod(im.getClass());
        MotionEvent.PointerProperties[] pp = {new MotionEvent.PointerProperties()};
        pp[0].id = 0;
        pp[0].toolType = MotionEvent.TOOL_TYPE_FINGER;
        MotionEvent.PointerCoords[] pc = {new MotionEvent.PointerCoords()};
        pc[0].x = 10; pc[0].y = 10; pc[0].pressure = 1;
        MotionEvent ev = MotionEvent.obtain(SystemClock.uptimeMillis(), SystemClock.uptimeMillis(),
                MotionEvent.ACTION_DOWN, 1, pp, pc, 0, 0, 1, 1, 0, 0,
                InputDevice.SOURCE_TOUCHSCREEN, 0);
        ev.recycle();
        System.out.println("SELFTEST im=" + im.getClass().getName() + " inject=" + m.getName());
    }

    private static Object inputManager() throws Exception {
        Class<?> c = Class.forName("android.hardware.input.InputManager");
        return c.getMethod("getInstance").invoke(null);
    }

    private static Method injectMethod(Class<?> c) throws Exception {
        for (Method m : c.getDeclaredMethods()) {
            if (m.getName().equals("injectInputEvent") && m.getParameterTypes().length == 2) {
                m.setAccessible(true);
                return m;
            }
        }
        for (Method m : c.getMethods()) {
            if (m.getName().equals("injectInputEvent") && m.getParameterTypes().length == 2) {
                return m;
            }
        }
        throw new NoSuchMethodException("injectInputEvent(InputEvent,int)");
    }

    /** 完整多指序列：DOWN → POINTER_DOWN → N×MOVE → POINTER_UP → UP。 */
    private static void gesture(float[] a0, float[] b0, float[] a1, float[] b1, long durMs)
            throws Exception {
        Object im = inputManager();
        Method inject = injectMethod(im.getClass());
        long downTime = SystemClock.uptimeMillis();
        int steps = 12;
        long stepMs = Math.max(8, durMs / steps);

        send(im, inject, downTime, MotionEvent.ACTION_DOWN, new float[][]{a0});
        send(im, inject, downTime, pointerAction(MotionEvent.ACTION_POINTER_DOWN, 1),
                new float[][]{a0, b0});
        for (int s = 1; s <= steps; s++) {
            float k = (float) s / steps;
            send(im, inject, downTime, MotionEvent.ACTION_MOVE,
                    new float[][]{lerp(a0, a1, k), lerp(b0, b1, k)});
            Thread.sleep(stepMs);
        }
        send(im, inject, downTime, pointerAction(MotionEvent.ACTION_POINTER_UP, 1),
                new float[][]{a1, b1});
        send(im, inject, downTime, MotionEvent.ACTION_UP, new float[][]{a1});
    }

    private static int pointerAction(int base, int index) {
        return base | (index << MotionEvent.ACTION_POINTER_INDEX_SHIFT);
    }

    private static float[] lerp(float[] a, float[] b, float k) {
        return new float[]{a[0] + (b[0] - a[0]) * k, a[1] + (b[1] - a[1]) * k};
    }

    private static void send(Object im, Method inject, long downTime, int action, float[][] pts)
            throws Exception {
        int n = pts.length;
        MotionEvent.PointerProperties[] pp = new MotionEvent.PointerProperties[n];
        MotionEvent.PointerCoords[] pc = new MotionEvent.PointerCoords[n];
        for (int i = 0; i < n; i++) {
            pp[i] = new MotionEvent.PointerProperties();
            pp[i].id = i;
            pp[i].toolType = MotionEvent.TOOL_TYPE_FINGER;
            pc[i] = new MotionEvent.PointerCoords();
            pc[i].x = pts[i][0];
            pc[i].y = pts[i][1];
            pc[i].pressure = 1.0f;
            pc[i].size = 0.5f;
            pc[i].touchMajor = 8;
            pc[i].touchMinor = 8;
            pc[i].toolMajor = 8;
            pc[i].toolMinor = 8;
        }
        MotionEvent ev = MotionEvent.obtain(downTime, SystemClock.uptimeMillis(), action, n,
                pp, pc, 0, 0, 1.0f, 1.0f, 0, 0, InputDevice.SOURCE_TOUCHSCREEN, 0);
        inject.invoke(im, ev, MODE_ASYNC);
        ev.recycle();
    }
}
