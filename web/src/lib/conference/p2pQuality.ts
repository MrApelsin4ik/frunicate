/**
 * Quality ceiling and bandwidth hints for peer-to-peer broadcasting.
 *
 * Two independent limits apply, and they must not be confused:
 *
 *  - the conference policy: an owner-run conference may disallow P2P
 *    broadcasting entirely or cap resolution/fps for everyone; an equal
 *    conference has no ceiling at all;
 *  - the measured link: a hint about what the other participants can actually
 *    receive. It never restricts the choice -- the broadcaster decides, which
 *    is exactly what was asked for.
 */

export interface P2PCeiling {
  allowed: boolean
  maxHeight: number
  maxFps: number
}

export interface QualityOption {
  height: number
  fps: number
  /** Steady-state bitrate this option needs, in bits per second. */
  bitrate: number
}

/** Candidate options, ordered from cheapest to heaviest. */
export const P2P_QUALITY_OPTIONS: QualityOption[] = [
  { height: 360, fps: 15, bitrate: 500_000 },
  { height: 480, fps: 15, bitrate: 800_000 },
  { height: 720, fps: 15, bitrate: 1_200_000 },
  { height: 720, fps: 30, bitrate: 2_500_000 },
  { height: 1080, fps: 30, bitrate: 5_000_000 },
  { height: 1080, fps: 60, bitrate: 7_500_000 },
  { height: 1440, fps: 30, bitrate: 10_000_000 },
  { height: 2160, fps: 30, bitrate: 20_000_000 },
  { height: 2160, fps: 60, bitrate: 32_000_000 },
]

/**
 * Options a participant may pick. The policy ceiling filters first (hard rule);
 * the measured bitrate only marks options as "probably too heavy" so the UI can
 * warn without removing them.
 */
export function allowedQualityOptions(ceiling: P2PCeiling): QualityOption[] {
  if (!ceiling.allowed) return []
  return P2P_QUALITY_OPTIONS.filter(
    option => option.height <= ceiling.maxHeight && option.fps <= ceiling.maxFps,
  )
}

/** Whether the measured link can carry this option comfortably (>= 70% headroom). */
export function fitsBandwidth(option: QualityOption, availableBitrate: number): boolean {
  if (availableBitrate <= 0) return true // unknown, do not scare the user
  return option.bitrate <= availableBitrate * 0.7
}

/** The heaviest option that still fits the measured link, or the lightest one. */
export function suggestedOption(ceiling: P2PCeiling, availableBitrate: number): QualityOption | undefined {
  const allowed = allowedQualityOptions(ceiling)
  if (!allowed.length) return undefined
  const fitting = allowed.filter(option => fitsBandwidth(option, availableBitrate))
  return fitting.length ? fitting[fitting.length - 1] : allowed[0]
}

export function formatBitrate(bits: number): string {
  if (bits <= 0) return 'неизвестно'
  const mbps = bits / 1_000_000
  return mbps >= 1 ? `${mbps.toFixed(1)} Мбит/с` : `${Math.round(bits / 1000)} Кбит/с`
}

/**
 * Whether the server can take this stream for recording. The server relays
 * media within its egress budget; a broadcast above it is still allowed as a
 * peer-to-peer stream, but there is nothing to record server-side. Being
 * explicit here matters: silently producing a truncated recording is worse
 * than saying "local only".
 */
export function recordingSupported(option: QualityOption, serverBudgetMbps: number): boolean {
  if (serverBudgetMbps <= 0) return false
  return option.bitrate <= serverBudgetMbps * 1_000_000
}
