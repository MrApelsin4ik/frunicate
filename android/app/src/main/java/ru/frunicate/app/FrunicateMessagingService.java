package ru.frunicate.app;

import android.os.Handler;
import android.os.Looper;
import com.google.firebase.messaging.FirebaseMessagingService;
import com.google.firebase.messaging.RemoteMessage;

public final class FrunicateMessagingService extends FirebaseMessagingService {
    @Override public void onMessageReceived(RemoteMessage message) {
        if (!getSharedPreferences("android", MODE_PRIVATE).getBoolean("pushEnabled", false)) return;
        String kind = message.getData().get("kind");
        long chat;
        try { chat = Long.parseLong(message.getData().get("chat")); }
        catch (NumberFormatException invalid) { return; }
        if ("message".equals(kind)) MediaAutoDownload.schedule(this);
        if (MainActivity.visible) return;
        Notifications.setup(this);
        Notifications.alert(this, kind, chat, message.getData().get("call"));
    }

    @Override public void onNewToken(String token) {
        if (getSharedPreferences("android", MODE_PRIVATE).getBoolean("pushEnabled", false)) {
            new Handler(Looper.getMainLooper()).post(() -> MainActivity.registerPush(this, token));
        }
    }
}
