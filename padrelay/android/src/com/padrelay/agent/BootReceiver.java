package com.padrelay.agent;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.os.Build;
import android.util.Log;

/**
 * 开机 / 覆盖安装后自动拉起常驻服务。
 *
 * 注意：这条路径在 MIUI 上并不可靠（AutoStartManagerService 会拦第三方开机广播，
 * 日志表现为 "Reject RestartService"），所以它不是唯一手段 —— 真正的兜底是
 * HealJobService 的持久化周期任务（系统记账、跨重启派发、不需要 root）。
 */
public class BootReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent i) {
        String action = i != null ? i.getAction() : null;
        Prefs prefs = new Prefs(c);

        // 先登记兜底任务（幂等），哪怕下面拉起服务失败也留下了后路
        if (prefs.configured() && prefs.agentOn()) {
            HealJobService.schedule(c);
        }

        if (!prefs.configured()) return;
        if (!prefs.agentOn()) return;   // 纯主控端设备：用户点过「停止」，开机不要自拉被控

        Intent s = new Intent(c, AgentService.class);
        s.setAction(AgentService.ACTION_BOOT);
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                c.startForegroundService(s);
            } else {
                c.startService(s);
            }
            Log.i("PadRelay", "BootReceiver(" + action + ") 已拉起被控服务");
        } catch (Exception e) {
            // Android 12+ 后台启动前台服务可能被拒（BackgroundServiceStartNotAllowed）。
            // 这里吞掉异常：兜底任务会在下一个 15 分钟窗口把服务拉回来。
            Log.w("PadRelay", "BootReceiver 拉起失败(" + action + "): " + e);
        }
    }
}
