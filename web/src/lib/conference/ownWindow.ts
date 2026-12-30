/**
 * Replaces the Frunicate window inside a full-screen capture with a neutral
 * backdrop, so viewers never watch the app watching them (and no mirror
 * corridor appears).
 *
 * A captured MediaStream cannot be masked after the fact, so the frame is
 * repainted onto a canvas every animation frame and the outlet is a canvas
 * track. Only a "monitor" capture has known geometry -- a single-window or tab
 * capture is already just that window, so there is nothing to hide.
 */

export interface CompositedVideo {
  track: MediaStreamTrack
  stop(): void
}

export interface ComposeOptions {
  /** Colour behind the mask; matches the app surface. */
  background?: string
  /** Optional logo text drawn in the masked area. */
  label?: string
}

/**
 * Blanks the browser window's rectangle within `video`.
 *
 * Window geometry comes from `window.screenX/screenY/outerWidth/outerHeight`,
 * and the capture's own resolution gives the scale between CSS pixels and
 * video pixels. This is exact for a single-monitor full-screen capture; with
 * mixed-DPI setups the mask can be off by the DPR ratio, which is why the
 * region is padded a little.
 */
export function composeWithoutOwnWindow(
  video: HTMLVideoElement,
  profile: { width: number; height: number; fps: number },
  options: ComposeOptions = {},
): CompositedVideo {
  const canvas = document.createElement('canvas')
  canvas.width = profile.width
  canvas.height = profile.height
  const context = canvas.getContext('2d', { alpha: false })
  if (!context) throw new Error('Не удалось подготовить изображение трансляции')
  const { background = '#14161a', label = 'Frunicate' } = options
  let frame = 0
  let stopped = false

  const paint = () => {
    if (stopped) return
    const videoWidth = video.videoWidth || profile.width
    const videoHeight = video.videoHeight || profile.height
    context.fillStyle = background
    context.fillRect(0, 0, canvas.width, canvas.height)
    if (video.readyState >= 2) {
      context.drawImage(video, 0, 0, canvas.width, canvas.height)
      // Scale CSS pixels of the screen onto video pixels.
      const screenWidth = window.screen?.width || videoWidth
      const scale = canvas.width / Math.max(1, screenWidth)
      const pad = 8 * scale
      const x = (window.screenX || 0) * scale - pad
      const y = (window.screenY || 0) * scale - pad
      const width = (window.outerWidth || 0) * scale + pad * 2
      const height = (window.outerHeight || 0) * scale + pad * 2
      if (width > 0 && height > 0) {
        context.fillStyle = background
        context.fillRect(x, y, width, height)
        context.fillStyle = '#5b6472'
        context.font = `${Math.max(18, Math.round(canvas.height / 26))}px sans-serif`
        context.textAlign = 'center'
        context.textBaseline = 'middle'
        context.fillText(label, x + width / 2, y + height / 2)
      }
    }
    frame = requestAnimationFrame(paint)
  }
  paint()

  const stream = canvas.captureStream(profile.fps)
  const track = stream.getVideoTracks()[0]
  return {
    track,
    stop() {
      if (stopped) return
      stopped = true
      cancelAnimationFrame(frame)
      stream.getTracks().forEach(item => item.stop())
      video.pause()
      video.srcObject = null
    },
  }
}
