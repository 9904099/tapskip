package com.padrelay.agent;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.app.job.JobService;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.os.Build;
import android.util.Log;

/**
 * 非 root 兜底通道：JobScheduler 的「持久化周期任务」。
 *
 * 为什么需要它：
 *   1. 原来的开机自启靠 /su/su.d（SuperSU 的 daemonsu 一旦掉线，脚本全部不执行）；
 *   2. 应用自己的 BOOT_COMPLETED 在 MIUI 上会被 AutoStartManagerService 拦掉
 *      （日志 "Reject RestartService"）；
 *   3. AlarmManager 看门狗是在服务活着时布置的，服务从没起来过就没人布置。
 *
 * JobScheduler 的 setPersisted(true) 任务由 system_server 自己记账，重启后由系统
 * 重新派发，既不需要 root，也不要求应用收到开机广播。周期取系统允许的最小值 15 分钟。
 */
public class HealJobService extends JobService {
    private static final String TAG = "PadRelayHeal";
    private static final int JOB_ID = 4207;
    private static final long PERIOD_MS = 15 * 60 * 1000L;

    @Override public boolean onStartJob(JobParameters p) {
        Context c = getApplicationContext();
        Prefs prefs = new Prefs(c);
        if (!prefs.configured() || !prefs.agentOn()) {
            Log.i(TAG, "跳过兜底：未配置，或用户显式停止过被控");
            jobFinished(p, false);
            return false;
        }
        if (!AgentService.alive) {
            Log.i(TAG, "被控服务不在运行，兜底拉起");
            Intent s = new Intent(c, AgentService.class);
            s.setAction(AgentService.ACTION_WATCHDOG);
            try {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                    c.startForegroundService(s);
                } else {
                    c.startService(s);
                }
            } catch (Exception e) {
                Log.w(TAG, "兜底拉起失败: " + e);
            }
        } else {
            Log.i(TAG, "被控服务在运行，无需干预");
        }
        // 注意：这里绝对不能再次 schedule()。周期任务自身会自动重复，
        // 在 onStartJob 里重新登记会重置周期并立刻再派发一次，形成连跑的死循环（实测 80ms 内跑 4 次）。
        // 任务的登记只在三处发生：服务 onCreate、BootReceiver、MainActivity 启动。
        jobFinished(p, false);
        return false;
    }

    @Override public boolean onStopJob(JobParameters p) {
        return true; // 被系统中断则要求重排
    }

    /** 幂等登记：同一个 JOB_ID 重复 schedule 会替换旧任务，不会堆积。 */
    public static void schedule(Context c) {
        try {
            JobScheduler js = (JobScheduler) c.getSystemService(Context.JOB_SCHEDULER_SERVICE);
            if (js == null) return;
            JobInfo job = new JobInfo.Builder(JOB_ID, new ComponentName(c, HealJobService.class))
                    .setPersisted(true)          // 跨重启由系统重新派发
                    .setPeriodic(PERIOD_MS)      // 系统允许的最小周期
                    .build();
            js.schedule(job);
        } catch (Exception e) {
            Log.w(TAG, "登记兜底任务失败", e);
        }
    }

    public static void cancel(Context c) {
        try {
            JobScheduler js = (JobScheduler) c.getSystemService(Context.JOB_SCHEDULER_SERVICE);
            if (js != null) js.cancel(JOB_ID);
        } catch (Exception ignored) {}
    }
}
