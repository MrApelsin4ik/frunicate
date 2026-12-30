package ru.frunicate.app;

import java.io.ByteArrayOutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONArray;
import org.json.JSONObject;
import org.webrtc.PeerConnection;

final class ScreenStreamHttp {
    record Session(String path, String sdp, String token) {}

    private final String room;
    private final String participant;
    private final String cookie;

    ScreenStreamHttp(String room, String participant, String cookie) {
        this.room = room;
        this.participant = participant;
        this.cookie = cookie;
    }

    List<PeerConnection.IceServer> iceServers() throws Exception {
        var response = request("GET", "/api/ice?room=" + room, null, null);
        var values = new JSONObject(response.body()).getJSONArray("iceServers");
        List<PeerConnection.IceServer> result = new ArrayList<>();
        for (int i = 0; i < values.length(); i++) {
            var value = values.getJSONObject(i);
            List<String> urls = new ArrayList<>();
            if (value.opt("urls") instanceof JSONArray list) {
                for (int j = 0; j < list.length(); j++) urls.add(list.getString(j));
            } else if (value.opt("urls") instanceof String url) {
                urls.add(url);
            }
            if (!urls.isEmpty()) result.add(PeerConnection.IceServer.builder(urls)
                .setUsername(value.optString("username")).setPassword(value.optString("credential")).createIceServer());
        }
        return result;
    }

    Session publish(String sdp) throws Exception {
        String path;
        String token = null;
        if (participant == null) {
            path = "/whip/" + room;
            var key = new JSONObject(request("POST", "/api/conferences/" + room + "/broadcast/key", null, null).body());
            token = key.getString("key");
            if (!path.equals(key.optString("path")) || !token.matches("[a-f0-9]{64}")) {
                throw new IllegalStateException("Сервер вернул неверный ключ трансляции");
            }
        } else {
            path = "/api/conferences/" + room + "/media/" + participant + "/screen";
        }
        var response = request("POST", path, token, sdp);
        String address = response.location();
        if (address == null || !address.startsWith(path + "/") ||
                !address.substring(path.length() + 1).matches("[a-f0-9]{32}")) {
            throw new IllegalStateException("Сервер не вернул адрес медиасессии");
        }
        return new Session(address, response.body(), token);
    }

    void stop(Session session) {
        try { request("DELETE", session.path(), session.token(), null); }
        catch (Exception unavailable) { /* The peer or conference departure also closes the server session. */ }
    }

    private record Response(String location, String body) {}

    private Response request(String verb, String path, String token, String sdp) throws Exception {
        HttpURLConnection connection = (HttpURLConnection) new URL(NativeApi.ORIGIN + path).openConnection();
        try {
            connection.setInstanceFollowRedirects(false);
            connection.setConnectTimeout(6000);
            connection.setReadTimeout(8500);
            connection.setRequestMethod(verb);
            connection.setRequestProperty(NativeApi.VERSION_HEADER, NativeApi.VERSION_CODE);
            if (token != null) connection.setRequestProperty("Authorization", "Bearer " + token);
            else connection.setRequestProperty("Cookie", cookie);
            if (sdp != null) {
                byte[] payload = sdp.getBytes(StandardCharsets.UTF_8);
                connection.setRequestProperty("Content-Type", "application/sdp");
                connection.setFixedLengthStreamingMode(payload.length);
                connection.setDoOutput(true);
                try (var stream = connection.getOutputStream()) { stream.write(payload); }
            }
            int status = connection.getResponseCode();
            if (status == 204) return new Response(null, "");
            boolean success = status == 200 || status == 201;
            String body = "";
            try (var input = success ? connection.getInputStream() : connection.getErrorStream()) {
                if (input != null) {
                    var buffer = new byte[4096];
                    var output = new ByteArrayOutputStream();
                    int count;
                    while ((count = input.read(buffer)) != -1) {
                        if (output.size() + count > 128 * 1024) throw new IllegalStateException("Ответ сервера слишком велик");
                        output.write(buffer, 0, count);
                    }
                    body = output.toString("UTF-8");
                }
            }
            if (!success) {
                String message = "Не удалось подключить захват экрана";
                try { message = new JSONObject(body).optString("error", message); }
                catch (Exception ignored) { }
                throw new IllegalStateException(message);
            }
            return new Response(connection.getHeaderField("Location"), body);
        } finally {
            connection.disconnect();
        }
    }
}
