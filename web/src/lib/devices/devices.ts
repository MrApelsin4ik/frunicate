export interface DeviceOption {
  deviceId: string
  label: string
}

export interface DeviceLists {
  cameras: DeviceOption[]
  microphones: DeviceOption[]
  speakers: DeviceOption[]
}

// Device labels are only populated once permission has been granted at
// least once; callers should request getUserMedia before relying on labels.
export async function listDevices(): Promise<DeviceLists> {
  const devices = await navigator.mediaDevices.enumerateDevices()
  const byKind = (kind: MediaDeviceKind, fallbackLabel: string): DeviceOption[] =>
    devices
      .filter((d) => d.kind === kind)
      .map((d, i) => ({ deviceId: d.deviceId, label: d.label || `${fallbackLabel} ${i + 1}` }))

  return {
    cameras: byKind('videoinput', 'Камера'),
    microphones: byKind('audioinput', 'Микрофон'),
    speakers: byKind('audiooutput', 'Динамики'),
  }
}

export const supportsSinkId = typeof HTMLMediaElement !== 'undefined' && 'setSinkId' in HTMLMediaElement.prototype

export async function applySinkId(el: HTMLMediaElement, deviceId: string): Promise<void> {
  if (!supportsSinkId || !deviceId) return
  try {
    await el.setSinkId(deviceId)
  } catch (err) {
    // The saved device can go stale at any time (unplugged, switched
    // headphones, deviceId changed) -- this used to be an unhandled
    // rejection on every single remote participant's <audio> element,
    // every time this effect re-ran, with the browser's actual sink
    // fallback behavior on failure left entirely up to chance. Falling
    // back to the system default explicitly means one bad saved device id
    // can't silently break hearing anyone.
    console.warn('[audio] setSinkId failed, falling back to default output device', deviceId, err)
    try {
      await el.setSinkId('')
    } catch {
      // if even the default fails, there's nothing more we can do here
    }
  }
}
