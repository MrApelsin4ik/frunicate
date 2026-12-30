package ru.frunicate.app;

import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import org.json.JSONArray;

final class NativeApi {
    static final String ORIGIN = BuildConfig.WEB_ORIGIN;
    static final String VERSION_HEADER = "X-Frunicate-Android-Version";
    static final String UPDATE_REQUIRED_HEADER = "X-Frunicate-Update-Required";
    static final String VERSION_CODE = Integer.toString(BuildConfig.VERSION_CODE);

    record Response(int status, JSONArray shares) {}

    static Response request(String method, String path, String cookie, String body) throws Exception {
        HttpURLConnection connection = (HttpURLConnection) new URL(ORIGIN + path).openConnection();
        try {
            connection.setInstanceFollowRedirects(false);
            connection.setRequestMethod(method);
            connection.setConnectTimeout(6000);
            connection.setReadTimeout(6000);
            connection.setRequestProperty(VERSION_HEADER, VERSION_CODE);
            connection.setRequestProperty("Cookie", cookie);
            if (body != null) {
                byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
                connection.setRequestProperty("Content-Type", "application/json");
                connection.setFixedLengthStreamingMode(bytes.length);
                connection.setDoOutput(true);
                try (var stream = connection.getOutputStream()) { stream.write(bytes); }
            }
            int status = connection.getResponseCode();
            if (status == 200 && path.equals("/api/live-location/active")) {
                try (var stream = connection.getInputStream()) {
                    var content = new java.io.ByteArrayOutputStream();
                    byte[] buffer = new byte[4096];
                    int count;
                    while ((count = stream.read(buffer)) != -1) {
                        if (content.size() + count > 256 * 1024) throw new IllegalStateException("Location response exceeds limit");
                        content.write(buffer, 0, count);
                    }
                    return new Response(status, new JSONArray(content.toString("UTF-8")));
                }
            }
            return new Response(status, null);
        } finally {
            connection.disconnect();
        }
    }
}
