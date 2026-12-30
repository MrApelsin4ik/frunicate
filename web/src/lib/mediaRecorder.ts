// Thin wrapper around getUserMedia + MediaRecorder for voice messages and
// round "video circle" messages (H2). Kept separate from ChatView so the
// browser-API plumbing doesn't get lost in an already-huge component.
//
// AF: this used to record straight off the raw mic track, so RNNoise (the
// same denoiser calls use, see lib/audio/localPipeline.ts) never applied to
// recorded voice/video messages at all, only to live calls -- silently, no
// error, it just never ran here. Now routed through the same pipeline when
// the noise-suppression scope setting allows ('all' or 'chat').
import { createLocalAudioPipeline, type LocalAudioPipeline } from './audio/localPipeline'
import { mediaSettings, rnnoiseAppliesTo } from './stores/mediaSettings.svelte'

import { openVideoNoteCamera, type VideoNoteCamera } from './videoNoteCamera'

export interface RecordingSession {
  switchCamera?: (camera: VideoNoteCamera) => Promise<boolean>
  camera?: () => VideoNoteCamera
  stream: MediaStream
  previewStream?: () => MediaStream | undefined
  elapsed: () => number
  pause: () => boolean
  resume: () => boolean
  // Stops recording and resolves with the finished clip.
  stop: () => Promise<{ blob: Blob; durationSec: number }>
  // Stops recording and discards it -- no blob is produced.
  cancel: () => void
}

function pickMimeType(kind: 'audio' | 'video', hasAudio: boolean): string | undefined {
  if (typeof MediaRecorder === 'undefined' || !MediaRecorder.isTypeSupported) return undefined
  const candidates =
    kind === 'audio'
      ? ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4']
      : hasAudio
        ? ['video/webm;codecs=vp9,opus', 'video/webm;codecs=vp8,opus', 'video/webm', 'video/mp4']
        : ['video/webm;codecs=vp8', 'video/webm;codecs=vp9', 'video/webm', 'video/mp4']
  return candidates.find((c) => MediaRecorder.isTypeSupported(c))
}

export async function startRecording(kind: 'audio' | 'video', camera: VideoNoteCamera = {}): Promise<RecordingSession> {
  const useRnnoise = rnnoiseAppliesTo('chat')
  let pipeline: LocalAudioPipeline | undefined
  let rawAudioStream: MediaStream | undefined
  let video: Awaited<ReturnType<typeof openVideoNoteCamera>> | undefined

  async function audioTrack(): Promise<MediaStreamTrack> {
    if (useRnnoise) {
      pipeline = await createLocalAudioPipeline(mediaSettings.value.micId, true, mediaSettings.value.micGain)
      return pipeline.stream.getAudioTracks()[0]
    }
    rawAudioStream = await navigator.mediaDevices.getUserMedia({ audio: true })
    return rawAudioStream.getAudioTracks()[0]
  }

  let stream: MediaStream
  try {
    if (kind === 'audio') {
      stream = new MediaStream([await audioTrack()])
    } else {
      video = await openVideoNoteCamera(camera)
      stream = new MediaStream([video.track])
      try {
        stream.addTrack(await audioTrack())
      } catch (error) {
        if (!(error instanceof DOMException) || !['NotAllowedError', 'NotFoundError', 'NotReadableError', 'AbortError', 'OverconstrainedError'].includes(error.name)) throw error
      }
    }
  } catch (err) {
    // Partial acquisition (e.g. camera granted, mic denied) would otherwise
    // leak a live video track -- the two getUserMedia calls are separate
    // now (see comment above), so unlike the old single combined call this
    // isn't atomic.
    video?.close()
    rawAudioStream?.getTracks().forEach((t) => t.stop())
    pipeline?.close()
    throw err
  }

  const stopTracks = () => {
    video?.close()
    rawAudioStream?.getTracks().forEach((track) => track.stop())
    pipeline?.close()
  }

  const mimeType = pickMimeType(kind, stream.getAudioTracks().length > 0)
  try {
    const recorder = new MediaRecorder(stream, mimeType ? { mimeType } : undefined)
    const chunks: BlobPart[] = []
    let elapsedMs = 0
    let startedAt: number | undefined = performance.now()
    const elapsed = () => (elapsedMs + (startedAt === undefined ? 0 : performance.now() - startedAt)) / 1000
    const freeze = () => {
      elapsedMs = elapsed() * 1000
      startedAt = undefined
    }

    recorder.ondataavailable = (event) => {
      if (event.data.size > 0) chunks.push(event.data)
    }

    const result = new Promise<{ blob: Blob; durationSec: number }>((resolve, reject) => {
      recorder.onstop = () => {
        freeze()
        stopTracks()
        resolve({
          blob: new Blob(chunks, { type: recorder.mimeType || mimeType || 'application/octet-stream' }),
          durationSec: elapsed(),
        })
      }
      recorder.onerror = () => {
        freeze()
        stopTracks()
        reject(new Error('Не удалось записать сообщение'))
      }
    })
    // An error can arrive before the user presses Send.
    void result.catch(() => {})
    recorder.start()

    return {
      stream,
      previewStream: video?.previewStream,
      switchCamera: video?.switchCamera,
      camera: video?.camera,
      elapsed,
      pause: () => {
        if (recorder.state !== 'recording') return false
        recorder.pause()
        freeze()
        return true
      },
      resume: () => {
        if (recorder.state !== 'paused') return false
        recorder.resume()
        startedAt = performance.now()
        return true
      },
      stop: () => {
        freeze()
        if (recorder.state !== 'inactive') recorder.stop()
        return result
      },
      cancel: () => {
        if (recorder.state !== 'inactive') recorder.stop()
        stopTracks()
      },
    }
  } catch (err) {
    stopTracks()
    throw err
  }
}
