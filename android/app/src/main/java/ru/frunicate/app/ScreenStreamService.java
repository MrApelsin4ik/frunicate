package ru.frunicate.app;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.content.res.Configuration;
import android.media.projection.MediaProjection;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.util.DisplayMetrics;
import android.view.WindowManager;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import org.webrtc.DataChannel;
import org.webrtc.DefaultVideoDecoderFactory;
import org.webrtc.DefaultVideoEncoderFactory;
import org.webrtc.EglBase;
import org.webrtc.IceCandidate;
import org.webrtc.MediaConstraints;
import org.webrtc.MediaStream;
import org.webrtc.PeerConnection;
import org.webrtc.PeerConnectionFactory;
import org.webrtc.RtpParameters;
import org.webrtc.RtpTransceiver;
import org.webrtc.ScreenCapturerAndroid;
import org.webrtc.SdpObserver;
import org.webrtc.SessionDescription;
import org.webrtc.SurfaceTextureHelper;
import org.webrtc.VideoSource;
import org.webrtc.VideoTrack;
import org.webrtc.VideoFrame;

public final class ScreenStreamService extends Service {
    private static final String CHANNEL = "screen_stream";
    private static final String STOP = "ru.frunicate.app.STOP_SCREEN_STREAM";
    private static final int NOTIFICATION = 204;
    private static volatile State state = new State(0, "", "", false, false, "");

    record State(long id, String room, String mode, boolean pending, boolean active, String error) {
        boolean running() { return pending || active; }
    }
    private record Profile(int wide, int narrow, int fps, int bitrate) {}

    private final Handler main = new Handler(Looper.getMainLooper());
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private final CompletableFuture<Void> gathered = new CompletableFuture<>();
    private final Runnable watchdog = () -> finish("Не удалось установить медиасоединение");
    private final Runnable refreshFrame = this::refreshBroadcastFrame;
    private volatile boolean stopping;
    private volatile ScreenCapturerAndroid capturer;
    private volatile long lastFrameAt;
    private PeerConnectionFactory factory;
    private PeerConnection peer;
    private EglBase egl;
    private SurfaceTextureHelper textures;
    private VideoSource video;
    private VideoTrack track;
    private Profile profile;
    private ScreenStreamHttp http;
    private ScreenStreamHttp.Session session;
    private boolean initialized;
    private boolean capturing;
    private int width;
    private int height;
    private long id;
    private String room;
    private String mode;
    private String failure;
    private boolean finishing;

    static State state() { return state; }

    static boolean begin(Context context, String room, String mode, String participant, String quality, String cookie, Intent consent) {
        if (state.running()) return false;
        long id = state.id() + 1;
        state = new State(id, room, mode, true, false, "");
        Intent service = new Intent(context, ScreenStreamService.class).putExtra("room", room)
            .putExtra("mode", mode).putExtra("participant", participant).putExtra("quality", quality)
            .putExtra("cookie", cookie).putExtra("consent", consent).putExtra("id", id);
        try {
            context.startForegroundService(service);
            return true;
        } catch (RuntimeException unavailable) {
            state = new State(id, room, mode, false, false, "Не удалось запустить захват экрана");
            return false;
        }
    }

    static void stop(Context context, String room, String mode) {
        State current = state;
        if (!current.running() || (room != null && (!room.equals(current.room()) || !mode.equals(current.mode())))) return;
        state = new State(current.id(), current.room(), current.mode(), false, false, "");
        context.stopService(new Intent(context, ScreenStreamService.class));
    }

    @Override public IBinder onBind(Intent intent) { return null; }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent == null || STOP.equals(intent.getAction())) {
            stopSelf();
            return START_NOT_STICKY;
        }
        if (room != null) return START_NOT_STICKY;
        id = intent.getLongExtra("id", 0);
        room = intent.getStringExtra("room");
        mode = intent.getStringExtra("mode");
        Intent consent = Build.VERSION.SDK_INT >= 33 ? intent.getParcelableExtra("consent", Intent.class) : intent.getParcelableExtra("consent");
        if (room == null || consent == null || id != state.id() || !state.running()) {
            stopSelf();
            return START_NOT_STICKY;
        }
        profile = profile(mode, intent.getStringExtra("quality"));
        http = new ScreenStreamHttp(room, intent.getStringExtra("participant"), intent.getStringExtra("cookie"));
        try {
            Notification notification = notification();
            if (Build.VERSION.SDK_INT >= 29) startForeground(NOTIFICATION, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION);
            else startForeground(NOTIFICATION, notification);
            main.postDelayed(watchdog, 25_000);
            worker.execute(() -> run(consent));
        } catch (RuntimeException unavailable) {
            finish("Android не разрешил захват экрана");
        }
        return START_NOT_STICKY;
    }

    private static Profile profile(String mode, String quality) {
        // The share profile is chosen by the user in the conference now, so it
        // arrives as "<height>p<fps>" (e.g. "1080p30"). Anything unexpected
        // falls back to the old 720p15 default rather than trusting the string.
        if ("share".equals(mode)) return shareProfile(quality);
        return switch (quality == null ? "" : quality) {
            case "720p30" -> new Profile(1280, 720, 30, 2_500_000);
            case "1080p60" -> new Profile(1920, 1080, 60, 7_500_000);
            default -> new Profile(1920, 1080, 30, 5_000_000);
        };
    }

    /**
     * Parses "<height>p<fps>" for the P2P screen share. Height must be one of
     * the offered presets so the bitrate stays sane, and the frame rate is
     * clamped to 5..60.
     */
    private static Profile shareProfile(String quality) {
        Profile fallback = new Profile(1280, 720, 15, 1_200_000);
        if (quality == null) return fallback;
        var match = java.util.regex.Pattern.compile("^(360|480|720|1080|1440|2160)p([0-9]{1,2})$").matcher(quality);
        if (!match.matches()) return fallback;
        int height = Integer.parseInt(match.group(1));
        int fps = Math.max(5, Math.min(60, Integer.parseInt(match.group(2))));
        int wide = Math.round(height * 16f / 9f / 2) * 2;
        // Roughly 0.12 bit per pixel per frame keeps the stream usable without
        // exceeding what a phone can encode at these sizes.
        long bitrate = Math.max(1_200_000L, Math.min(7_500_000L,
            (long) wide * height * fps / 8 / 4));
        return new Profile(wide, height, fps, (int) bitrate);
    }

    private void run(Intent consent) {
        try {
            List<PeerConnection.IceServer> ice = http.iceServers();
            if (stopping) return;
            PeerConnectionFactory.initialize(PeerConnectionFactory.InitializationOptions.builder(getApplicationContext()).createInitializationOptions());
            egl = EglBase.create();
            factory = PeerConnectionFactory.builder()
                .setVideoEncoderFactory(new DefaultVideoEncoderFactory(egl.getEglBaseContext(), true, false))
                .setVideoDecoderFactory(new DefaultVideoDecoderFactory(egl.getEglBaseContext()))
                .createPeerConnectionFactory();

            var configuration = new PeerConnection.RTCConfiguration(ice);
            configuration.sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN;
            configuration.bundlePolicy = PeerConnection.BundlePolicy.MAXBUNDLE;
            peer = factory.createPeerConnection(configuration, new Observer());
            if (peer == null) throw new IllegalStateException("Не удалось создать медиасоединение");

            video = factory.createVideoSource(true);
            track = factory.createVideoTrack("screen", video);
            var encoding = new RtpParameters.Encoding(null, true, 1.0);
            encoding.maxBitrateBps = profile.bitrate();
            encoding.maxFramerate = profile.fps();
            if (peer.addTransceiver(track, new RtpTransceiver.RtpTransceiverInit(
                    RtpTransceiver.RtpTransceiverDirection.SEND_ONLY, Collections.singletonList("screen"), Collections.singletonList(encoding))) == null) {
                throw new IllegalStateException("Не удалось подготовить дорожку экрана");
            }

            var offer = new SDP();
            peer.createOffer(offer, new MediaConstraints());
            var local = new SDP();
            peer.setLocalDescription(local, offer.created.get(5, TimeUnit.SECONDS));
            local.set.get(5, TimeUnit.SECONDS);
            try { gathered.get(2300, TimeUnit.MILLISECONDS); }
            catch (java.util.concurrent.TimeoutException gathering) { /* Offer includes the candidates available so far. */ }
            if (stopping) return;
            session = http.publish(peer.getLocalDescription().description);
            if (stopping) return;
            var remote = new SDP();
            peer.setRemoteDescription(remote, new SessionDescription(SessionDescription.Type.ANSWER, session.sdp()));
            remote.set.get(5, TimeUnit.SECONDS);
            if (stopping) return;

            textures = SurfaceTextureHelper.create("Frunicate screen", egl.getEglBaseContext());
            if (textures == null) throw new IllegalStateException("Не удалось подготовить изображение экрана");
            capturer = new ScreenCapturerAndroid(consent, new MediaProjection.Callback() {
                @Override public void onStop() { main.post(() -> finish(null)); }
                @Override public void onCapturedContentResize(int sourceWidth, int sourceHeight) {
                    resizeAsync(sourceWidth, sourceHeight);
                }
            }) {
                @Override public void onFrame(VideoFrame frame) {
                    long now = System.nanoTime();
                    lastFrameAt = now;
                    super.onFrame(new VideoFrame(frame.getBuffer(), frame.getRotation(), now));
                }
            };
            capturer.initialize(textures, this, video.getCapturerObserver());
            initialized = true;
            int[] display = dimensions();
            resize(display[0], display[1]);
            if (stopping) return;
            capturing = true;
            capturer.startCapture(width, height, profile.fps());
            if (stopping) stopProjection();
            else if ("broadcast".equals(mode)) main.postDelayed(refreshFrame, 1000);
        } catch (Exception | LinkageError unavailable) {
            String message = unavailable instanceof IllegalStateException && unavailable.getMessage() != null
                ? unavailable.getMessage() : "Не удалось передать изображение экрана";
            main.post(() -> finish(message));
        }
    }

    private void refreshBroadcastFrame() {
        if (stopping || finishing) return;
        // Android can stop delivering frames while the display is still.
        // Keep recording and late viewers supplied with an up-to-date frame.
        if (lastFrameAt != 0 && System.nanoTime() - lastFrameAt >= 900_000_000L) {
            textures.forceFrame();
        }
        main.postDelayed(refreshFrame, 1000);
    }

    private int[] dimensions() {
        WindowManager window = getSystemService(WindowManager.class);
        if (Build.VERSION.SDK_INT >= 30) {
            var bounds = window.getMaximumWindowMetrics().getBounds();
            return new int[]{bounds.width(), bounds.height()};
        }
        DisplayMetrics metrics = new DisplayMetrics();
        window.getDefaultDisplay().getRealMetrics(metrics);
        return new int[]{metrics.widthPixels, metrics.heightPixels};
    }

    private void resizeAsync(int sourceWidth, int sourceHeight) {
        main.post(() -> {
            if (!stopping && !worker.isShutdown()) worker.execute(() -> {
                if (!stopping && capturing) resize(sourceWidth, sourceHeight);
            });
        });
    }

    private void resize(int sourceWidth, int sourceHeight) {
        if (sourceWidth <= 0 || sourceHeight <= 0) return;
        double scale = Math.min(1, Math.min((double) profile.wide() / Math.max(sourceWidth, sourceHeight),
            (double) profile.narrow() / Math.min(sourceWidth, sourceHeight)));
        int newWidth = Math.max(2, ((int) (sourceWidth * scale)) & ~1);
        int newHeight = Math.max(2, ((int) (sourceHeight * scale)) & ~1);
        if (newWidth == width && newHeight == height) return;
        width = newWidth;
        height = newHeight;
        video.adaptOutputFormat(width, height, profile.fps());
        if (capturing) capturer.changeCaptureFormat(width, height, profile.fps());
    }

    @Override public void onConfigurationChanged(Configuration configuration) {
        super.onConfigurationChanged(configuration);
        if (Build.VERSION.SDK_INT < 34) {
            int[] display = dimensions();
            resizeAsync(display[0], display[1]);
        }
    }

    private Notification notification() {
        NotificationManager manager = getSystemService(NotificationManager.class);
        var channel = new NotificationChannel(CHANNEL, "Захват экрана", NotificationManager.IMPORTANCE_LOW);
        channel.setShowBadge(false);
        manager.createNotificationChannel(channel);
        var stop = new Intent(this, ScreenStreamService.class).setAction(STOP);
        var action = PendingIntent.getService(this, NOTIFICATION, stop, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        return new Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.notification_icon)
            .setContentTitle("broadcast".equals(mode) ? "Frunicate транслирует экран" : "Frunicate показывает экран")
            .setContentText("Экран доступен участникам конференции")
            .setOngoing(true).setVisibility(Notification.VISIBILITY_PRIVATE)
            .addAction(new Notification.Action.Builder(null, "Остановить", action).build()).build();
    }

    private void finish(String error) {
        if (stopping || finishing) return;
        finishing = true;
        failure = error;
        stopSelf();
    }

    private void stopProjection() {
        ScreenCapturerAndroid capture = capturer;
        MediaProjection projection = capture == null ? null : capture.getMediaProjection();
        if (projection != null) {
            try { projection.stop(); }
            catch (RuntimeException unavailable) {
                android.util.Log.w("ScreenStream", "Could not stop the projection", unavailable);
            }
        }
    }

    @Override public void onDestroy() {
        stopping = true;
        main.removeCallbacksAndMessages(null);
        stopProjection();
        State current = state;
        if (current.id() == id && current.running()) {
            state = new State(id, current.room(), current.mode(), false, false, failure == null ? "" : failure);
        }
        worker.execute(() -> {
            try {
                if (capturing) capturer.stopCapture();
                if (initialized) capturer.dispose();
                if (peer != null) peer.dispose();
                if (track != null) track.dispose();
                if (video != null) video.dispose();
                if (textures != null) textures.dispose();
                if (factory != null) factory.dispose();
                if (egl != null) egl.release();
            } finally {
                if (session != null) http.stop(session);
            }
        });
        worker.shutdown();
        super.onDestroy();
    }

    private static final class SDP implements SdpObserver {
        final CompletableFuture<SessionDescription> created = new CompletableFuture<>();
        final CompletableFuture<Void> set = new CompletableFuture<>();

        @Override public void onCreateSuccess(SessionDescription description) { created.complete(description); }
        @Override public void onSetSuccess() { set.complete(null); }
        @Override public void onCreateFailure(String reason) { created.completeExceptionally(new IllegalStateException(reason)); }
        @Override public void onSetFailure(String reason) { set.completeExceptionally(new IllegalStateException(reason)); }
    }

    private final class Observer implements PeerConnection.Observer {
        @Override public void onConnectionChange(PeerConnection.PeerConnectionState next) {
            main.post(() -> {
                if (stopping || finishing || id != state.id() || !state.running()) return;
                switch (next) {
                    case CONNECTED -> {
                        main.removeCallbacks(watchdog);
                        state = new State(id, room, mode, false, true, "");
                    }
                    case FAILED -> finish("Медиасоединение прервалось");
                    case DISCONNECTED -> main.postDelayed(() -> {
                        if (!stopping && peer != null && peer.connectionState() == PeerConnection.PeerConnectionState.DISCONNECTED) {
                            finish("Медиасоединение прервалось");
                        }
                    }, 8000);
                }
            });
        }

        @Override public void onIceGatheringChange(PeerConnection.IceGatheringState next) {
            if (next == PeerConnection.IceGatheringState.COMPLETE) gathered.complete(null);
        }

        @Override public void onSignalingChange(PeerConnection.SignalingState next) {}
        @Override public void onIceConnectionChange(PeerConnection.IceConnectionState next) {}
        @Override public void onIceConnectionReceivingChange(boolean receiving) {}
        @Override public void onIceCandidate(IceCandidate candidate) {}
        @Override public void onIceCandidatesRemoved(IceCandidate[] candidates) {}
        @Override public void onAddStream(MediaStream incoming) {}
        @Override public void onRemoveStream(MediaStream incoming) {}
        @Override public void onDataChannel(DataChannel channel) {}
        @Override public void onRenegotiationNeeded() {}
    }
}
