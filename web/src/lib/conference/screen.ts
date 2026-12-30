export const SCREEN_SHARE = { width: 1280, height: 720, fps: 15, bitrate: 1_200_000 }

// Order matters: the broadcast modal keeps the selected profile only when it
// is still affordable, otherwise it falls back to the best one that fits.
export const BROADCAST_QUALITIES = {
  '720p30': { width: 1280, height: 720, fps: 30, bitrate: 2_500_000, label: '720p · 30 кадр/с' },
  '1080p30': { width: 1920, height: 1080, fps: 30, bitrate: 5_000_000, label: '1080p · 30 кадр/с' },
  '1080p60': { width: 1920, height: 1080, fps: 60, bitrate: 7_500_000, label: '1080p · 60 кадр/с' },
  '1440p30': { width: 2560, height: 1440, fps: 30, bitrate: 10_000_000, label: '1440p · 30 кадр/с' },
  '1440p60': { width: 2560, height: 1440, fps: 60, bitrate: 14_000_000, label: '1440p · 60 кадр/с' },
  '2160p30': { width: 3840, height: 2160, fps: 30, bitrate: 20_000_000, label: '4K · 30 кадр/с' },
  '2160p60': { width: 3840, height: 2160, fps: 60, bitrate: 32_000_000, label: '4K · 60 кадр/с' },
} as const
export type BroadcastQuality = keyof typeof BROADCAST_QUALITIES

// The egress cap is shared by every server-mediated stream (publications plus
// their viewers), so a profile only "fits" while the whole budget is free.
export function broadcastFits(profile: BroadcastQuality, budgetMbps: number): boolean {
  return BROADCAST_QUALITIES[profile].bitrate / 1_000_000 <= budgetMbps
}

export function bestBroadcastQuality(budgetMbps: number): BroadcastQuality {
  const affordable = (Object.keys(BROADCAST_QUALITIES) as BroadcastQuality[])
    .filter(profile => broadcastFits(profile, budgetMbps))
  return affordable.length ? affordable[affordable.length - 1] : '720p30'
}

// How many concurrent streams of this profile the configured budget covers.
export function broadcastCapacity(profile: BroadcastQuality, budgetMbps: number): number {
  const per = BROADCAST_QUALITIES[profile].bitrate / 1_000_000
  return per > 0 ? Math.floor(budgetMbps / per) : 0
}
type ScreenProfile = typeof SCREEN_SHARE

export interface BroadcastAudioOptions {
  /** 'system' = tab/desktop audio, 'microphone' = a mic device, 'both' = mix.
   * The conference microphone travels as its own track, so picking
   * 'microphone' here is an explicit choice, not a default. */
  mode: 'system' | 'microphone' | 'both'
  deviceId?: string
  gain?: number
  rnnoise?: boolean
}

/**
 * Build the audio tracks for a broadcast. System audio only exists inside a
 * getDisplayMedia stream and only on some platforms (Chrome on Windows), so
 * it is taken from `display` when present instead of being requested again.
 *
 * The microphone is NOT opened here: it goes through the shared
 * LocalAudioPipeline so its gain/noise-suppression stay editable while the
 * broadcast is already running (see LocalBroadcast).
 */
export function broadcastSystemAudio(
  display: MediaStream | undefined,
  mode: BroadcastAudioOptions['mode'],
): MediaStreamTrack | undefined {
  if (mode !== 'system' && mode !== 'both') return undefined
  return display?.getAudioTracks()[0]
}

export async function captureScreen(
  profile: ScreenProfile,
  withAudio: boolean,
  options: { excludeOwnWindow?: boolean } = {},
) {
  const { width, height, fps } = profile
  const constraints: DisplayMediaStreamOptions = {
    video: { width: { ideal: width, max: width }, height: { ideal: height, max: height }, frameRate: { ideal: fps, max: fps } },
    audio: withAudio,
  }
  // selfBrowserSurface tells the browser to leave the current tab out of the
  // picker, so a user who forgets cannot broadcast Frunicate watching itself.
  // It is Chrome-only; elsewhere the option is ignored.
  if (options.excludeOwnWindow) {
    (constraints as DisplayMediaStreamOptions & { selfBrowserSurface?: string }).selfBrowserSurface = 'exclude'
  }
  const stream = await navigator.mediaDevices.getDisplayMedia(constraints)
  const track = stream.getVideoTracks()[0]
  if (!track) {
    stream.getTracks().forEach(item => item.stop())
    throw new Error('Источник экрана недоступен')
  }
  track.contentHint = fps > 30 ? 'motion' : 'detail'
  return stream
}

export function limitScreenSender(sender: RTCRtpSender) {
  const params = sender.getParameters()
  if (!params.encodings?.length) return
  for (const encoding of params.encodings) {
    encoding.maxBitrate = SCREEN_SHARE.bitrate
    encoding.maxFramerate = SCREEN_SHARE.fps
  }
  void sender.setParameters(params).catch(() => {})
}
