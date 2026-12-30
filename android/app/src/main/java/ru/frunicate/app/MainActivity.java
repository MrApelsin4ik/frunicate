package ru.frunicate.app;

import android.Manifest;
import android.app.Activity;
import android.app.DownloadManager;
import android.content.ComponentName;
import android.content.Context;
import android.graphics.Bitmap;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.media.projection.MediaProjectionManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Environment;
import android.view.View;
import android.view.WindowInsets;
import android.webkit.CookieManager;
import android.webkit.GeolocationPermissions;
import android.webkit.PermissionRequest;
import android.webkit.URLUtil;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import androidx.webkit.JavaScriptReplyProxy;
import androidx.webkit.WebMessageCompat;
import androidx.webkit.WebViewCompat;
import androidx.webkit.WebViewFeature;
import com.google.firebase.FirebaseApp;
import com.google.firebase.messaging.FirebaseMessaging;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Collections;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import org.json.JSONObject;

public final class MainActivity extends Activity {
    private static final int GEO_PERMISSION = 31, MEDIA_PERMISSION = 32, NOTIFY_PERMISSION = 33, FILE_CHOOSER = 34;
    private static final int SCREEN_CONSENT = 36;
    private static final Uri ORIGIN = Uri.parse(NativeApi.ORIGIN);
    private static final ExecutorService PUSH_NETWORK = Executors.newSingleThreadExecutor();
    private WebView web;
    private StartupView startup;
    private boolean startupPending;
    private final Runnable startupTimeout = () -> {
        if (startupPending) startup.failed();
    };
    private DocumentSave documents;
    private AndroidUpdater updater;
    private PermissionRequest media;
    private ValueCallback<Uri[]> fileChooser;
    private GeolocationPermissions.Callback geo;
    private String geoOrigin;
    private Reply notifyReply;
    private ScreenConsent screenConsent;
    private record ScreenConsent(String room, String mode, String participant, String quality, String cookie, Reply reply) {}
    private boolean firebase;
    private boolean locationServiceStarted;
    static volatile boolean visible;

    @Override public void onCreate(Bundle savedState) {
        super.onCreate(savedState);
        Notifications.setup(this);
        documents = new DocumentSave(this);
        updater = new AndroidUpdater(this);
        firebase = configureFirebase();
        WebView.setWebContentsDebuggingEnabled(BuildConfig.DEBUG && "http".equals(ORIGIN.getScheme()));
        web = new WebView(this);
        web.setBackgroundColor(0xff141416);
        FrameLayout root = new FrameLayout(this);
        root.addView(web, new FrameLayout.LayoutParams(-1, -1));
        startup = new StartupView(this, () -> { showStartup(); web.reload(); });
        root.addView(startup, new FrameLayout.LayoutParams(-1, -1));
        setContentView(root);
        showStartup();
        if (Build.VERSION.SDK_INT >= 35) {
            root.setOnApplyWindowInsetsListener((view, insets) -> {
                var bars = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                var keyboard = insets.getInsets(WindowInsets.Type.ime());
                view.setPadding(bars.left, bars.top, bars.right, Math.max(bars.bottom, keyboard.bottom));
                return WindowInsets.CONSUMED;
            });
        }
        WebSettings settings = web.getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setDomStorageEnabled(true);
        settings.setGeolocationEnabled(true);
        settings.setMediaPlaybackRequiresUserGesture(false);
        settings.setAllowFileAccess(false);
        settings.setAllowContentAccess(false);
        settings.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        settings.setUserAgentString(settings.getUserAgentString() + " FrunicateAndroid/" + BuildConfig.VERSION_NAME
            + " FrunicateAndroidCode/" + NativeApi.VERSION_CODE);
        CookieManager.getInstance().setAcceptThirdPartyCookies(web, false);
        web.setWebViewClient(new WebViewClient() {
            @Override public void onPageStarted(WebView view, String url, Bitmap icon) {
                Uri target = Uri.parse(url);
                if (trusted(target) && "/".equals(target.getPath())) showStartup();
            }

            @Override public void onReceivedError(WebView view, WebResourceRequest request, WebResourceError error) {
                if (request.isForMainFrame() && startupPending) startup.failed();
            }

            @Override public void onReceivedHttpError(WebView view, WebResourceRequest request, WebResourceResponse error) {
                if (trusted(request.getUrl()) && error.getStatusCode() == 426
                    && error.getResponseHeaders() != null
                    && "1".equals(error.getResponseHeaders().entrySet().stream()
                        .filter(header -> NativeApi.UPDATE_REQUIRED_HEADER.equalsIgnoreCase(header.getKey()))
                        .map(java.util.Map.Entry::getValue).findFirst().orElse(null))) {
                    updater.requireUpdate();
                }
                if (request.isForMainFrame() && startupPending) startup.failed();
            }

            @Override public void onPageFinished(WebView view, String url) {
                // Standalone server pages (APK listing and similar) do not load the chat bridge.
                Uri target = Uri.parse(url);
                if (trusted(target) && !"/".equals(target.getPath()) && startupPending) finishStartup();
                if (trusted(target) && "/android".equals(target.getPath()) && "1".equals(target.getQueryParameter("required"))) {
                    updater.verifySupport();
                }
            }

            @Override public WebResourceResponse shouldInterceptRequest(WebView view, WebResourceRequest request) {
                Uri uri = request.getUrl();
                String prefix = "/__frunicate_android_cache/";
                String path = uri.getPath();
                if (request.isForMainFrame() || !"GET".equals(request.getMethod()) || !trusted(uri) || path == null || !path.startsWith(prefix)) return null;
                try { return MediaAutoDownload.intercept(MainActivity.this, sessionScope(sessionCookie()), path.substring(prefix.length())); }
                catch (Exception ignored) { return null; }
            }

            @Override public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
                Uri uri = request.getUrl();
                if (trusted(uri)) return false;
                if (request.isForMainFrame() && ("https".equals(uri.getScheme()) || "http".equals(uri.getScheme()))) {
                    try { startActivity(new Intent(Intent.ACTION_VIEW, uri)); }
                    catch (RuntimeException ignored) { }
                }
                return true;
            }
        });
        web.setWebChromeClient(new WebChromeClient() {
            @Override public void onGeolocationPermissionsShowPrompt(String origin, GeolocationPermissions.Callback callback) {
                if (!trusted(Uri.parse(origin))) { callback.invoke(origin, false, false); return; }
                if (hasLocation(MainActivity.this)) { callback.invoke(origin, true, false); return; }
                if (geo != null) geo.invoke(geoOrigin, false, false);
                geo = callback; geoOrigin = origin;
                requestPermissions(new String[]{Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION}, GEO_PERMISSION);
            }

            @Override public void onPermissionRequest(PermissionRequest request) {
                if (!trusted(request.getOrigin()) || !visible) { request.deny(); return; }
                if (media != null) { request.deny(); return; }
                ArrayList<String> needed = new ArrayList<>();
                for (String resource : request.getResources()) {
                    String permission = mediaPermission(resource);
                    if (permission != null && checkSelfPermission(permission) != PackageManager.PERMISSION_GRANTED) needed.add(permission);
                }
                if (needed.isEmpty()) grantMedia(request);
                else {
                    media = request;
                    requestPermissions(needed.toArray(new String[0]), MEDIA_PERMISSION);
                }
            }

            @Override public void onPermissionRequestCanceled(PermissionRequest request) {
                if (media == request) media = null;
            }

            @Override public boolean onShowFileChooser(WebView view, ValueCallback<Uri[]> callback, FileChooserParams params) {
                if (fileChooser != null) fileChooser.onReceiveValue(null);
                fileChooser = callback;
                try { startActivityForResult(params.createIntent(), FILE_CHOOSER); }
                catch (RuntimeException unavailable) { fileChooser.onReceiveValue(null); fileChooser = null; }
                return true;
            }
        });
        web.setDownloadListener(this::download);
        if (WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) {
            WebViewCompat.addWebMessageListener(web, "FrunicateAndroid", Collections.singleton(NativeApi.ORIGIN),
                (view, message, origin, mainFrame, reply) -> {
                    if (mainFrame && trusted(origin) && message.getType() == WebMessageCompat.TYPE_STRING) {
                        receive(message.getData(), reply);
                    }
                });
        }
        if (savedState == null || web.restoreState(savedState) == null) open(getIntent());
    }

    private void download(String url, String agent, String disposition, String mime, long size) {
        Uri target = Uri.parse(url);
        if (!trusted(target) || target.getPath() == null) return;
        if (target.getPath().matches("/android/frunicate-[1-9][0-9]{0,9}\\.apk")) {
            updater.check(true);
            return;
        }
        if (!target.getPath().startsWith("/api/")) return;
        try {
            DownloadManager.Request request = new DownloadManager.Request(target);
            String name = URLUtil.guessFileName(url, disposition, mime);
            request.setTitle(name).setMimeType(mime)
                .setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED)
                .setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, name);
            request.addRequestHeader(NativeApi.VERSION_HEADER, NativeApi.VERSION_CODE);
            String cookie = sessionCookie();
            if (cookie != null) request.addRequestHeader("Cookie", cookie);
            getSystemService(DownloadManager.class).enqueue(request);
        } catch (RuntimeException unavailable) {
            android.widget.Toast.makeText(this, "Не удалось скачать файл", android.widget.Toast.LENGTH_SHORT).show();
        }
    }

    private record Reply(int id, JavaScriptReplyProxy proxy) {
        void send(Object value) {
            try { proxy.postMessage(new JSONObject().put("id", id).put("value", value).toString()); }
            catch (Exception ignored) { }
        }
    }

    private void receive(String raw, JavaScriptReplyProxy proxy) {
        if (raw == null || raw.length() > 355_000) return;
        try {
            JSONObject request = new JSONObject(raw);
            Reply reply = new Reply(request.getInt("id"), proxy);
            switch (request.optString("action")) {
                case "screenStreamSupported" -> reply.send(true);
                case "screenStreamState" -> reply.send(screenStreamState(request));
                case "screenStreamStart" -> requestScreenConsent(request, reply);
                case "screenStreamStop" -> {
                    String room = request.optString("room"), mode = request.optString("mode");
                    if (screenConsent != null && room.equals(screenConsent.room()) && mode.equals(screenConsent.mode())) {
                        screenConsent.reply().send(false);
                        screenConsent = null;
                    }
                    ScreenStreamService.stop(this, room, mode);
                    reply.send(true);
                }
                case "audioInputs" -> reply.send(AudioRoutes.inputs(this));
                case "audioInput" -> reply.send(AudioRoutes.select(this, request.optString("id")));
                case "audioInputApply" -> { AudioRoutes.restore(this); reply.send(true); }
                case "appReady" -> { finishStartup(); reply.send(true); }
                case "chatCacheSession" -> reply.send(cacheSession());
                case "autoMediaSettings" -> reply.send(MediaAutoDownload.settings(this));
                case "autoMediaConfigure" -> reply.send(MediaAutoDownload.configure(this, request, cacheSession()));
                case "autoMediaContents" -> reply.send(MediaAutoDownload.contents(this, cacheSession()));
                case "autoMediaClear" -> { MediaAutoDownload.clear(this, cacheSession(), request); reply.send(true); }
                case "logoutLocal" -> clearLocalSession(reply);
                case "geoStatus" -> reply.send(hasLocation(this));
                case "geoSync" -> reply.send(syncLocation(request));
                case "geoClear" -> { stopLocation(); reply.send(true); }
                case "notificationsStatus" -> reply.send(getPreferences().getBoolean("pushEnabled", false) && notificationsAllowed());
                case "notificationsEnable" -> enableNotifications(reply);
                case "notificationsDisable" -> { disableNotifications(); reply.send(true); }
                case "notificationsTransport" -> reply.send(firebase && getPreferences().getBoolean("pushRegistered", false));
                case "notificationsSync" -> {
                    if (getPreferences().getBoolean("pushEnabled", false) && notificationsAllowed()) syncPush();
                    reply.send(true);
                }
                case "openChatInBrowser" -> reply.send(openChatInBrowser(request.optString("route")));
                case "checkUpdate" -> { updater.check(true); reply.send(true); }
                case "appVersion" -> reply.send(BuildConfig.VERSION_NAME);
                case "fileBegin" -> documents.pick(request.optString("name"), request.optString("mime"), reply::send);
                case "fileChunk" -> documents.chunk(request.optString("data"), reply::send);
                case "fileFinish" -> documents.finish(reply::send);
                case "notify" -> {
                    if (!visible && getPreferences().getBoolean("pushEnabled", false) && notificationsAllowed()
                            && !getPreferences().getBoolean("pushRegistered", false)) {
                        Notifications.alert(this, request.optString("kind"), request.optLong("chat"), request.optString("call"));
                    }
                    reply.send(true);
                }
                default -> reply.send(false);
            }
        } catch (Exception ignored) { /* bridge input is optional for browser features */ }
    }

    private boolean openChatInBrowser(String route) {
        if (!route.matches("#/chat/[A-Za-z0-9_/?=&.-]{1,160}")) return false;
        Uri uri = ORIGIN.buildUpon().path("/").encodedFragment(route.substring(1)).build();
        Intent browser = new Intent(Intent.ACTION_VIEW, uri).addCategory(Intent.CATEGORY_BROWSABLE);
        Intent chooser = Intent.createChooser(browser, "Открыть чат в браузере")
            .putExtra(Intent.EXTRA_EXCLUDE_COMPONENTS, new ComponentName[]{new ComponentName(this, MainActivity.class)});
        try {
            startActivity(chooser);
            return true;
        } catch (RuntimeException unavailable) {
            return false;
        }
    }

    private JSONObject screenStreamState(JSONObject request) throws Exception {
        var current = ScreenStreamService.state();
        String room = request.optString("room"), mode = request.optString("mode");
        boolean own = current.room().equals(room) && current.mode().equals(mode);
        boolean prompting = screenConsent != null && screenConsent.room().equals(room) && screenConsent.mode().equals(mode);
        return new JSONObject().put("pending", prompting || (own && current.pending()))
            .put("active", own && current.active()).put("error", own && !prompting ? current.error() : "");
    }

    private void requestScreenConsent(JSONObject request, Reply reply) {
        String room = request.optString("room"), mode = request.optString("mode");
        String participant = request.optString("participant");
        String cookie = sessionCookie();
        if (!visible || cookie == null || screenConsent != null || ScreenStreamService.state().running()
                || !room.matches("[A-Z0-9]{1,32}") || !("broadcast".equals(mode) ||
                    ("share".equals(mode) && participant.matches("[a-f0-9]{18}")))) {
            reply.send(false);
            return;
        }
        screenConsent = new ScreenConsent(room, mode, "share".equals(mode) ? participant : null,
            request.optString("quality"), cookie, reply);
        try {
            var manager = getSystemService(MediaProjectionManager.class);
            startActivityForResult(manager.createScreenCaptureIntent(), SCREEN_CONSENT);
        } catch (RuntimeException unavailable) {
            screenConsent = null;
            reply.send(false);
        }
    }

    private void showStartup() {
        startupPending = true;
        startup.loading();
        web.removeCallbacks(startupTimeout);
        web.postDelayed(startupTimeout, 20_000);
    }

    private void finishStartup() {
        startupPending = false;
        web.removeCallbacks(startupTimeout);
        startup.setVisibility(View.GONE);
    }

    private String cacheSession() throws Exception {
        String cookie = sessionCookie();
        if (cookie == null) return "";
        // A process killed immediately after sign-in still needs the same offline session.
        CookieManager.getInstance().flush();
        return sessionScope(cookie);
    }

    static String sessionScope(String cookie) throws Exception {
        if (cookie == null) return "";
        byte[] hash = MessageDigest.getInstance("SHA-256").digest(cookie.getBytes(StandardCharsets.UTF_8));
        StringBuilder hex = new StringBuilder(hash.length * 2);
        for (byte value : hash) {
            hex.append(Character.forDigit((value >>> 4) & 15, 16));
            hex.append(Character.forDigit(value & 15, 16));
        }
        return hex.toString();
    }

    private void clearLocalSession(Reply reply) {
        if (screenConsent != null) {
            screenConsent.reply().send(false);
            screenConsent = null;
        }
        ScreenStreamService.stop(this, null, null);
        stopLocation();
        MediaAutoDownload.logout(this);
        getPreferences().edit().putBoolean("pushRegistered", false).remove("locationPaused").apply();
        getSystemService(android.app.NotificationManager.class).cancelAll();
        CookieManager cookies = CookieManager.getInstance();
        cookies.setCookie(NativeApi.ORIGIN, "p2pcalls_session=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax"
            + ("https".equals(ORIGIN.getScheme()) ? "; Secure" : ""), ignored -> {
                cookies.flush();
                reply.send(true);
            });
    }

    private boolean syncLocation(JSONObject request) {
        var shares = request.optJSONArray("shares");
        if (shares == null || shares.length() == 0) { stopLocation(); return true; }
        String session = sessionCookie();
        if (!hasLocation(this) || session == null) return false;
        if (request.optBoolean("resume")) getPreferences().edit().putBoolean("locationPaused", false).apply();
        if (getPreferences().getBoolean("locationPaused", false)) return true;
        if (!visible) return locationServiceStarted;
        Intent service = new Intent(this, LiveLocationService.class).putExtra("shares", shares.toString())
            .putExtra("mode", request.optString("mode")).putExtra("cookie", session);
        try {
            startForegroundService(service);
            locationServiceStarted = true;
            return true;
        } catch (IllegalStateException | SecurityException denied) {
            return false;
        }
    }

    private void stopLocation() {
        stopService(new Intent(this, LiveLocationService.class));
        locationServiceStarted = false;
    }

    static boolean hasLocation(Context context) {
        return context.checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED
            || context.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED;
    }

    private boolean notificationsAllowed() {
        return getSystemService(android.app.NotificationManager.class).areNotificationsEnabled();
    }

    private void enableNotifications(Reply reply) {
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            if (notifyReply != null) { reply.send(false); return; }
            notifyReply = reply;
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, NOTIFY_PERMISSION);
            return;
        }
        completeNotificationPermission(reply);
    }

    private void completeNotificationPermission(Reply reply) {
        boolean enabled = notificationsAllowed();
        getPreferences().edit().putBoolean("pushEnabled", enabled).apply();
        if (enabled) syncPush();
        if (reply != null) reply.send(enabled);
    }

    private boolean configureFirebase() {
        return !BuildConfig.FirebaseAppId.isEmpty() && !FirebaseApp.getApps(this).isEmpty();
    }

    private void syncPush() {
        if (firebase && sessionCookie() != null) {
            FirebaseMessaging.getInstance().getToken().addOnSuccessListener(token -> registerPush(this, token));
        }
    }

    static void registerPush(Context context, String token) {
        String cookie = sessionCookie();
        var prefs = context.getSharedPreferences("android", MODE_PRIVATE);
        if (cookie == null || !prefs.getBoolean("pushEnabled", false)) return;
        PUSH_NETWORK.execute(() -> {
            if (!prefs.getBoolean("pushEnabled", false)) return;
            try {
                int code = NativeApi.request("PUT", "/api/me/android-push", cookie,
                    new JSONObject().put("token", token).toString()).status();
                prefs.edit().putBoolean("pushRegistered", code == 204).apply();
            } catch (Exception unavailable) { prefs.edit().putBoolean("pushRegistered", false).apply(); }
        });
    }

    private void disableNotifications() {
        getPreferences().edit().putBoolean("pushEnabled", false).putBoolean("pushRegistered", false).apply();
        String cookie = sessionCookie();
        if (cookie != null) PUSH_NETWORK.execute(() -> {
            try { NativeApi.request("DELETE", "/api/me/android-push", cookie, null); }
            catch (Exception unavailable) { }
        });
    }

    private android.content.SharedPreferences getPreferences() {
        return getSharedPreferences("android", MODE_PRIVATE);
    }

    static String sessionCookie() {
        String cookies = CookieManager.getInstance().getCookie(NativeApi.ORIGIN);
        if (cookies == null) return null;
        for (String value : cookies.split(";")) {
            String cookie = value.trim();
            if (cookie.matches("p2pcalls_session=[A-Fa-f0-9]{64}")) return cookie;
        }
        return null;
    }

    private static String mediaPermission(String resource) {
        return switch (resource) {
            case PermissionRequest.RESOURCE_AUDIO_CAPTURE -> Manifest.permission.RECORD_AUDIO;
            case PermissionRequest.RESOURCE_VIDEO_CAPTURE -> Manifest.permission.CAMERA;
            default -> null;
        };
    }

    private void grantMedia(PermissionRequest request) {
        ArrayList<String> allowed = new ArrayList<>();
        for (String resource : request.getResources()) {
            String permission = mediaPermission(resource);
            if (permission != null && checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED) allowed.add(resource);
        }
        if (allowed.isEmpty()) request.deny();
        else request.grant(allowed.toArray(new String[0]));
    }

    @Override public void onRequestPermissionsResult(int code, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(code, permissions, results);
        if (code == GEO_PERMISSION && geo != null) { geo.invoke(geoOrigin, hasLocation(this), false); geo = null; }
        if (code == MEDIA_PERMISSION && media != null) { grantMedia(media); media = null; }
        if (code == NOTIFY_PERMISSION) { completeNotificationPermission(notifyReply); notifyReply = null; }
    }

    @Override protected void onActivityResult(int code, int result, Intent data) {
        super.onActivityResult(code, result, data);
        if (code == SCREEN_CONSENT && screenConsent != null) {
            ScreenConsent pending = screenConsent;
            screenConsent = null;
            String cookie = sessionCookie();
            boolean started = result == RESULT_OK && data != null && pending.cookie().equals(cookie) &&
                ScreenStreamService.begin(this, pending.room(), pending.mode(), pending.participant(), pending.quality(), cookie, data);
            pending.reply().send(started);
        }
        if (code == DocumentSave.PICK_DOCUMENT) {
            documents.result(result == RESULT_OK && data != null ? data.getData() : null);
        }
        if (code == FILE_CHOOSER && fileChooser != null) {
            fileChooser.onReceiveValue(WebChromeClient.FileChooserParams.parseResult(result, data));
            fileChooser = null;
        }
    }

    @Override protected void onResume() {
        super.onResume();
        visible = true;
        web.onResume();
        updater.resumed();
        web.evaluateJavascript("window.dispatchEvent(new Event('frunicate-android-resume'))", null);
    }

    @Override protected void onPause() {
        visible = false;
        web.evaluateJavascript("window.dispatchEvent(new Event('frunicate-android-pause'))", null);
        CookieManager.getInstance().flush();
        web.onPause();
        super.onPause();
    }

    @Override protected void onSaveInstanceState(Bundle state) {
        web.saveState(state);
        super.onSaveInstanceState(state);
    }

    @Override protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        open(intent);
    }

    private void open(Intent intent) {
        Uri data = intent.getData();
        web.loadUrl(data != null && trusted(data) ? data.toString() : NativeApi.ORIGIN + "/#/chat");
    }

    private static boolean trusted(Uri uri) {
        return ORIGIN.getScheme().equals(uri.getScheme()) && ORIGIN.getHost().equals(uri.getHost())
            && port(uri) == port(ORIGIN) && uri.getUserInfo() == null;
    }

    private static int port(Uri uri) {
        return uri.getPort() == -1 ? ("https".equals(uri.getScheme()) ? 443 : 80) : uri.getPort();
    }

    @Override protected void onDestroy() {
        ScreenStreamService.stop(this, null, null);
        documents.destroy();
        updater.destroy();
        web.removeCallbacks(startupTimeout);
        web.destroy();
        super.onDestroy();
    }

    @Override public void onBackPressed() {
        String url = web.getUrl();
        if (url == null || !trusted(Uri.parse(url))) {
            navigateBack();
            return;
        }
        web.evaluateJavascript("window.dispatchEvent(new Event('frunicate-android-back', {cancelable: true}))",
            result -> { if (!isFinishing() && !isDestroyed() && !"false".equals(result)) navigateBack(); });
    }

    private void navigateBack() {
        if (web.canGoBack()) web.goBack();
        else super.onBackPressed();
    }
}
