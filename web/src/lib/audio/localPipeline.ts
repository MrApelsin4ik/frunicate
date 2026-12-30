// Wraps getUserMedia + a gain stage + the RNNoise AudioWorklet into the
// single processed audio track that actually gets sent over WebRTC. Kept
// separate from mesh.ts so the call engine doesn't need to know about audio
// processing details.
//
// `?worker&url` is required -- Vite only runs a referenced module through
// its full bundling pipeline (resolving the @jitsi/rnnoise-wasm import,
// emitting a separate chunk) when it's recognized as a worker entry; a
// plain `?url` import leaves the raw, unbundled TS source unresolved, and
// `new URL(..., import.meta.url)` isn't special-cased for audioWorklet.
import rnnoiseWorkletUrl from './rnnoise-worklet.ts?worker&url'
import { isUnavailableDevice } from '../media/camera'

export interface LocalAudioPipeline {
  /** Processed stream -- this is what PeerConnections should send. The
   * underlying track is stable for the pipeline's lifetime (see below), so
   * callers can read it once at call-setup time. */
  stream: MediaStream
  setRnnoiseEnabled(enabled: boolean): void
  /** Gain applied before the track is sent, e.g. 1.5 = +50%. Unclamped on
   * this side -- callers should keep it in a sane UI range (0..2). */
  setGain(value: number): void
  watchLevel(onLevel: (level: number) => void): () => void
  close(): void
}

/**
 * The output track comes from a MediaStreamAudioDestinationNode created up
 * front, wired straight to the mic via a GainNode -- so it's stable and
 * sendable immediately, no need to block call join on RNNoise setup (that
 * still happens in the background, see setupRnnoise). Once RNNoise's
 * AudioWorklet is ready, the graph is rewired in place (mic -> rnnoise ->
 * gain -> destination) without ever changing the destination or its track,
 * so there's nothing to hot-swap into already-open peer connections.
 */
export async function createLocalAudioPipeline(
  deviceId: string | undefined,
  rnnoiseEnabled: boolean,
  initialGain = 1,
  fallback = true,
): Promise<LocalAudioPipeline> {
  const audio = { echoCancellation: true, noiseSuppression: true, autoGainControl: true }
  let raw: MediaStream
  try {
    raw = await navigator.mediaDevices.getUserMedia({ audio: { ...audio, deviceId: deviceId ? { exact: deviceId } : undefined } })
  } catch (error) {
    if (!fallback || !deviceId || !isUnavailableDevice(error)) throw error
    raw = await navigator.mediaDevices.getUserMedia({ audio })
  }

  // RNNoise operates on fixed 480-sample (10ms) frames at 48kHz.
  const ctx = new AudioContext({ sampleRate: 48000 })
  // A freshly created AudioContext can start 'suspended' under the
  // browser's autoplay policy -- if it stays suspended, the graph never
  // runs and the track this pipeline hands to WebRTC carries silence.
  if (ctx.state === 'suspended') await ctx.resume()

  const gainNode = ctx.createGain()
  gainNode.gain.value = initialGain
  const dest = ctx.createMediaStreamDestination()
  gainNode.connect(dest)

  const rawSource = ctx.createMediaStreamSource(raw)
  rawSource.connect(gainNode)

  let closed = false
  let stopLevel: (() => void) | undefined
  let rnnoiseActive = rnnoiseEnabled
  let setEnabled: (enabled: boolean) => void = () => {
    // replaced once (if) the RNNoise graph comes up
  }

  void setupRnnoise()

  async function setupRnnoise() {
    // ctx.audioWorklet.addModule() can, on some browser/OS/audio-driver
    // combinations, simply never settle -- neither resolve nor reject -- if
    // the audio rendering thread fails to spin up. Without a timeout, that
    // would hang this background setup forever (harmlessly now, since the
    // caller already has a working sendable stream).
    const workletReady = await Promise.race([
      ctx.audioWorklet
        .addModule(rnnoiseWorkletUrl)
        .then(() => true)
        .catch((err) => {
          console.error('[audio] rnnoise worklet module failed to load', err)
          return false
        }),
      new Promise<boolean>((resolve) => setTimeout(() => resolve(false), 5000)),
    ])

    if (closed) return
    if (!workletReady) {
      console.warn('[audio] rnnoise worklet unavailable in time, staying on raw mic audio without noise suppression')
      return
    }

    const rnnoiseNode = new AudioWorkletNode(ctx, 'rnnoise-processor')
    rawSource.disconnect(gainNode)
    rawSource.connect(rnnoiseNode)
    rnnoiseNode.connect(gainNode)
    rnnoiseNode.port.postMessage({ type: 'set-enabled', enabled: rnnoiseActive })

    setEnabled = (enabled: boolean) => rnnoiseNode.port.postMessage({ type: 'set-enabled', enabled })
  }

  return {
    stream: dest.stream,
    setRnnoiseEnabled(enabled: boolean) {
      rnnoiseActive = enabled
      setEnabled(enabled)
    },
    setGain(value: number) {
      gainNode.gain.value = value
    },
    watchLevel(onLevel) {
      stopLevel?.()
      const analyser = ctx.createAnalyser()
      analyser.fftSize = 1024
      gainNode.connect(analyser)
      const samples = new Float32Array(analyser.fftSize)
      let frame = 0
      let level = 0
      const sample = () => {
        analyser.getFloatTimeDomainData(samples)
        let power = 0
        for (const value of samples) power += value * value
        const db = 10 * Math.log10(power / samples.length)
        const target = Math.max(0, Math.min(1, (db + 55) / 55))
        level = target >= level ? target : Math.max(target, level * 0.78)
        onLevel(Math.round(level * 100))
        frame = requestAnimationFrame(sample)
      }
      frame = requestAnimationFrame(sample)
      const stop = () => {
        if (stopLevel !== stop) return
        stopLevel = undefined
        cancelAnimationFrame(frame)
        gainNode.disconnect(analyser)
      }
      stopLevel = stop
      return stop
    },
    close() {
      if (closed) return
      closed = true
      stopLevel?.()
      raw.getTracks().forEach((t) => t.stop())
      dest.stream.getTracks().forEach((t) => t.stop())
      void ctx.close()
    },
  }
}
