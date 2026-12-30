package ru.frunicate.app;

import android.Manifest;
import android.app.Notification;
import android.app.Service;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.location.Location;
import android.location.LocationListener;
import android.location.LocationManager;
import android.location.LocationRequest;
import android.net.ConnectivityManager;
import android.net.Network;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Base64;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.Arrays;
import java.util.HashMap;
import java.util.Map;
import java.util.concurrent.ScheduledThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import javax.crypto.Cipher;
import javax.crypto.spec.GCMParameterSpec;
import javax.crypto.spec.SecretKeySpec;
import org.json.JSONArray;
import org.json.JSONObject;

public final class LiveLocationService extends Service implements LocationListener {
    static final String ACTION_STOP = "ru.frunicate.app.STOP_LOCATION";
    static final int NOTIFICATION_ID = 111;
    private static final long REFRESH_PERIOD_MS = 180_000;
    private static final long RETRY_MS = 45_000;
    private final Handler main = new Handler(Looper.getMainLooper());
    private final ScheduledThreadPoolExecutor network = new ScheduledThreadPoolExecutor(1);
    private final SecureRandom random = new SecureRandom();
    private final Map<Long, Share> shares = new HashMap<>();
    private final Map<Long, Location> sent = new HashMap<>();
    private final Map<Long, Long> sentAt = new HashMap<>();
    private LocationManager location;
    private ConnectivityManager connectivity;
    private Location latest;
    private String cookie;
    private String mode = "balanced";
    private volatile TrackingPolicy policy = TrackingPolicy.BALANCED;
    private boolean listening;
    private boolean retryQueued;
    private boolean connectivityRegistered;
    private volatile int lastStartId;
    private volatile int generation;
    private final BroadcastReceiver powerChange = new BroadcastReceiver() {
        @Override public void onReceive(Context context, Intent intent) { configureLocation(); }
    };
    private final ConnectivityManager.NetworkCallback networkChange = new ConnectivityManager.NetworkCallback() {
        @Override public void onAvailable(Network available) {
            try { network.execute(LiveLocationService.this::sendLatest); }
            catch (java.util.concurrent.RejectedExecutionException stopped) { }
        }
    };

    private record Share(long chat, long id, long expiresAt, byte[] key) {
        String path() { return "/api/chats/" + chat + "/messages/" + id + "/live-location"; }
    }

    @Override public void onCreate() {
        super.onCreate();
        location = getSystemService(LocationManager.class);
        connectivity = getSystemService(ConnectivityManager.class);
        try {
            connectivity.registerDefaultNetworkCallback(networkChange);
            connectivityRegistered = true;
        } catch (RuntimeException ignored) { }
        if (Build.VERSION.SDK_INT >= 33) {
            registerReceiver(powerChange, new IntentFilter(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED), RECEIVER_NOT_EXPORTED);
        } else {
            registerReceiver(powerChange, new IntentFilter(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED));
        }
        network.scheduleWithFixedDelay(this::refreshShares, REFRESH_PERIOD_MS, REFRESH_PERIOD_MS, TimeUnit.MILLISECONDS);
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        lastStartId = startId;
        if (intent == null || ACTION_STOP.equals(intent.getAction()) || !MainActivity.hasLocation(this)) {
            if (intent != null && ACTION_STOP.equals(intent.getAction())) {
                getSharedPreferences("android", MODE_PRIVATE).edit().putBoolean("locationPaused", true).apply();
            }
            stopSelf();
            return START_NOT_STICKY;
        }
        String session = intent.getStringExtra("cookie");
        String data = intent.getStringExtra("shares");
        if (session == null || data == null || data.length() > 48_000) {
            stopSelf();
            return START_NOT_STICKY;
        }
        mode = intent.getStringExtra("mode");
        Notification status = Notifications.location(this);
        if (Build.VERSION.SDK_INT >= 29) {
            startForeground(NOTIFICATION_ID, status, ServiceInfo.FOREGROUND_SERVICE_TYPE_LOCATION);
        } else {
            startForeground(NOTIFICATION_ID, status);
        }
        network.execute(() -> replaceShares(session, data, startId));
        configureLocation();
        return START_NOT_STICKY;
    }

    private void configureLocation() {
        if (location == null || !MainActivity.hasLocation(this)) return;
        TrackingPolicy selected = TrackingPolicy.select(mode, getSystemService(PowerManager.class).isPowerSaveMode());
        if (listening && selected == policy) return;
        location.removeUpdates(this);
        listening = false;
        policy = selected;
        network.execute(() -> sendLatest());
        try {
            String provider = null;
            if (Build.VERSION.SDK_INT >= 31 && location.isProviderEnabled(LocationManager.FUSED_PROVIDER)) {
                provider = LocationManager.FUSED_PROVIDER;
            } else if (selected != TrackingPolicy.PRECISE && location.isProviderEnabled(LocationManager.NETWORK_PROVIDER)) {
                provider = LocationManager.NETWORK_PROVIDER;
            } else if (checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED &&
                       location.isProviderEnabled(LocationManager.GPS_PROVIDER)) {
                provider = LocationManager.GPS_PROVIDER;
            } else if (location.isProviderEnabled(LocationManager.NETWORK_PROVIDER)) {
                provider = LocationManager.NETWORK_PROVIDER;
            }
            if (provider == null) { stopSelf(); return; }
            Location cached = location.getLastKnownLocation(provider);
            if (cached != null) onLocationChanged(cached);
            if (Build.VERSION.SDK_INT >= 31 && provider.equals(LocationManager.FUSED_PROVIDER)) {
                int quality = selected == TrackingPolicy.PRECISE ? LocationRequest.QUALITY_HIGH_ACCURACY
                    : selected == TrackingPolicy.SAVER ? LocationRequest.QUALITY_LOW_POWER : LocationRequest.QUALITY_BALANCED_POWER_ACCURACY;
                LocationRequest request = new LocationRequest.Builder(selected.interval)
                    .setQuality(quality).setMinUpdateDistanceMeters(selected.distance)
                    .setMaxUpdateDelayMillis(selected.interval * 2).build();
                location.requestLocationUpdates(provider, request, getMainExecutor(), this);
            } else {
                location.requestLocationUpdates(provider, selected.interval, selected.distance, this, Looper.getMainLooper());
            }
            listening = true;
        } catch (IllegalArgumentException | SecurityException unavailable) {
            stopSelf();
        }
    }

    @Override public void onProviderDisabled(String provider) {
        listening = false;
        configureLocation();
    }

    @Override public void onLocationChanged(Location fix) {
        if (network.isShutdown()) return;
        network.execute(() -> {
            if (latest == null || fix.getElapsedRealtimeNanos() >= latest.getElapsedRealtimeNanos()) latest = fix;
            sendLatest();
        });
    }

    private void replaceShares(String session, String data, int startId) {
        if (generation > 0) return;
        if (!session.equals(cookie)) {
            sent.clear();
            sentAt.clear();
        }
        cookie = session;
        Map<Long, Share> next = new HashMap<>();
        try {
            JSONArray list = new JSONArray(data);
            for (int i = 0; i < Math.min(200, list.length()); i++) {
                JSONObject item = list.getJSONObject(i);
                long id = item.getLong("messageId"), chat = item.getLong("chatId");
                if (id <= 0 || chat <= 0) continue;
                byte[] key = null;
                if (item.optBoolean("secret")) {
                    key = Base64.decode(item.optString("key"), Base64.NO_WRAP);
                    if (key.length != 32) continue;
                }
                next.put(id, new Share(chat, id, item.optLong("expiresAt"), key));
            }
        } catch (Exception malformed) {
            next.clear();
        }
        clearKeys();
        shares.putAll(next);
        sent.keySet().retainAll(shares.keySet());
        sentAt.keySet().retainAll(shares.keySet());
        scheduleExpiry();
        if (shares.isEmpty()) main.post(() -> stopSelf(startId));
        else sendLatest();
    }

    private void refreshShares() {
        if (shares.isEmpty() || generation > 0) return;
        try {
            var response = NativeApi.request("GET", "/api/live-location/active", cookie, null);
            if (response.status() == 401) { clearKeys(); stopIdle(); return; }
            if (response.status() != 200) return;
            JSONArray active = response.shares();
            var allowed = new java.util.HashSet<Long>();
            for (int i = 0; i < active.length(); i++) allowed.add(active.getJSONObject(i).getLong("messageId"));
            for (Long id : new java.util.ArrayList<>(shares.keySet())) if (!allowed.contains(id)) removeShare(id);
            stopIdle();
        } catch (Exception unavailable) { /* retain authorization until the next check */ }
    }

    private void sendLatest() {
        if (generation > 0 || shares.isEmpty()) return;
        removeExpired();
        stopIdle();
        if (shares.isEmpty() || latest == null) return;
        TrackingPolicy selected = policy;
        long now = SystemClock.elapsedRealtime();
        long age = now - TimeUnit.NANOSECONDS.toMillis(latest.getElapsedRealtimeNanos());
        if (age > selected.maximumFixAge || !latest.hasAccuracy() || latest.getAccuracy() > 3000) return;
        if (connectivity.getActiveNetwork() == null) return;
        boolean retry = false;
        for (Share share : new java.util.ArrayList<>(shares.values())) {
            if (generation > 0) return;
            Location previous = sent.get(share.id());
            if (previous != null && !selected.shouldSend(now, sentAt.get(share.id()), previous.distanceTo(latest),
                    latest.getAccuracy(), previous.getAccuracy())) continue;
            try {
                var response = NativeApi.request("PUT", share.path(), cookie, payload(share, latest));
                switch (response.status()) {
                    case 204 -> { sent.put(share.id(), latest); sentAt.put(share.id(), now); }
                    case 401 -> { clearKeys(); stopIdle(); return; }
                    case 403, 404 -> removeShare(share.id());
                    default -> retry = true;
                }
            } catch (Exception unavailable) { retry = true; }
        }
        if (retry && !retryQueued && !network.isShutdown()) {
            retryQueued = true;
            network.schedule(() -> { retryQueued = false; sendLatest(); }, RETRY_MS, TimeUnit.MILLISECONDS);
        }
        stopIdle();
    }

    private String payload(Share share, Location point) throws Exception {
        JSONObject coordinates = new JSONObject().put("lat", point.getLatitude()).put("lng", point.getLongitude());
        if (share.key() == null) return coordinates.toString();
        byte[] iv = new byte[12];
        random.nextBytes(iv);
        Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(Cipher.ENCRYPT_MODE, new SecretKeySpec(share.key(), "AES"), new GCMParameterSpec(128, iv));
        byte[] encrypted = cipher.doFinal(coordinates.toString().getBytes(StandardCharsets.UTF_8));
        return new JSONObject().put("nonce", Base64.encodeToString(iv, Base64.NO_WRAP))
            .put("ciphertext", "v2." + Base64.encodeToString(encrypted, Base64.NO_WRAP)).toString();
    }

    private void scheduleExpiry() {
        long next = Long.MAX_VALUE;
        for (Share share : shares.values()) if (share.expiresAt() > 0) next = Math.min(next, share.expiresAt());
        if (next == Long.MAX_VALUE) return;
        if (expiry != null) expiry.cancel(false);
        expiry = network.schedule(() -> { removeExpired(); stopIdle(); scheduleExpiry(); },
            Math.max(1, next - System.currentTimeMillis()), TimeUnit.MILLISECONDS);
    }
    private java.util.concurrent.ScheduledFuture<?> expiry;

    private void removeExpired() {
        long now = System.currentTimeMillis();
        for (Share share : new java.util.ArrayList<>(shares.values())) {
            if (share.expiresAt() > 0 && share.expiresAt() <= now) removeShare(share.id());
        }
    }

    private void removeShare(long id) {
        Share removed = shares.remove(id);
        if (removed != null && removed.key() != null) Arrays.fill(removed.key(), (byte) 0);
        sent.remove(id);
        sentAt.remove(id);
    }

    private void clearKeys() {
        for (Long id : new java.util.ArrayList<>(shares.keySet())) removeShare(id);
    }

    private void stopIdle() {
        if (shares.isEmpty()) {
            int start = lastStartId;
            main.post(() -> stopSelf(start));
        }
    }

    @Override public void onDestroy() {
        generation++;
        if (connectivityRegistered) connectivity.unregisterNetworkCallback(networkChange);
        unregisterReceiver(powerChange);
        if (location != null) location.removeUpdates(this);
        network.execute(this::clearKeys);
        network.setExecuteExistingDelayedTasksAfterShutdownPolicy(false);
        network.shutdown();
        super.onDestroy();
    }

    @Override public IBinder onBind(Intent intent) { return null; }
}
