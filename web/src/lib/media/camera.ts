import type { CameraFacing } from '../stores/mediaSettings.svelte'

export const MAX_CAMERA_FPS = 60
export const CAMERA_RESOLUTIONS = [360, 480, 720, 1080, 2160] as const
export const CAMERA_FRAME_RATES = [15, 24, 25, 30, 50, MAX_CAMERA_FPS] as const
export type CameraResolution = typeof CAMERA_RESOLUTIONS[number]
export type CameraFrameRate = typeof CAMERA_FRAME_RATES[number]

export interface CameraPreferences {
  cameraId?: string
  cameraResolution: CameraResolution
  cameraFrameRate: CameraFrameRate
}

export type CameraBackground = { mode: 'off' | 'blur' } | { mode: 'image'; image: string }

const FACING_KEY = 'frunicate:conference:camera-facing'
const BACKGROUND_KEY = 'frunicate:conference:background'

export function isMobileCamera() {
  return matchMedia('(pointer: coarse)').matches
}

export function conferenceFacing(): CameraFacing {
  try { return localStorage.getItem(FACING_KEY) === 'environment' ? 'environment' : 'user' }
  catch { return 'user' }
}

export function rememberConferenceFacing(facing: CameraFacing) {
  try { localStorage.setItem(FACING_KEY, facing) } catch { /* browser storage is optional */ }
}

export function loadCameraBackground(account: string): CameraBackground {
  try {
    const saved = localStorage.getItem(BACKGROUND_KEY + ':' + account)
    if (saved === 'blur') return { mode: 'blur' }
    if (saved?.startsWith('data:image/')) return { mode: 'image', image: saved }
  } catch { /* browser storage is optional */ }
  return { mode: 'off' }
}

export function saveCameraBackground(account: string, background: CameraBackground) {
  try {
    localStorage.setItem(BACKGROUND_KEY + ':' + account, background.mode === 'image' ? background.image : background.mode)
  } catch { /* fall back to settings for the current call */ }
}

export function cameraLimits(settings: CameraPreferences): MediaTrackConstraints & { resizeMode: ConstrainDOMString } {
  const height = CAMERA_RESOLUTIONS.includes(settings.cameraResolution) ? settings.cameraResolution : 1080
  const fps = CAMERA_FRAME_RATES.includes(settings.cameraFrameRate) ? settings.cameraFrameRate : MAX_CAMERA_FPS
  const width = Math.ceil(height * 16 / 9)
  return {
    width: { ideal: width, max: width },
    height: { ideal: height, max: height },
    frameRate: { ideal: fps, max: fps },
    resizeMode: { ideal: 'crop-and-scale' },
  }
}

export function isUnavailableDevice(error: unknown) {
  return error instanceof DOMException && ['NotFoundError', 'OverconstrainedError'].includes(error.name)
}

export async function cameraPermission() {
  try { return (await navigator.permissions.query({ name: 'camera' as PermissionName })).state }
  catch { return undefined }
}

export async function openConferenceCamera(
  settings: CameraPreferences,
  { facing, exactFacing, fallback = true }: { facing?: CameraFacing; exactFacing?: boolean; fallback?: boolean } = {},
) {
  const limits = cameraLimits(settings)
  const video: MediaTrackConstraints = { ...limits }
  if (settings.cameraId && !exactFacing) video.deviceId = { exact: settings.cameraId }
  else if (facing) video.facingMode = exactFacing ? { exact: facing } : { ideal: facing }
  try {
    return await navigator.mediaDevices.getUserMedia({ video })
  } catch (error) {
    if (!fallback || !settings.cameraId || exactFacing || !isUnavailableDevice(error)) throw error
    return navigator.mediaDevices.getUserMedia({ video: { ...limits, facingMode: facing } })
  }
}
