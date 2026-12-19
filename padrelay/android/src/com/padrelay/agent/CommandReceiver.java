package com.padrelay.agent;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.os.Build;
import android.util.Log;

/**
 * 已导出的运维入口：让 adb / NAS watchdog 能可靠启停常驻服务。
 *
 * AgentService 本身 exported=false，从 shell 直接 am start-foreground-service 会被
 * 系统拒绝（"Requires permission not exported"）；由应用进程内的接收器转发即可。
 *
 *   adb shell am broadcast -a com.padrelay.agent.CMD_START -n com.padrelay.agent/.CommandReceiver
 *   adb shell am broadcast -a com.padrelay.agent.CMD_STOP  -n com.padrelay.agent/.CommandReceiver
 *
 * 注意：非 root 设备的 MediaProjection 授权仍必须走 SettingsActivity 的一次性确认，
 * 此接收器只能拉起「注册 + 心跳」，不能凭空获得投屏权限。
 */
public class CommandReceiver extends BroadcastReceiver {
    public static final String ACTION_START = "com.padrelay.agent.CMD_START";
    public static final String ACTION_STOP = "com.padrelay.agent.CMD_STOP";
    private static final String TAG = "PadRelay";

    @Override public void onReceive(Context c, Intent in) {
        String a = in != null ? in.getAction() : null;
        Log.i(TAG, "CommandReceiver action=" + a);
        if (!ACTION_START.equals(a) && !ACTION_STOP.equals(a)) return;
        Intent s = new Intent(c, AgentService.class);
        s.setAction(ACTION_STOP.equals(a) ? AgentService.ACTION_STOP : AgentService.ACTION_START);
        // 运维通道是一条显式指令：START 表示「这台要当被控端」，同步置位；STOP 由服务内部清掉。
        if (!ACTION_STOP.equals(a)) new Prefs(c).setAgentOn(true);
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) c.startForegroundService(s);
            else c.startService(s);
            Log.i(TAG, "service intent dispatched");
        } catch (Exception e) {
            Log.e(TAG, "service dispatch failed", e);
        }
    }
}
