package app.tapskip.demo;

import android.content.*;

public final class StopReceiver extends BroadcastReceiver {
    @Override public void onReceive(Context context, Intent intent) {
        context.stopService(new Intent(context, DemoService.class));
    }
}
