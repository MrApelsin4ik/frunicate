// Account-wide audio and video preferences sync through /api/me/settings.
// Device identifiers belong to a browser, so keep them locally per account.
import { authStore } from './auth.svelte'
import { MAX_CAMERA_FPS, type CameraFrameRate, type CameraResolution } from '../media/camera'

// AF: where RNNoise applies -- 'all' (live calls/conferences AND recorded
// voice/video chat messages, the default), 'conference' (live calls only,
// matches the old behavior before recordings went through RNNoise at all),
// or 'chat' (recorded voice/video messages only, not live calls).
export type CameraFacing = 'user' | 'environment'

export type NoiseSuppressionScope = 'all' | 'conference' | 'chat'

export interface MediaSettings {
  micId?: string
  cameraId?: string
  cameraResolution: CameraResolution
  cameraFrameRate: CameraFrameRate
  rememberVideoNoteFacing: boolean
  videoNoteDefaultFacing: CameraFacing
  speakerId?: string
  rnnoiseEnabled: boolean
  noiseSuppressionScope: NoiseSuppressionScope
  forceRelay: boolean
  micGain: number
  micEnabledDefault: boolean
  peerVolumes: Record<string, number>
}

const DEFAULTS: MediaSettings = {
  cameraResolution: 1080,
  cameraFrameRate: MAX_CAMERA_FPS,
  rememberVideoNoteFacing: false,
  videoNoteDefaultFacing: 'user',
  rnnoiseEnabled: true,
  noiseSuppressionScope: 'all',
  forceRelay: false,
  micGain: 1,
  micEnabledDefault: true,
  peerVolumes: {},
}

export function rnnoiseAppliesTo(context: 'conference' | 'chat'): boolean {
  if (!mediaSettings.value.rnnoiseEnabled) return false
  const scope = mediaSettings.value.noiseSuppressionScope
  return scope === 'all' || scope === context
}

const LOCAL_KEY = 'p2pcalls:settings-cache'
const DEVICE_VALUES = ['micId', 'cameraId', 'speakerId'] as const
type DevicePreferences = Pick<MediaSettings, typeof DEVICE_VALUES[number]>

function deviceStorageKey() {
  return 'frunicate:media-devices:' + (authStore.user?.username ?? '')
}

function loadDevices(): DevicePreferences {
  try { return JSON.parse(localStorage.getItem(deviceStorageKey()) ?? '{}') as DevicePreferences }
  catch { return {} }
}

function saveDevices(settings: MediaSettings) {
  try {
    const { micId, cameraId, speakerId } = settings
    localStorage.setItem(deviceStorageKey(), JSON.stringify({ micId, cameraId, speakerId }))
  } catch { /* browser storage is optional */ }
}


function loadCache(): MediaSettings {
  try {
    const raw = localStorage.getItem(LOCAL_KEY)
    if (raw) return { ...DEFAULTS, ...JSON.parse(raw) }
  } catch {
    // localStorage unavailable (private browsing etc.) -- fall back to defaults
  }
  return { ...DEFAULTS }
}

function saveCache(value: MediaSettings) {
  try {
    localStorage.setItem(LOCAL_KEY, JSON.stringify(value))
  } catch {
    // best-effort cache only
  }
}

class MediaSettingsStore {
  value = $state<MediaSettings>(loadCache())

  /** Called once the account's settings have loaded, to replace the local cache. */
  applyFromAccount(raw: Record<string, unknown>) {
    const devices = loadDevices()
    this.value = { ...DEFAULTS, ...raw, micId: devices.micId, cameraId: devices.cameraId, speakerId: devices.speakerId }
    saveCache(this.value)
  }

  async update(patch: Partial<MediaSettings>) {
    this.value = { ...this.value, ...patch }
    saveCache(this.value)
    if (DEVICE_VALUES.some(key => key in patch)) saveDevices(this.value)
    if (!Object.keys(DEFAULTS).some(key => key in patch)) return
    await this.pushToAccount()
  }

  /**
   * Sliders fire on every pointer move. Writing each step to the account would
   * mean dozens of requests per drag, so the local value (and therefore the
   * audio) changes immediately while the sync is coalesced.
   */
  private syncTimer: ReturnType<typeof setTimeout> | undefined

  private scheduleSync() {
    if (this.syncTimer) clearTimeout(this.syncTimer)
    this.syncTimer = setTimeout(() => {
      this.syncTimer = undefined
      void this.pushToAccount()
    }, 400)
  }

  private async pushToAccount() {
    const media = Object.fromEntries(
      Object.keys(DEFAULTS).map((key) => [key, this.value[key as keyof MediaSettings]]),
    )
    await authStore.updateSettings({ ...authStore.user?.settings, ...media })
  }

  setPeerVolume(username: string, volume: number) {
    this.value = { ...this.value, peerVolumes: { ...this.value.peerVolumes, [username]: volume } }
    saveCache(this.value)
    this.scheduleSync()
  }

  setMicGain(gain: number) {
    this.value = { ...this.value, micGain: gain }
    saveCache(this.value)
    this.scheduleSync()
  }

  volumeFor(username: string): number {
    return this.value.peerVolumes[username] ?? 1
  }
}

export const mediaSettings = new MediaSettingsStore()
