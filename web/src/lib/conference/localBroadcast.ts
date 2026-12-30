import { api } from '../api/client'
import { negotiateRelay, releaseRelay } from '../webrtc/relay'
import { createLocalAudioPipeline, type LocalAudioPipeline } from '../audio/localPipeline'
import { BROADCAST_QUALITIES, broadcastSystemAudio, captureScreen, type BroadcastAudioOptions,
  type BroadcastQuality } from './screen'
import { composeWithoutOwnWindow, type CompositedVideo } from './ownWindow'

export class LocalBroadcast {
  private controller = new AbortController()
  private display?: MediaStream
  private output?: MediaStream
  private composited?: CompositedVideo
  private mic?: LocalAudioPipeline
  private micSender?: RTCRtpSender
  private peer?: RTCPeerConnection
  private token?: string
  private session?: string
  private watchdog?: ReturnType<typeof setTimeout>
  private mode: BroadcastAudioOptions['mode'] = 'system'

  constructor(private stopped: (error?: string) => void) {}

  async start(room: string, quality: BroadcastQuality, audio: BroadcastAudioOptions, hideWindow = false) {
    const signal = this.controller.signal
    const profile = BROADCAST_QUALITIES[quality]
    this.mode = audio.mode
    try {
      const wantsSystem = audio.mode === 'system' || audio.mode === 'both'
      const screen = await captureScreen(profile, wantsSystem, { excludeOwnWindow: hideWindow })
      if (signal.aborted) { screen.getTracks().forEach(track => track.stop()); return }
      this.display = screen
      screen.getVideoTracks()[0].addEventListener('ended', () => this.stop(), { once: true })

      // When hiding our own window the video has to come from a canvas that
      // paints over the app window, because a raw screen capture cannot be
      // masked after the fact.
      const videoTrack = hideWindow ? await this.composeVideo(screen, profile) : screen.getVideoTracks()[0]
      if (signal.aborted) { this.release(); return }

      this.mic = await this.openMic(audio)
      if (signal.aborted) { this.release(); return }

      const output = new MediaStream([videoTrack])
      const systemAudio = broadcastSystemAudio(screen, audio.mode)
      if (systemAudio) output.addTrack(systemAudio)
      if (this.mic) output.addTrack(this.mic.stream.getAudioTracks()[0])
      this.output = output

      const path = '/whip/' + encodeURIComponent(room)
      this.watchdog = setTimeout(() => this.stop('Не удалось подключить трансляцию'), 20_000)
      const [{ iceServers }, key] = await Promise.all([
        api.ice(room),
        fetch('/api/conferences/' + encodeURIComponent(room) + '/broadcast/key', { method: 'POST', signal }).then(async response => {
          const body = await response.json().catch(() => ({}))
          if (!response.ok || typeof body.key !== 'string' || body.path !== path) {
            throw new Error(typeof body.error === 'string' ? body.error : 'Не удалось запустить трансляцию')
          }
          return body.key as string
        }),
      ])
      signal.throwIfAborted()
      this.token = key
      const peer = this.peer = new RTCPeerConnection({ iceServers, bundlePolicy: 'max-bundle' })
      peer.addTransceiver(videoTrack, {
        direction: 'sendonly', streams: [output],
        sendEncodings: [{ maxBitrate: profile.bitrate, maxFramerate: profile.fps }],
      })
      for (const track of output.getAudioTracks()) {
        const sender = peer.addTransceiver(track, { direction: 'sendonly', streams: [output] }).sender
        // Remember the microphone sender so a device switch can swap its track
        // without renegotiating the whole publication.
        if (this.mic && track === this.mic.stream.getAudioTracks()[0]) this.micSender = sender
      }
      peer.onconnectionstatechange = () => {
        if (peer.connectionState === 'connected') {
          clearTimeout(this.watchdog)
        } else if (peer.connectionState === 'disconnected') {
          clearTimeout(this.watchdog)
          this.watchdog = setTimeout(() => this.stop('Соединение трансляции прервалось'), 8000)
        }
        if (peer.connectionState === 'failed') this.stop('Соединение трансляции прервалось')
      }
      await negotiateRelay(peer, path, signal, session => {
        if (signal.aborted) releaseRelay(session, key)
        else this.session = session
      }, { path, token: key })
    } catch (error) {
      if (!signal.aborted) this.stop(error instanceof DOMException && (error.name === 'NotAllowedError' || error.name === 'AbortError')
        ? undefined : error instanceof Error ? error.message : 'Не удалось запустить трансляцию')
    }
  }

  private async openMic(audio: BroadcastAudioOptions): Promise<LocalAudioPipeline | undefined> {
    if (audio.mode !== 'microphone' && audio.mode !== 'both') return undefined
    return createLocalAudioPipeline(audio.deviceId, audio.rnnoise ?? true, audio.gain ?? 1, true)
  }

  /**
   * Paint the captured screen onto a canvas and blank out the region occupied
   * by the Frunicate window. Window geometry is only known for a full-screen
   * ("monitor") capture; for a single-window or tab capture there is nothing
   * to mask, so the raw track is used.
   */
  private async composeVideo(display: MediaStream, profile: { width: number; height: number; fps: number }) {
    const video = document.createElement('video')
    video.muted = true
    video.playsInline = true
    video.srcObject = display
    await video.play().catch(() => {})
    const settings = display.getVideoTracks()[0].getSettings() as MediaTrackSettings & { displaySurface?: string }
    // A single-window or tab capture is already just that window, so there is
    // nothing to mask; only a full-screen capture needs compositing.
    if (settings.displaySurface !== 'monitor') return display.getVideoTracks()[0]
    this.composited = composeWithoutOwnWindow(video, profile)
    return this.composited.track
  }

  /** Live gain change -- applies immediately to the running broadcast. */
  setGain(value: number) {
    this.mic?.setGain(value)
  }

  /** Live noise-suppression toggle for the running broadcast. */
  setRnnoiseEnabled(enabled: boolean) {
    this.mic?.setRnnoiseEnabled(enabled)
  }

  /**
   * Swap the broadcast microphone while publishing. The existing sender gets a
   * new track, so viewers keep watching without a renegotiation stall.
   */
  async setMicrophone(deviceId: string | undefined, gain: number, rnnoise: boolean) {
    if (this.mode !== 'microphone' && this.mode !== 'both') return
    const next = await createLocalAudioPipeline(deviceId, rnnoise, gain, true)
    const track = next.stream.getAudioTracks()[0]
    if (!track) { next.close(); return }
    if (this.micSender) await this.micSender.replaceTrack(track)
    this.mic?.close()
    this.mic = next
  }

  private release() {
    this.composited?.stop()
    this.composited = undefined
    this.display?.getTracks().forEach(track => track.stop())
    this.output?.getTracks().forEach(track => track.stop())
    this.mic?.close()
    this.mic = undefined
  }

  stop(error?: string) {
    if (this.controller.signal.aborted) return
    this.controller.abort()
    clearTimeout(this.watchdog)
    this.release()
    this.peer?.close()
    if (this.session && this.token) releaseRelay(this.session, this.token)
    this.stopped(error)
  }
}
