package ru.frunicate.app;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.net.Uri;
import android.os.Build;
import android.provider.Settings;
import android.widget.Toast;
import androidx.core.content.FileProvider;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.net.HttpURLConnection;
import java.net.URL;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.HashSet;
import java.util.Locale;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import org.json.JSONObject;

final class AndroidUpdater {
    private static final long MAX_APK_SIZE = 150L * 1024 * 1024;
    private static final long AUTO_CHECK_INTERVAL = 24 * 60 * 60 * 1000L;
    private final Activity activity;
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private static final long SUPPORT_CHECK_INTERVAL = 60 * 1000L;
    private long lastSupportCheck = -SUPPORT_CHECK_INTERVAL;
    private boolean updateRequired;
    private boolean verifyOnNextCheck;
    private boolean busy;
    private AlertDialog updateDialog;
    private boolean waitingForPermission;
    private File readyToInstall;
    private Release available;

    private record Release(int code, String name, long size, String sha256) {
        String path() { return "/android/frunicate-" + code + ".apk"; }
    }

    AndroidUpdater(Activity activity) { this.activity = activity; }

    void resumed() {
        if (waitingForPermission) {
            waitingForPermission = false;
            if (activity.getPackageManager().canRequestPackageInstalls()) openInstaller();
            return;
        }
        if (readyToInstall != null) {
            openInstaller();
            return;
        }
        if (available != null) {
            offer(available);
            return;
        }
        check(false);
    }

    void requireUpdate() {
        if (updateRequired) return;
        updateRequired = true;
        if (updateDialog != null) {
            updateDialog.dismiss();
            updateDialog = null;
        }
        check(false);
    }

    void verifySupport() {
        verifyOnNextCheck = true;
        check(false);
    }

    void check(boolean manual) {
        if (busy) return;
        var prefs = activity.getSharedPreferences("android", Activity.MODE_PRIVATE);
        long now = android.os.SystemClock.elapsedRealtime();
        boolean checkSupport = verifyOnNextCheck || now - lastSupportCheck >= SUPPORT_CHECK_INTERVAL;
        boolean checkRelease = manual || updateRequired
            || System.currentTimeMillis() - prefs.getLong("lastUpdateCheck", 0) >= AUTO_CHECK_INTERVAL;
        if (!checkSupport && !checkRelease) return;
        if (checkSupport) {
            lastSupportCheck = now;
            verifyOnNextCheck = false;
        }
        busy = true;
        worker.execute(() -> {
            Boolean blocked = checkSupport ? checkBlocked() : null;
            try {
                boolean fetchRelease = checkRelease || Boolean.TRUE.equals(blocked);
                Release release = fetchRelease ? loadRelease() : null;
                activity.runOnUiThread(() -> {
                    if (activity.isDestroyed()) return;
                    busy = false;
                    applySupport(blocked);
                    if (fetchRelease) {
                        prefs.edit().putLong("lastUpdateCheck", System.currentTimeMillis()).apply();
                    }
                    if (release != null && release.code() > BuildConfig.VERSION_CODE) {
                        if (MainActivity.visible) offer(release);
                        else available = release;
                    } else if (manual) {
                        toast(release == null ? "Сборка пока недоступна" : "Установлена актуальная версия");
                    } else if (verifyOnNextCheck || (updateRequired && !fetchRelease)) {
                        check(false);
                    }
                });
            } catch (Exception failure) {
                activity.runOnUiThread(() -> {
                    busy = false;
                    applySupport(blocked);
                    if (manual || updateRequired) toast("Не удалось проверить обновления");
                });
            }
        });
    }

    private void applySupport(Boolean blocked) {
        if (blocked == null || blocked == updateRequired) return;
        updateRequired = blocked;
        if (updateDialog != null) {
            updateDialog.dismiss();
            updateDialog = null;
        }
    }

    private Boolean checkBlocked() {
        try {
            HttpURLConnection connection = connect("/android/status.json");
            try {
                int status = connection.getResponseCode();
                if (status == 204) return false;
                if (status == 426 && "1".equals(connection.getHeaderField(NativeApi.UPDATE_REQUIRED_HEADER))) return true;
                return null;
            } finally { connection.disconnect(); }
        } catch (IOException unavailable) { return null; }
    }

    private Release loadRelease() throws Exception {
        HttpURLConnection connection = connect("/android/latest.json");
        try {
            int status = connection.getResponseCode();
            if (status == 404) return null;
            if (status != 200) throw new IOException("Update manifest is unavailable");
            try (var input = connection.getInputStream()) {
                ByteArrayOutputStream bytes = new ByteArrayOutputStream();
                byte[] buffer = new byte[1024];
                int count;
                while ((count = input.read(buffer)) != -1) {
                    if (bytes.size() + count > 8192) throw new IOException("Manifest too large");
                    bytes.write(buffer, 0, count);
                }
                JSONObject json = new JSONObject(bytes.toString("UTF-8"));
                Release release = new Release(json.getInt("versionCode"), json.getString("versionName"),
                    json.getLong("size"), json.getString("sha256"));
                if (release.code() < 1 || !release.name().matches("[0-9][A-Za-z0-9._+\\-]{0,39}")
                    || release.size() < 1 || release.size() > MAX_APK_SIZE
                    || !release.sha256().matches("[a-f0-9]{64}") || !release.path().equals(json.getString("url"))) {
                    throw new IOException("Malformed update manifest");
                }
                return release;
            }
        } finally { connection.disconnect(); }
    }

    private void offer(Release release) {
        available = null;
        if (activity.isDestroyed() || activity.isFinishing() || updateDialog != null) return;
        String details = String.format(Locale.getDefault(), "Frunicate %s · %.1f МБ", release.name(), release.size() / 1048576.0);
        updateDialog = new AlertDialog.Builder(activity)
            .setTitle(updateRequired ? "Нужно обновить Frunicate" : "Доступно обновление")
            .setMessage(updateRequired ? "Эта версия приложения больше не поддерживается.\n" + details : details)
            .setNegativeButton("Позже", null)
            .setPositiveButton("Скачать", (dialog, which) -> download(release))
            .create();
        updateDialog.setOnDismissListener(dialog -> { if (updateDialog == dialog) updateDialog = null; });
        updateDialog.show();
    }

    private void download(Release release) {
        if (busy) return;
        busy = true;
        toast("Скачивание обновления…");
        worker.execute(() -> {
            try {
                File apk = fetch(release);
                activity.runOnUiThread(() -> {
                    if (activity.isDestroyed()) return;
                    busy = false;
                    readyToInstall = apk;
                    if (MainActivity.visible) openInstaller();
                });
            } catch (Exception failure) {
                activity.runOnUiThread(() -> { busy = false; toast("Не удалось скачать или проверить обновление"); });
            }
        });
    }

    private File fetch(Release release) throws Exception {
        File directory = new File(activity.getCacheDir(), "updates");
        if (!directory.isDirectory() && !directory.mkdirs()) throw new IOException("Update directory unavailable");
        File[] previous = directory.listFiles();
        if (previous != null) {
            for (File file : previous) if (file.isFile()) file.delete();
        }
        File partial = File.createTempFile("update-", ".apk", directory);
        HttpURLConnection connection = connect(release.path());
        boolean complete = false;
        try {
            if (connection.getResponseCode() != 200) throw new IOException("Update unavailable");
            MessageDigest digest = MessageDigest.getInstance("SHA-256");
            try (var input = connection.getInputStream(); var output = new FileOutputStream(partial)) {
                byte[] buffer = new byte[64 * 1024];
                long total = 0;
                int count;
                while ((count = input.read(buffer)) != -1) {
                    if (Thread.currentThread().isInterrupted()) throw new IOException("Update interrupted");
                    total += count;
                    if (total > release.size()) throw new IOException("Unexpected update size");
                    output.write(buffer, 0, count);
                    digest.update(buffer, 0, count);
                }
                if (total != release.size()) throw new IOException("Incomplete update");
            }
            if (!release.sha256().equals(hex(digest.digest())) || !matchesInstalledSignature(partial, release)) {
                throw new IOException("Update signature does not match");
            }
            complete = true;
            return partial;
        } finally {
            connection.disconnect();
            if (!complete) partial.delete();
        }
    }

    @SuppressWarnings("deprecation")
    private boolean matchesInstalledSignature(File file, Release release) throws PackageManager.NameNotFoundException {
        PackageManager pm = activity.getPackageManager();
        int flags = Build.VERSION.SDK_INT >= 28 ? PackageManager.GET_SIGNING_CERTIFICATES : PackageManager.GET_SIGNATURES;
        PackageInfo archive = pm.getPackageArchiveInfo(file.getPath(), flags);
        if (archive == null || !activity.getPackageName().equals(archive.packageName)) return false;
        long version = Build.VERSION.SDK_INT >= 28 ? archive.getLongVersionCode() : archive.versionCode;
        if (version != release.code() || version <= BuildConfig.VERSION_CODE) return false;
        PackageInfo installed = pm.getPackageInfo(activity.getPackageName(), flags);
        Signature[] expected = signatures(installed);
        Signature[] actual = signatures(archive);
        return expected != null && actual != null && expected.length > 0 &&
            new HashSet<>(Arrays.asList(expected)).equals(new HashSet<>(Arrays.asList(actual)));
    }

    @SuppressWarnings("deprecation")
    private static Signature[] signatures(PackageInfo info) {
        if (Build.VERSION.SDK_INT < 28) return info.signatures;
        return info.signingInfo == null ? null : info.signingInfo.getApkContentsSigners();
    }

    private void openInstaller() {
        if (readyToInstall == null || !readyToInstall.isFile() || activity.isFinishing() || activity.isDestroyed()) return;
        if (!activity.getPackageManager().canRequestPackageInstalls()) {
            new AlertDialog.Builder(activity).setTitle("Разрешить установку обновлений")
                .setMessage("Разрешите Frunicate устанавливать обновления в настройках Android.")
                .setNegativeButton("Позже", (dialog, which) -> readyToInstall = null)
                .setPositiveButton("Открыть настройки", (dialog, which) -> {
                    try {
                        waitingForPermission = true;
                        activity.startActivity(new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                            Uri.parse("package:" + activity.getPackageName())));
                    } catch (RuntimeException unavailable) {
                        waitingForPermission = false;
                        toast("Не удалось открыть настройки установки");
                    }
                }).show();
            return;
        }
        try {
            Uri uri = FileProvider.getUriForFile(activity, activity.getPackageName() + ".updates", readyToInstall);
            Intent intent = new Intent(Intent.ACTION_VIEW).setDataAndType(uri, "application/vnd.android.package-archive")
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            activity.startActivity(intent);
            readyToInstall = null;
        } catch (RuntimeException unavailable) { toast("Не удалось открыть установщик Android"); }
    }

    private static HttpURLConnection connect(String path) throws IOException {
        HttpURLConnection connection = (HttpURLConnection) new URL(NativeApi.ORIGIN + path).openConnection();
        connection.setInstanceFollowRedirects(false);
        connection.setUseCaches(false);
        connection.setRequestProperty(NativeApi.VERSION_HEADER, NativeApi.VERSION_CODE);
        connection.setConnectTimeout(8000);
        connection.setReadTimeout(20000);
        return connection;
    }

    private static String hex(byte[] bytes) {
        char[] output = new char[bytes.length * 2];
        char[] alphabet = "0123456789abcdef".toCharArray();
        for (int i = 0; i < bytes.length; i++) {
            output[2 * i] = alphabet[(bytes[i] & 0xff) >>> 4];
            output[2 * i + 1] = alphabet[bytes[i] & 0xf];
        }
        return new String(output);
    }

    void destroy() { worker.shutdownNow(); }

    private void toast(String message) {
        if (!activity.isDestroyed() && !activity.isFinishing()) Toast.makeText(activity, message, Toast.LENGTH_SHORT).show();
    }
}
