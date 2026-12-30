import { MAX_CAMERA_FPS } from './media/camera'
import { mediaSettings, type CameraFacing } from './stores/mediaSettings.svelte'

export interface VideoNoteCamera {
  deviceId?: string
  facing?: CameraFacing
}

export function videoNoteCamera(mobile: boolean): VideoNoteCamera {
  if (!mobile) {
    return { deviceId: readPreference('device') || undefined }
  }
  const preferences = mediaSettings.value
  const last = preferences.rememberVideoNoteFacing ? readPreference('facing') : ''
  return { facing: last === 'user' || last === 'environment' ? last : preferences.videoNoteDefaultFacing }
}

export function rememberVideoNoteCamera(camera: VideoNoteCamera) {
  try {
    if (camera.facing) {
      if (mediaSettings.value.rememberVideoNoteFacing) localStorage.setItem('frunicate:video-note:facing', camera.facing)
    } else if (camera.deviceId) {
      localStorage.setItem('frunicate:video-note:device', camera.deviceId)
    } else {
      localStorage.removeItem('frunicate:video-note:device')
    }
  } catch {
    // A blocked browser store does not affect the recording.
  }
}

function readPreference(key: 'device' | 'facing'): string | null {
  try { return localStorage.getItem('frunicate:video-note:' + key) } catch { return null }
}

async function openCamera(choice: VideoNoteCamera, exact: boolean) {
  const video: MediaTrackConstraints = { width: { ideal: 480 }, height: { ideal: 480 }, frameRate: { max: MAX_CAMERA_FPS } }
  if (choice.deviceId) video.deviceId = { exact: choice.deviceId }
  else if (choice.facing) video.facingMode = exact ? { exact: choice.facing } : { ideal: choice.facing }
  return navigator.mediaDevices.getUserMedia({ video })
}

export async function openVideoNoteCamera(initial: VideoNoteCamera) {
  let choice = initial
  let source: MediaStream | undefined
  try {
    source = await openCamera(initial, false)
  } catch (error) {
    if (!initial.deviceId || !(error instanceof DOMException) || !['NotFoundError', 'OverconstrainedError'].includes(error.name)) throw error
    choice = {}
    source = await openCamera(choice, false)
  }

  const previewStream = () => source
  let closed = false
  let frame = 0
  let output: MediaStream | undefined
  let preview: HTMLVideoElement | undefined
  const stopSource = () => {
    source?.getTracks().forEach((track) => track.stop())
    if (preview) preview.srcObject = null
  }
  const close = () => {
    closed = true
    cancelAnimationFrame(frame)
    stopSource()
    output?.getTracks().forEach((track) => track.stop())
  }

  const canvas = document.createElement('canvas')
  const context = canvas.getContext('2d')
  if (!context || typeof canvas.captureStream !== 'function') {
    return { track: source.getVideoTracks()[0], previewStream, close, switchCamera: undefined, camera: () => choice }
  }
  canvas.width = canvas.height = 480
  preview = document.createElement('video')
  preview.muted = true
  preview.playsInline = true

  async function attach(camera: MediaStream) {
    if (closed || !preview) {
      camera.getTracks().forEach((track) => track.stop())
      return false
    }
    source = camera
    preview.srcObject = camera
    await preview.play()
    return !closed
  }

  function draw() {
    if (closed || !preview) return
    const size = Math.min(preview.videoWidth, preview.videoHeight)
    if (size && preview.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA) {
      context!.drawImage(preview, (preview.videoWidth - size) / 2, (preview.videoHeight - size) / 2, size, size,
        0, 0, canvas.width, canvas.height)
    }
    frame = requestAnimationFrame(draw)
  }

  try {
    await attach(source)
    draw()
    output = canvas.captureStream(30)
  } catch (error) {
    close()
    throw error
  }

  return {
    track: output.getVideoTracks()[0],
    previewStream,
    close,
    camera: () => ({ ...choice, facing: (source?.getVideoTracks()[0]?.getSettings().facingMode || choice.facing) as CameraFacing | undefined }),
    async switchCamera(next: VideoNoteCamera) {
      if (closed) return false
      const previous = choice
      try {
        // Mobile hardware frequently allows only one open camera at a time.
        const replacement = next.facing ? undefined : await openCamera(next, true)
        stopSource()
        if (!await attach(replacement ?? await openCamera(next, true))) return false
        choice = next
        return true
      } catch (error) {
        if (closed) return false
        if (source?.getVideoTracks()[0]?.readyState !== 'live') {
          await attach(await openCamera(previous, false))
        }
        throw error
      }
    },
  }
}
