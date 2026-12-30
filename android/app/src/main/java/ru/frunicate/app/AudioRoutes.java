package ru.frunicate.app;

import android.content.Context;
import android.content.SharedPreferences;
import android.media.AudioDeviceInfo;
import android.media.AudioManager;
import android.os.Build;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Microphone routing for the WebView.
 *
 * <p>WebView cannot pick an audio input device: {@code enumerateDevices()} on
 * Android reports a single default input, because the OS decides which
 * microphone is used. That is why a Bluetooth headset's microphone never showed
 * up in the conference settings. The choice is therefore made here with
 * {@link AudioManager} and applied to the communication route, which is what
 * WebRTC capture uses.
 */
final class AudioRoutes {
    static final String PREFS = "audioRoute";
    static final String KEY_INPUT = "inputId";

    /** "default", "builtin", "bluetooth", "wired", "usb" or a raw device id. */
    static final String DEFAULT_ID = "default";

    private AudioRoutes() {}

    static JSONArray inputs(Context context) {
        var manager = (AudioManager) context.getSystemService(Context.AUDIO_SERVICE);
        var list = new JSONArray();
        if (manager == null) return list;
        String selected = selectedId(context);

        // API 31+ exposes the devices actually available to the communication
        // route; older versions can only offer the built-in/Bluetooth choice,
        // which is exactly the case this feature exists for.
        if (Build.VERSION.SDK_INT >= 31) {
            AudioDeviceInfo[] devices;
            try {
                devices = manager.getDevices(AudioManager.GET_DEVICES_INPUTS);
            } catch (SecurityException denied) {
                devices = new AudioDeviceInfo[0];
            }
            for (var device : devices) {
                String id = idFor(device.getType());
                if (id == null || contains(list, id)) continue;
                list.put(entry(id, labelFor(device), id.equals(selected)));
            }
        } else {
            list.put(entry("builtin", "Телефон", "builtin".equals(selected) || DEFAULT_ID.equals(selected)));
            if (manager.isBluetoothScoAvailableOffCall() || hasBluetoothInput(manager)) {
                list.put(entry("bluetooth", "Bluetooth-гарнитура", "bluetooth".equals(selected)));
            }
            if (hasWiredInput(manager)) {
                list.put(entry("wired", "Проводная гарнитура", "wired".equals(selected)));
            }
        }
        if (list.length() == 0) {
            list.put(entry(DEFAULT_ID, "Как в системе", true));
        }
        return list;
    }

    /** Applies and remembers the choice. Returns whether the route was accepted. */
    static boolean select(Context context, String id) {
        if (id == null || id.isEmpty()) id = DEFAULT_ID;
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString(KEY_INPUT, id).apply();
        return apply(context, id);
    }

    /** Re-applies the remembered choice, e.g. when a call starts. */
    static void restore(Context context) {
        apply(context, selectedId(context));
    }

    static String selectedId(Context context) {
        return context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(KEY_INPUT, DEFAULT_ID);
    }

    private static boolean apply(Context context, String id) {
        var manager = (AudioManager) context.getSystemService(Context.AUDIO_SERVICE);
        if (manager == null) return false;
        try {
            if (Build.VERSION.SDK_INT >= 31) {
                if (DEFAULT_ID.equals(id)) {
                    manager.clearCommunicationDevice();
                    return true;
                }
                AudioDeviceInfo[] devices = manager.getDevices(AudioManager.GET_DEVICES_INPUTS);
                for (var device : devices) {
                    if (id.equals(idFor(device.getType()))) {
                        return manager.setCommunicationDevice(device);
                    }
                }
                manager.clearCommunicationDevice();
                return false;
            }
            // Pre-31: only SCO routing exists, and only for Bluetooth.
            if ("bluetooth".equals(id)) {
                manager.startBluetoothSco();
                manager.setBluetoothScoOn(true);
            } else {
                manager.stopBluetoothSco();
                manager.setBluetoothScoOn(false);
                manager.setSpeakerphoneOn(false);
            }
            return true;
        } catch (SecurityException denied) {
            return false;
        }
    }

    private static String idFor(int type) {
        return switch (type) {
            case AudioDeviceInfo.TYPE_BUILTIN_MIC -> "builtin";
            case AudioDeviceInfo.TYPE_BLUETOOTH_SCO, 32 /* TYPE_BLE_HEADSET */ -> "bluetooth";
            case AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_USB_HEADSET -> "wired";
            case AudioDeviceInfo.TYPE_USB_DEVICE -> "usb";
            default -> null;
        };
    }

    private static String labelFor(AudioDeviceInfo device) {
        CharSequence name = device.getProductName();
        String id = idFor(device.getType());
        String base = switch (id == null ? "" : id) {
            case "builtin" -> "Микрофон телефона";
            case "bluetooth" -> "Bluetooth-гарнитура";
            case "wired" -> "Проводная гарнитура";
            case "usb" -> "USB-микрофон";
            default -> "Микрофон";
        };
        return name == null || name.length() == 0 ? base : base + " (" + name + ")";
    }

    private static boolean contains(JSONArray list, String id) {
        for (int i = 0; i < list.length(); i++) {
            if (id.equals(list.optJSONObject(i) != null ? list.optJSONObject(i).optString("id") : null)) return true;
        }
        return false;
    }

    private static JSONObject entry(String id, String label, boolean selected) {
        var item = new JSONObject();
        try {
            item.put("id", id).put("label", label).put("selected", selected);
        } catch (JSONException ignored) {
            // put() on a fresh object does not fail in practice.
        }
        return item;
    }

    private static boolean hasBluetoothInput(AudioManager manager) {
        return anyOf(manager, AudioDeviceInfo.TYPE_BLUETOOTH_SCO, 32 /* TYPE_BLE_HEADSET */);
    }

    private static boolean hasWiredInput(AudioManager manager) {
        return anyOf(manager, AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_USB_HEADSET, AudioDeviceInfo.TYPE_USB_DEVICE);
    }

    private static boolean anyOf(AudioManager manager, int... types) {
        try {
            for (var device : manager.getDevices(AudioManager.GET_DEVICES_INPUTS)) {
                for (int type : types) {
                    if (device.getType() == type) return true;
                }
            }
        } catch (SecurityException ignored) {
            return false;
        }
        return false;
    }
}
