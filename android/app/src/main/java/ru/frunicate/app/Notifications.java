package ru.frunicate.app;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.media.AudioAttributes;
import android.media.RingtoneManager;
import android.net.Uri;

final class Notifications {
    private static final String LOCATION = "live_location";
    private static final String MESSAGES = "messages";
    private static final String CALLS = "calls";

    static void setup(Context context) {
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        NotificationChannel location = new NotificationChannel(LOCATION, "Передача геопозиции", NotificationManager.IMPORTANCE_LOW);
        location.setShowBadge(false);
        manager.createNotificationChannel(location);
        manager.createNotificationChannel(new NotificationChannel(MESSAGES, "Сообщения", NotificationManager.IMPORTANCE_DEFAULT));
        NotificationChannel calls = new NotificationChannel(CALLS, "Входящие звонки", NotificationManager.IMPORTANCE_HIGH);
        calls.setSound(RingtoneManager.getDefaultUri(RingtoneManager.TYPE_RINGTONE),
            new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_NOTIFICATION_RINGTONE).build());
        manager.createNotificationChannel(calls);
    }

    static Notification location(Context context) {
        Intent stop = new Intent(context, LiveLocationService.class).setAction(LiveLocationService.ACTION_STOP);
        PendingIntent stopIntent = PendingIntent.getService(context, 1, stop, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        return new Notification.Builder(context, LOCATION)
            .setSmallIcon(R.drawable.notification_icon)
            .setContentTitle("Frunicate передаёт геопозицию")
            .setContentText("Передача продолжается, пока приложение свёрнуто")
            .setCategory(Notification.CATEGORY_SERVICE)
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setOngoing(true)
            .setContentIntent(open(context, 0))
            .addAction(new Notification.Action.Builder(null, "Остановить на устройстве", stopIntent).build()).build();
    }

    static void alert(Context context, String kind, long chat, String call) {
        boolean ringing = "call".equals(kind);
        if (ringing && (call == null || !call.matches("[A-Za-z0-9_-]{1,80}"))) return;
        if (!ringing && (!"message".equals(kind) || chat <= 0)) return;
        Notification notification = new Notification.Builder(context, ringing ? CALLS : MESSAGES)
            .setSmallIcon(R.drawable.notification_icon)
            .setContentTitle(ringing ? "Входящий звонок" : "Новое сообщение")
            .setContentText("Frunicate")
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setCategory(ringing ? Notification.CATEGORY_CALL : Notification.CATEGORY_MESSAGE)
            .setAutoCancel(true)
            .setTimeoutAfter(ringing ? 45_000 : 0)
            .setContentIntent(open(context, chat))
            .build();
        try {
            context.getSystemService(NotificationManager.class)
                .notify(ringing ? "call:" + call : "chat:" + chat, 1, notification);
        } catch (SecurityException denied) { /* notifications were turned off in system settings */ }
    }

    private static PendingIntent open(Context context, long chat) {
        String url = NativeApi.ORIGIN + (chat > 0 ? "/#/chat/id/" + chat : "/");
        Intent open = new Intent(Intent.ACTION_VIEW, Uri.parse(url), context, MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        return PendingIntent.getActivity(context, 0, open, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }
}
