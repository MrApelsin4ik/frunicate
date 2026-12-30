import type { Results, SelfieSegmentation } from '@mediapipe/selfie_segmentation'
import { MAX_CAMERA_FPS, type CameraBackground } from './camera'

type SegmentationConstructor = typeof SelfieSegmentation

function drawCover(context: CanvasRenderingContext2D, image: HTMLImageElement, width: number, height: number) {
  const scale = Math.max(width / image.naturalWidth, height / image.naturalHeight)
  const w = image.naturalWidth * scale
  const h = image.naturalHeight * scale
  context.drawImage(image, (width - w) / 2, (height - h) / 2, w, h)
}

export async function startCameraBackground(input: MediaStream, background: CameraBackground, onFailure: () => void) {
  const canvas = document.createElement('canvas')
  const context = canvas.getContext('2d')
  if (!context || !canvas.captureStream) throw new Error('Camera backgrounds are unavailable')
  const track = input.getVideoTracks()[0]
  const video = document.createElement('video')
  video.muted = true
  video.playsInline = true
  video.srcObject = input

  let frame = 0
  let output: MediaStream | undefined
  let stopped = false
  let lastDraw = -Infinity
  let segmenter: SelfieSegmentation | undefined
  let sending: Promise<void> | undefined
  const stop = () => {
    if (stopped) return
    stopped = true
    cancelAnimationFrame(frame)
    video.srcObject = null
    output?.getTracks().forEach(track => track.stop())
    const pending = sending ?? Promise.resolve()
    void pending.catch(() => {}).finally(() => segmenter?.close()).catch(() => {})
  }

  try {
    const sdk = await import('@mediapipe/selfie_segmentation')
    const Constructor = sdk.SelfieSegmentation ?? (globalThis as typeof globalThis & {
      SelfieSegmentation?: SegmentationConstructor
    }).SelfieSegmentation
    if (!Constructor) throw new Error('Camera background model is unavailable')
    const assets = import.meta.env.DEV ? '/node_modules/@mediapipe/selfie_segmentation/' : '/camera-effects/'
    segmenter = new Constructor({ locateFile: name => assets + name })
    segmenter.setOptions({ modelSelection: 1 })
    let photo: HTMLImageElement | undefined
    if (background.mode === 'image') {
      photo = new Image()
      photo.src = background.image
      await photo.decode()
    }
    await Promise.all([video.play(), segmenter.initialize()])
    const longSide = Math.max(video.videoWidth, video.videoHeight)
    if (!longSide) throw new Error('Camera did not provide an image')
    const scale = Math.min(1, 1920 / longSide)
    canvas.width = Math.round(video.videoWidth * scale)
    canvas.height = Math.round(video.videoHeight * scale)
    const fps = Math.min(track.getSettings().frameRate || MAX_CAMERA_FPS, 30)
    const width = canvas.width
    const height = canvas.height
    const blur = Math.max(12, Math.round(height / 36))
    segmenter.onResults(({ image, segmentationMask }: Results) => {
      if (stopped) return
      context.save()
      context.clearRect(0, 0, width, height)
      context.drawImage(segmentationMask, 0, 0, width, height)
      context.globalCompositeOperation = 'source-in'
      context.drawImage(image, 0, 0, width, height)
      context.globalCompositeOperation = 'destination-over'
      if (photo) drawCover(context, photo, width, height)
      else {
        context.filter = `blur(${blur}px)`
        context.drawImage(image, -blur, -blur, width + 2 * blur, height + 2 * blur)
      }
      context.restore()
    })
    await segmenter.send({ image: video })
    output = canvas.captureStream(fps)
    const draw = (now: number) => {
      if (stopped) return
      if (now - lastDraw >= 1000 / fps - 1 && video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA) {
        lastDraw = now
        sending = segmenter!.send({ image: video })
        void sending.then(() => {
          if (!stopped) frame = requestAnimationFrame(draw)
        }, () => {
          if (stopped) return
          stop()
          onFailure()
        })
      } else {
        frame = requestAnimationFrame(draw)
      }
    }
    frame = requestAnimationFrame(draw)
    return { stream: output, stop }
  } catch (error) {
    stop()
    throw error
  }
}
