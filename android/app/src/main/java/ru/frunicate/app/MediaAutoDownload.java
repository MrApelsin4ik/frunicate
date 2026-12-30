package ru.frunicate.app;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.app.job.JobService;
import android.content.ComponentName;
import android.content.Context;
import android.content.SharedPreferences;
import android.net.ConnectivityManager;
import android.net.NetworkCapabilities;
import android.webkit.WebResourceResponse;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.concurrent.TimeUnit;
import org.json.JSONArray;
import org.json.JSONObject;

public final class MediaAutoDownload extends JobService {
    private static final long MIB = 1024L * 1024;
    private static final long RETENTION = TimeUnit.DAYS.toMillis(7);
    private static final int PERIODIC_JOB = 102, ON_DEMAND_JOB = 103;
    private static final Object DISK = new Object();
    private static long revision;
    private static boolean downloading;
    private volatile JobParameters running;

    private static SharedPreferences prefs(Context context) {
        return context.getSharedPreferences("auto-media", MODE_PRIVATE);
    }

    private static File directory(Context context, String scope) {
        return new File(new File(context.getFilesDir(), "auto-media"), scope);
    }

    private static String chatKinds(String kinds) {
        return java.util.Arrays.stream(kinds.split(","))
            .filter(kind -> kind.matches("photo|video|audio|document|sticker"))
            .distinct().collect(java.util.stream.Collectors.joining(","));
    }

    static JSONObject settings(Context context) {
        SharedPreferences stored = prefs(context);
        JSONObject result = new JSONObject();
        try {
            String kinds = chatKinds(stored.getString("kinds", "photo,video,audio"));
            result.put("enabled", stored.getBoolean("enabled", false) && !kinds.isEmpty());
            result.put("wifi", stored.getBoolean("wifi", true));
            result.put("mobile", stored.getBoolean("mobile", false));
            result.put("roaming", stored.getBoolean("roaming", false));
            result.put("kinds", kinds);
            result.put("maxMiB", Math.min(64, stored.getInt("maxMiB", 16)));
        } catch (org.json.JSONException ignored) {}
        return result;
    }

    static boolean configure(Context context, JSONObject request, String scope) {
        if (scope == null || scope.isEmpty()) return false;
        int maxMiB = request.optInt("maxMiB", 16);
        int limit = request.optInt("limitMiB", 512);
        String kinds = chatKinds(request.optString("kinds", "photo,video,audio"));
        if (maxMiB < 1 || maxMiB > 64 || limit < 0 || limit > 32768 ||
                (request.optBoolean("enabled") && kinds.isEmpty())) return false;
        SharedPreferences stored = prefs(context);
        boolean scopeChanged = !scope.equals(stored.getString("scope", ""));
        synchronized (DISK) {
            revision++;
            stored.edit().putString("scope", scope)
                .putBoolean("enabled", request.optBoolean("enabled"))
                .putBoolean("wifi", request.optBoolean("wifi", true))
                .putBoolean("mobile", request.optBoolean("mobile"))
                .putBoolean("roaming", request.optBoolean("roaming"))
                .putString("kinds", kinds).putInt("maxMiB", maxMiB).putInt("limitMiB", limit).apply();
            if (scopeChanged) purgeOtherSessions(context, scope);
            trim(directory(context, scope), budget(stored));
        }
        schedule(context);
        return true;
    }

    private static long budget(SharedPreferences stored) {
        int limit = stored.getInt("limitMiB", 512);
        return limit == 0 ? Long.MAX_VALUE : limit * MIB / 2;
    }

    static void schedule(Context context) {
        SharedPreferences stored = prefs(context);
        JobScheduler scheduler = context.getSystemService(JobScheduler.class);
        if (!stored.getBoolean("enabled", false)) {
            scheduler.cancel(PERIODIC_JOB);
            scheduler.cancel(ON_DEMAND_JOB);
            return;
        }
        int network = stored.getBoolean("mobile", false) || stored.getBoolean("roaming", false)
            ? JobInfo.NETWORK_TYPE_ANY : JobInfo.NETWORK_TYPE_UNMETERED;
        ComponentName service = new ComponentName(context, MediaAutoDownload.class);
        JobInfo periodic = scheduler.getPendingJob(PERIODIC_JOB);
        if (periodic == null || periodic.getNetworkType() != network) {
            scheduler.schedule(new JobInfo.Builder(PERIODIC_JOB, service)
                .setRequiredNetworkType(network).setRequiresBatteryNotLow(true).setRequiresStorageNotLow(true)
                .setPeriodic(TimeUnit.MINUTES.toMillis(15)).setPersisted(true).build());
        }
        if (scheduler.getPendingJob(ON_DEMAND_JOB) == null) {
            scheduler.schedule(new JobInfo.Builder(ON_DEMAND_JOB, service)
                .setRequiredNetworkType(network).setRequiresBatteryNotLow(true).setRequiresStorageNotLow(true)
                .setBackoffCriteria(TimeUnit.SECONDS.toMillis(30), JobInfo.BACKOFF_POLICY_EXPONENTIAL).build());
        }
    }

    static void logout(Context context) {
        context.getSystemService(JobScheduler.class).cancel(PERIODIC_JOB);
        context.getSystemService(JobScheduler.class).cancel(ON_DEMAND_JOB);
        synchronized (DISK) {
            revision++;
            prefs(context).edit().clear().apply();
            purgeOtherSessions(context, "");
        }
    }

    @Override public boolean onStartJob(JobParameters params) {
        synchronized (DISK) {
            if (downloading) return false;
            downloading = true;
        }
        running = params;
        new Thread(() -> {
            boolean retry = false;
            try { retry = download(params); }
            catch (Exception failure) { retry = true; }
            finally {
                synchronized (DISK) { downloading = false; }
                if (running == params) {
                    running = null;
                    jobFinished(params, retry);
                }
            }
        }, "frunicate-auto-download").start();
        return true;
    }

    @Override public boolean onStopJob(JobParameters params) {
        if (running == params) running = null;
        return true;
    }

    private boolean networkAllowed(JobParameters params, SharedPreferences stored) {
        ConnectivityManager manager = getSystemService(ConnectivityManager.class);
        NetworkCapabilities capabilities = manager.getNetworkCapabilities(jobNetwork(params));
        if (capabilities == null) return false;
        if (capabilities.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)) {
            return stored.getBoolean((android.os.Build.VERSION.SDK_INT >= 28 ? capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_ROAMING) : !manager.isActiveNetworkMetered() || !isRoaming())
                ? "mobile" : "roaming", false);
        }
        return stored.getBoolean("wifi", true) && capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED)
            && (capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                || capabilities.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET));
    }

    @SuppressWarnings("deprecation")
    private boolean isRoaming() {
        var info = getSystemService(ConnectivityManager.class).getActiveNetworkInfo();
        return info == null || info.isRoaming();
    }

    private android.net.Network jobNetwork(JobParameters params) {
        return android.os.Build.VERSION.SDK_INT >= 28 ? params.getNetwork()
            : getSystemService(ConnectivityManager.class).getActiveNetwork();
    }

    private boolean download(JobParameters params) throws Exception {
        SharedPreferences stored = prefs(this);
        if (!stored.getBoolean("enabled", false) || !networkAllowed(params, stored)) return false;
        String cookie = MainActivity.sessionCookie();
        if (cookie == null) return false;
        String scope = MainActivity.sessionScope(cookie);
        long generation;
        synchronized (DISK) {
            if (!scope.equals(stored.getString("scope", ""))) return false;
            generation = revision;
        }
        String kinds = chatKinds(stored.getString("kinds", "photo,video,audio"));
        if (kinds.isEmpty()) return false;
        JSONArray catalogue = requestCatalogue(params, "/api/android-media", cookie);
        if (catalogue == null) return false;
        String allowed = "," + kinds + ",";

        File dir = directory(this, scope);
        int fetched = 0;
        long transferred = 0;
        boolean retry = false;
        for (int i = 0; i < catalogue.length() && running == params; i++) {
            JSONObject item = catalogue.getJSONObject(i);
            long bytes = item.getLong("bytes");
            long max = Math.min(Math.min(64, stored.getInt("maxMiB", 16)) * MIB, budget(stored));
            String kind = item.getString("kind");
            if (bytes <= 0 || bytes > max || !allowed.contains("," + kind + ",")) continue;
            long id = item.optLong("id"), chatId = item.optLong("chatId");
            if (id <= 0 || chatId <= 0) continue;
            String key = chatId + "-" + id;

            synchronized (DISK) {
                if (generation != revision) return false;
                if (new File(dir, key + ".skip").isFile() || new File(dir, key + ".json").isFile()) continue;
                if (fetched >= 12 || transferred >= 72 * MIB) { retry = true; break; }
                trim(dir, budget(stored));
                long used = entries(dir).stream().mapToLong(entry -> entry.bytes).sum();
                if (bytes > budget(stored) - used) continue;
                if (!dir.isDirectory() && !dir.mkdirs()) return true;
            }
            if (!networkAllowed(params, stored)) return false;
            if (dir.getUsableSpace() < bytes + 32 * MIB) return true;
            fetched++;
            transferred += bytes;
            File part = new File(dir, key + ".part");
            HttpURLConnection file = connection(params, "/api/chat/attachments/" + id, cookie);
            try {
                int status = file.getResponseCode();
                if (status != 200) {
                    if (status == 401 || status == 426) return false;
                    retry |= status == 429 || status >= 500;
                    continue;
                }
                try (InputStream input = file.getInputStream(); FileOutputStream output = new FileOutputStream(part)) {
                    byte[] buffer = new byte[64 * 1024];
                    long received = 0;
                    int count;
                    while ((count = input.read(buffer)) != -1) {
                        received += count;
                        if (received > bytes || running != params) break;
                        output.write(buffer, 0, count);
                    }
                    if (received != bytes || running != params) { retry = true; continue; }
                }
                synchronized (DISK) {
                    if (generation != revision || !cookie.equals(MainActivity.sessionCookie())) return false;
                    Files.move(part.toPath(), new File(dir, key + ".bin").toPath(), StandardCopyOption.REPLACE_EXISTING);
                    try {
                        Files.write(new File(dir, key + ".json").toPath(), item.toString().getBytes(StandardCharsets.UTF_8));
                    } catch (Exception error) {
                        new File(dir, key + ".bin").delete();
                        throw error;
                    }
                }
            } catch (java.io.IOException error) {
                retry = true;
            } finally { file.disconnect(); part.delete(); }
        }
        return retry;
    }

    private JSONArray requestCatalogue(JobParameters params, String path, String cookie) throws Exception {
        byte[] content = requestBytes(params, path, cookie);
        return content == null ? null : new JSONArray(new String(content, StandardCharsets.UTF_8));
    }

    private byte[] requestBytes(JobParameters params, String path, String cookie) throws Exception {
        HttpURLConnection request = connection(params, path, cookie);
        try {
            int status = request.getResponseCode();
            if (status == 429 || status >= 500) throw new java.io.IOException("Media request failed");
            if (status != 200) return null;
            try (InputStream input = request.getInputStream()) {
                var bytes = new java.io.ByteArrayOutputStream();
                byte[] buffer = new byte[4096];
                int count;
                while ((count = input.read(buffer)) != -1) {
                    if (bytes.size() + count > 512 * 1024) return null;
                    bytes.write(buffer, 0, count);
                }
                return bytes.toByteArray();
            }
        } finally { request.disconnect(); }
    }

    private HttpURLConnection connection(JobParameters params, String path, String cookie) throws Exception {
        URL url = new URL(NativeApi.ORIGIN + path);
        android.net.Network network = jobNetwork(params);
        if (network == null) throw new java.io.IOException("No matching network");
        HttpURLConnection result = (HttpURLConnection) network.openConnection(url);
        result.setInstanceFollowRedirects(false);
        result.setConnectTimeout(8000);
        result.setReadTimeout(12000);
        result.setRequestProperty("Cookie", cookie);
        result.setRequestProperty(NativeApi.VERSION_HEADER, NativeApi.VERSION_CODE);
        return result;
    }

    private record Entry(File meta, File payload, long bytes) {}

    private static ArrayList<Entry> entries(File dir) {
        ArrayList<Entry> result = new ArrayList<>();
        File[] files = dir.listFiles((folder, name) -> name.matches("[1-9][0-9]{0,18}-[1-9][0-9]{0,18}\\.json"));
        if (files == null) return result;
        for (File meta : files) {
            File payload = new File(dir, meta.getName().replace(".json", ".bin"));
            if (payload.isFile()) result.add(new Entry(meta, payload, payload.length()));
            else meta.delete();
        }
        return result;
    }

    private static void trim(File dir, long budget) {
        File[] legacy = dir.listFiles((folder, name) -> name.startsWith("r-") || name.endsWith(".metadata"));
        if (legacy != null) for (File file : legacy) file.delete();
        ArrayList<Entry> files = entries(dir);
        files.sort(Comparator.comparingLong((Entry entry) -> entry.meta.lastModified()).reversed());
        long cutoff = System.currentTimeMillis() - RETENTION;
        long total = 0;
        for (Entry entry : files) {
            if (entry.meta.lastModified() < cutoff || entry.bytes > budget - total) {
                entry.payload.delete();
                entry.meta.delete();
            } else total += entry.bytes;
        }
        File[] stale = dir.listFiles((folder, name) -> name.endsWith(".part") || name.endsWith(".skip"));
        if (stale != null) for (File file : stale) if (file.lastModified() < cutoff) file.delete();
    }

    private static void purgeOtherSessions(Context context, String keep) {
        File[] directories = new File(context.getFilesDir(), "auto-media").listFiles();
        if (directories == null) return;
        for (File dir : directories) {
            if (dir.getName().equals(keep)) continue;
            File[] files = dir.listFiles();
            if (files != null) for (File file : files) file.delete();
            dir.delete();
        }
    }

    static JSONArray contents(Context context, String scope) {
        JSONArray result = new JSONArray();
        synchronized (DISK) {
            if (scope.isEmpty()) return result;
            File dir = directory(context, scope);
            trim(dir, budget(prefs(context)));
            for (Entry entry : entries(dir)) {
                try { result.put(new JSONObject(new String(Files.readAllBytes(entry.meta.toPath()), StandardCharsets.UTF_8))); }
                catch (Exception ignored) {}
            }
        }
        return result;
    }

    static void clear(Context context, String scope, JSONObject request) {
        synchronized (DISK) {
            if (scope.isEmpty()) return;
            revision++;
            File dir = directory(context, scope);
            JSONArray files = request.optJSONArray("files");
            JSONArray chats = request.optJSONArray("chats");
            for (Entry entry : entries(dir)) {
                String key = entry.meta.getName().replace(".json", "");
                long chatId = Long.parseLong(key.split("-")[0]);
                boolean clear = request.optBoolean("all") || contains(chats, chatId) || contains(files, key.replace('-', ':'));
                if (!clear) continue;
                try { new File(dir, key + ".skip").createNewFile(); } catch (Exception ignored) {}
                entry.payload.delete();
                entry.meta.delete();
            }
        }
    }

    private static boolean contains(JSONArray array, Object value) {
        if (array == null) return false;
        for (int i = 0; i < array.length(); i++) if (value.toString().equals(array.optString(i))) return true;
        return false;
    }

    static WebResourceResponse intercept(Context context, String scope, String key) {
        synchronized (DISK) {
            var headers = java.util.Collections.singletonMap("Cache-Control", "no-store");
            if (!scope.isEmpty() && key.matches("[1-9][0-9]{0,18}-[1-9][0-9]{0,18}")) {
                File dir = directory(context, scope);
                File meta = new File(dir, key + ".json");
                if (meta.lastModified() >= System.currentTimeMillis() - RETENTION) {
                    try {
                        JSONObject item = new JSONObject(new String(Files.readAllBytes(meta.toPath()), StandardCharsets.UTF_8));
                        String mime = item.optString("mime");
                        if (!mime.matches("(?:image|video|audio)/[a-zA-Z0-9.+-]{1,40}")) mime = "application/octet-stream";
                        return new WebResourceResponse(mime, null, 200, "OK", headers, new FileInputStream(new File(dir, key + ".bin")));
                    } catch (Exception ignored) {}
                }
            }
            return new WebResourceResponse("application/octet-stream", null, 404, "Not Found",
                headers, new java.io.ByteArrayInputStream(new byte[0]));
        }
    }
}
