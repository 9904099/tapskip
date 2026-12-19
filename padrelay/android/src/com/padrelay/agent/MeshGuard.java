package com.padrelay.agent;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.util.Log;

import java.io.File;
import java.io.FileOutputStream;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * EasyTier 组网守护（App 内置，不依赖 NAS / ADB / su.d 的开机时序）。
 *
 * Wi-Fi 与移动网络切换、系统回收后台进程时，检查设备已有的 EasyTier 服务。
 *
 * 实现：检查逻辑写成 shell 脚本，由 App 用 root 单次 fork 执行（幂等，可随便重入），
 * 触发点 = 被控服务常驻启动 + 网络切换（4s/18s 两次）+ 每 60s 定时巡检。
 * 脚本自己判断三件事：
 *   1. easytier-core 没在跑 → 调设备上现成的 90-easytier.sh（Magisk / SuperSU 通用入口）
 *   2. 已配置健康检查地址且连续 3 次探测失败时，重启 EasyTier 内核。
 * 没装组网组件的设备（如纯主控端）返回 10，本进程内不再重复 fork su。
 */
public final class MeshGuard {
    private static final String TAG = "PadRelayMesh";
    private static final long PERIOD_MS = 60_000L;

    private static final int RC_ABSENT = 10;    // 本机没有组网组件
    private static final int RC_NO_ENTRY = 11;  // 有组件但找不到启动入口
    private static final int RC_FAILED = 12;    // 拉起失败

    private static final ScheduledExecutorService worker = Executors.newSingleThreadScheduledExecutor(r -> {
        Thread t = new Thread(r, "mesh-guard");
        t.setDaemon(true);
        return t;
    });
    private static final AtomicBoolean loopOn = new AtomicBoolean();
    private static final AtomicBoolean inFlight = new AtomicBoolean();

    private static volatile boolean absent;         // 无组件：本进程内不再尝试
    private static volatile boolean noEntry;
    private static volatile String lastState = "";
    /** 同一轮巡检里顺带看到的两条救援通道状态：up / started / failed / absent。 */
    private static volatile long lastCheckAt;
    private static volatile long lastNetTriggerAt;
    private static ConnectivityManager.NetworkCallback callback;
    private static ScheduledFuture<?> periodic;
    private static volatile long guardGeneration;

    private MeshGuard() {}

    // ---------------------------------------------------------------- 生命周期

    /** 被控服务启动时调用一次；重复调用安全。 */
    public static synchronized void start(Context c) {
        final Context app = c.getApplicationContext();
        if (!loopOn.compareAndSet(false, true)) return;
        registerNetworkCallback(app);
        guardGeneration++;
        periodic = worker.scheduleWithFixedDelay(() -> tick(app), 0, PERIOD_MS, TimeUnit.MILLISECONDS);
    }

    /** 用户显式停止被控时调用。 */
    public static synchronized void stop() {
        loopOn.set(false);
        guardGeneration++;
        if (periodic != null) {
            periodic.cancel(false);
            periodic = null;
        }
        Context app = lastApp;
        if (app != null) unregisterNetworkCallback(app);
    }

    private static volatile Context lastApp;

    /** 设置页「立即检查 / 重连」：不等定时器，马上跑一次。 */
    public static void checkNow(Context c, Runnable done) {
        final Context app = c.getApplicationContext();
        lastApp = app;
        worker.execute(() -> {
            try {
                absent = noEntry = false;
                tick(app);
            } finally {
                if (done != null) done.run();
            }
        });
    }

    /** 设置页展示用的一句话状态。 */
    public static String statusLine(Context c) {
        if (!Root.available()) return "未 root：组网守护不适用（root 设备才会自动保活）";
        if (absent) return "本机未安装组网组件（/data/adb/easytier），守护不介入";
        if (noEntry) return "已装组网组件但找不到启动入口（90-easytier.sh）";
        if (lastState.isEmpty()) return "尚未检查";
        String when = lastCheckAt == 0 ? "" : "  ·  " + ago(System.currentTimeMillis() - lastCheckAt);
        return lastState + when;
    }

    // ---------------------------------------------------------------- 网络变化

    private static void registerNetworkCallback(Context app) {
        lastApp = app;
        if (callback != null) return;
        try {
            ConnectivityManager cm = (ConnectivityManager) app.getSystemService(Context.CONNECTIVITY_SERVICE);
            if (cm == null) return;
            callback = new ConnectivityManager.NetworkCallback() {
                @Override public void onAvailable(Network network) { scheduleAfterNetworkChange(); }
                @Override public void onLost(Network network) { scheduleAfterNetworkChange(); }
            };
            NetworkRequest req = new NetworkRequest.Builder()
                    .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                    .build();
            cm.registerNetworkCallback(req, callback);
        } catch (Throwable t) {
            Log.w(TAG, "registerNetworkCallback failed", t);
        }
    }

    private static void unregisterNetworkCallback(Context app) {
        ConnectivityManager.NetworkCallback cb = callback;
        callback = null;
        if (cb == null) return;
        try {
            ConnectivityManager cm = (ConnectivityManager) app.getSystemService(Context.CONNECTIVITY_SERVICE);
            if (cm != null) cm.unregisterNetworkCallback(cb);
        } catch (Throwable ignored) { }
    }

    /**
     * 切网后立刻重连往往还拿不到 IP / DNS，太早检查会白跑一次 su；
     * 4s 一次、18s 再来一次，两次都失败才交给 60s 定时巡检。
     * 移动网络下 onLost 会连发多条，这里 5s 内只响应第一条。
     */
    private static void scheduleAfterNetworkChange() {
        long now = System.currentTimeMillis();
        if (now - lastNetTriggerAt < 5000) return;
        lastNetTriggerAt = now;
        final Context app = lastApp;
        if (app == null) return;
        long generation = guardGeneration;
        Runnable check = () -> {
            if (loopOn.get() && guardGeneration == generation) tick(app);
        };
        worker.schedule(check, 4, TimeUnit.SECONDS);
        worker.schedule(check, 18, TimeUnit.SECONDS);
    }

    // ---------------------------------------------------------------- 单次检查

    private static void tick(Context app) {
        if (absent || noEntry) return;
        // Root.available() 自己带 3s 失败节流，开机早期 su 没就绪也会在后续轮次恢复，
        // 所以这里不缓存「无 root」，否则一次开机竞态就永久关掉守护。
        if (!Root.available()) return;
        if (!inFlight.compareAndSet(false, true)) return;
        try {
            File script = scriptFile(app);
            if (script == null) return;
            // 只传脚本路径：脚本自己打印 state= 与 rc=，不依赖 `; echo $?`（见 SCRIPT 注释）。
            String out = Root.exec("sh " + script.getAbsolutePath());
            int rc = parseRc(out);
            String state = firstState(out);
            if (rc == RC_ABSENT) {
                absent = true;
                Log.i(TAG, "mesh component not installed, guard idle");
            } else if (rc == RC_NO_ENTRY) {
                noEntry = true;
                Log.w(TAG, "mesh component present but no launcher entry");
            }
            lastState = describe(rc, state);
            lastCheckAt = System.currentTimeMillis();
            if (!lastState.equals(previous)) {
                Log.i(TAG, "mesh state -> " + lastState + " (raw: " + oneLine(out) + ")");
                previous = lastState;
            }
        } catch (Throwable t) {
            Log.w(TAG, "mesh tick failed", t);
        } finally {
            inFlight.set(false);
        }
    }

    private static volatile String previous = "";

    private static String describe(int rc, String raw) {
        switch (rc) {
            case RC_ABSENT:   return "本机未安装组网组件";
            case RC_NO_ENTRY: return "找不到组网启动入口";
            case RC_FAILED:   return "组网拉起失败，稍后自动重试";
            default: break;
        }
        if (rc < 0) {
            return raw.isEmpty() ? "检查失败（root 未就绪或无输出）" : raw;
        }
        if (raw.startsWith("state=ok")) {
            String core = field(raw, "core=");
            return "组网正常" + (core.isEmpty() ? "" : "（内核 " + core + "）");
        }
        if (raw.startsWith("state=started")) return "已重新拉起组网";
        if (raw.startsWith("state=restart")) return "探活失败，已重启组网内核";
        if (raw.startsWith("state=waiting")) return "组网守护在跑，等待内核重启";
        if (raw.startsWith("state=degraded")) {
            String skip = field(raw, "skip=");
            return "组网探活失败 " + (skip.isEmpty() ? "?" : skip) + "/3";
        }
        return raw.isEmpty() ? "检查无输出" : raw;
    }

    private static String field(String line, String key) {
        int i = line.indexOf(key);
        if (i < 0) return "";
        int start = i + key.length();
        int end = line.indexOf(' ', start);
        return end < 0 ? line.substring(start) : line.substring(start, end);
    }

    // ---------------------------------------------------------------- 脚本落地

    private static File scriptFile(Context app) {
        File f = new File(app.getFilesDir(), "mesh-guard.sh");
        try {
            // 逐字节比对：升级后脚本内容变了要立刻覆盖，不能只看文件是否存在。
            if (f.exists() && f.length() == SCRIPT.getBytes(StandardCharsets.UTF_8).length) {
                byte[] cur = new byte[(int) f.length()];
                try (java.io.FileInputStream in = new java.io.FileInputStream(f)) {
                    int off = 0;
                    while (off < cur.length) {
                        int n = in.read(cur, off, cur.length - off);
                        if (n <= 0) break;
                        off += n;
                    }
                }
                if (new String(cur, StandardCharsets.UTF_8).equals(SCRIPT)) return f;
            }
            try (FileOutputStream os = new FileOutputStream(f)) {
                os.write(SCRIPT.getBytes(StandardCharsets.UTF_8));
            }
            // sh 只需要可读；不给可执行位，统一用 `sh <path>` 调用，避免挂载 noexec。
            f.setReadable(true, false);
            return f;
        } catch (Throwable t) {
            Log.w(TAG, "write mesh-guard.sh failed", t);
            return null;
        }
    }

    /** 脚本最后一行固定是 rc=N；取不到就当作 -1（视为执行异常）。 */
    private static int parseRc(String out) {
        for (String line : out.split("\n")) {
            line = line.trim();
            if (line.startsWith("rc=")) {
                try { return Integer.parseInt(line.substring(3).trim()); } catch (Exception ignored) { }
            }
        }
        return -1;
    }

    private static String firstState(String out) {
        for (String line : out.split("\n")) {
            line = line.trim();
            if (line.startsWith("state=")) return line;
        }
        return "";
    }

    private static String oneLine(String s) {
        return s == null ? "" : s.replace("\r", " ").replace("\n", " | ").trim();
    }

    private static String ago(long ms) {
        if (ms < 60_000) return "刚刚检查";
        long min = ms / 60_000;
        if (min < 60) return min + " 分钟前";
        return (min / 60) + " 小时前";
    }

    // ---------------------------------------------------------------- shell 脚本
    // 只在 root 下由 App 调用。所有结果都由脚本自己打印（state=... / rc=N），
    // 不依赖调用方用 `; echo $?` 取退出码——某些 su 实现只把第一条命令交给 root，
    // 后面的会被静默降级成普通用户执行。
    private static final String SCRIPT =
            "#!/system/bin/sh\n"
          + "# PadRelay mesh-guard: idempotent, run as root.\n"
          + "# rc: 0 ok/started, 10 component absent, 11 no launcher entry, 12 launch failed\n"
          + "D=/data/adb/easytier\n"
          + "CNT=\"$D/mesh-idle.cnt\"\n"
          + "BB=/system/xbin/busybox\n"
          + "[ -x \"$BB\" ] || BB=/data/adb/magisk/busybox\n"
          + "finish() {\n"
          + "  MESH_STATE=\"$2\"; MESH_RC=\"$1\"\n"
          + "  echo \"state=$MESH_STATE\"\n"
          + "  echo \"rc=$MESH_RC\"\n"
          + "  exit \"$MESH_RC\"\n"
          + "}\n"
          + "[ -x \"$D/easytier-core\" ] || finish 10 absent\n"
          + "core_pid() {\n"
          + "  if [ -s \"$D/easytier.pid\" ]; then\n"
          + "    P=$(cat \"$D/easytier.pid\" 2>/dev/null)\n"
          + "    case \"$P\" in ''|*[!0-9]*) : ;; *)\n"
          + "      if [ \"$(cat \"/proc/$P/comm\" 2>/dev/null)\" = easytier-core ]; then echo \"$P\"; return 0; fi ;;\n"
          + "    esac\n"
          + "  fi\n"
          + "  for d in /proc/[0-9]*; do\n"
          + "    if [ \"$(cat \"$d/comm\" 2>/dev/null)\" = easytier-core ]; then echo \"${d#/proc/}\"; return 0; fi\n"
          + "  done\n"
          + "  return 1\n"
          + "}\n"
          + "supervisor_pid() {\n"
          + "  [ -s \"$D/supervisor.pid\" ] || return 1\n"
          + "  P=$(cat \"$D/supervisor.pid\" 2>/dev/null)\n"
          + "  case \"$P\" in ''|*[!0-9]*) return 1 ;; esac\n"
          + "  [ -r \"/proc/$P/cmdline\" ] || return 1\n"
          + "  \"$BB\" tr '\\000' ' ' < \"/proc/$P/cmdline\" 2>/dev/null | \"$BB\" grep -q easytier.sh || return 1\n"
          + "  echo \"$P\"\n"
          + "}\n"
          + "launch() {\n"
          + "  for e in \"$D/90-easytier.sh\" /su/su.d/90-easytier.sh /data/adb/service.d/90-easytier.sh; do\n"
          + "    if [ -f \"$e\" ]; then /system/bin/sh \"$e\" >/dev/null 2>&1; echo \"entry=$e\"; return 0; fi\n"
          + "  done\n"
          + "  [ -x \"$D/easytier.sh\" ] && [ -x \"$BB\" ] || return 1\n"
          + "  \"$BB\" start-stop-daemon -S -b -m -p \"$D/launcher.pid\" -x /system/bin/sh -- \"$D/easytier.sh\" "
          +       "</dev/null >>\"$D/log/launcher.log\" 2>&1\n"
          + "  echo \"entry=direct\"\n"
          + "}\n"
          + "CORE=$(core_pid)\n"
          + "if [ -z \"$CORE\" ]; then\n"
          + "  SUP=$(supervisor_pid)\n"
          + "  if [ -n \"$SUP\" ]; then finish 0 \"waiting supervisor=$SUP\"; fi\n"
          + "  OUT=$(launch) || finish 12 'launch-failed'\n"
          + "  finish 0 \"started $OUT\"\n"
          + "fi\n"
          + "HUB=$(cat \"$D/health-target\" 2>/dev/null)\n"
          + "case \"$HUB\" in ''|*[!0-9.]*) finish 0 \"ok core=$CORE\" ;; esac\n"
          + "if ! printf '%s\\n' \"$HUB\" | awk -F '[.]' '\n"
          + "  NF != 4 { exit 1 }\n"
          + "  { for (i = 1; i <= 4; i++) if ($i == \"\" || $i > 255) exit 1 }\n"
          + "'; then\n"
          + "  finish 0 \"ok core=$CORE\"\n"
          + "fi\n"
          + "FAIL=$(cat \"$CNT\" 2>/dev/null)\n"
          + "case \"$FAIL\" in ''|*[!0-9]*) FAIL=0 ;; esac\n"
          + "if /system/bin/ping -c 1 -W 2 \"$HUB\" >/dev/null 2>&1; then\n"
          + "  [ \"$FAIL\" != 0 ] && echo 0 > \"$CNT\" 2>/dev/null\n"
          + "  finish 0 \"ok core=$CORE ping=1\"\n"
          + "fi\n"
          + "FAIL=$((FAIL+1))\n"
          + "echo \"$FAIL\" > \"$CNT\" 2>/dev/null\n"
          + "{\n"
          + "  echo \"--- $(date '+%F %T') probe failed $FAIL/3\"\n"
          + "  /system/bin/ping -c 1 -W 2 \"$HUB\" 2>&1 | \"$BB\" tail -3\n"
          + "  ip -4 route get \"$HUB\" 2>&1\n"
          + "  ip -4 rule show 2>/dev/null | \"$BB\" head -8\n"
          + "} >> \"$D/log/mesh-guard.log\" 2>&1\n"
          + "SZ=$(wc -c < \"$D/log/mesh-guard.log\" 2>/dev/null)\n"
          + "[ \"${SZ:-0}\" -gt 262144 ] && mv \"$D/log/mesh-guard.log\" \"$D/log/mesh-guard.previous.log\"\n"
          + "if [ \"$FAIL\" -ge 3 ]; then\n"
          + "  echo 0 > \"$CNT\" 2>/dev/null\n"
          + "  kill -9 \"$CORE\" 2>/dev/null\n"
          + "  finish 0 \"restart core=$CORE after=$FAIL\"\n"
          + "fi\n"
          + "finish 0 \"degraded skip=$FAIL core=$CORE\"\n";
}
