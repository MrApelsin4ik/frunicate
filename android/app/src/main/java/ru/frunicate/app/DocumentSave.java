package ru.frunicate.app;

import android.app.Activity;
import android.content.Intent;
import android.net.Uri;
import android.util.Base64;
import java.io.OutputStream;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.function.Consumer;

final class DocumentSave {
    static final int PICK_DOCUMENT = 35;
    private final Activity activity;
    private final ExecutorService disk = Executors.newSingleThreadExecutor();
    private Consumer<Boolean> pending;
    private OutputStream stream;

    DocumentSave(Activity activity) {
        this.activity = activity;
    }

    void pick(String filename, String type, Consumer<Boolean> reply) {
        if (pending != null || filename.trim().isEmpty() || filename.length() > 220 || filename.contains("/") || filename.contains("\\")) {
            reply.accept(false);
            return;
        }
        pending = reply;
        Intent intent = new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE);
        intent.setType(type.matches("[a-zA-Z0-9.+_-]+/[a-zA-Z0-9.+_-]+") ? type : "application/octet-stream");
        intent.putExtra(Intent.EXTRA_TITLE, filename);
        try { activity.startActivityForResult(intent, PICK_DOCUMENT); }
        catch (RuntimeException unavailable) { pending = null; reply.accept(false); }
    }

    void result(Uri uri) {
        Consumer<Boolean> reply = pending;
        pending = null;
        if (reply == null) return;
        disk.execute(() -> {
            closeStream();
            if (uri != null) {
                try { stream = activity.getContentResolver().openOutputStream(uri, "wt"); }
                catch (Exception unavailable) { }
            }
            send(reply, stream != null);
        });
    }

    void chunk(String base64, Consumer<Boolean> reply) {
        if (base64.length() > 352_000) { reply.accept(false); return; }
        disk.execute(() -> {
            if (stream == null) { send(reply, false); return; }
            try {
                stream.write(Base64.decode(base64, Base64.NO_WRAP));
                send(reply, true);
            } catch (Exception unavailable) {
                closeStream();
                send(reply, false);
            }
        });
    }

    void finish(Consumer<Boolean> reply) {
        disk.execute(() -> send(reply, closeStream()));
    }

    void destroy() {
        disk.execute(this::closeStream);
        disk.shutdown();
    }

    private boolean closeStream() {
        if (stream == null) return false;
        OutputStream output = stream;
        stream = null;
        try { output.close(); return true; }
        catch (Exception unavailable) { return false; }
    }

    private void send(Consumer<Boolean> reply, boolean success) {
        activity.runOnUiThread(() -> reply.accept(success));
    }
}
