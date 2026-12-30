import { type Recording, type RecordingTrack } from './archive'
import { recorderMime } from './capture'
import { layoutTiles, type Layout, type Tile } from './playerLayout'

export interface PlaybackState {
  position: number
  playing: boolean
  exporting: boolean
  buffering: boolean
}

/** Mirrors the conference layouts so a recording plays back the same way. */
export type PlaybackLayout = Layout

interface Media {
  track: RecordingTrack
  element: HTMLMediaElement
  audio?: MediaElementAudioSourceNode
  gain?: GainNode
}

export class RecordingPlayback {
  private readonly ctx = new AudioContext()
  private readonly mix = this.ctx.createMediaStreamDestination()
  private readonly monitor = this.ctx.createGain()
  private readonly media = new Map<string, Media>()
  private readonly painter: CanvasRenderingContext2D
  private selected: RecordingTrack[]
  private mutedUsers = new Set<string>()
  private layout: PlaybackLayout = 'grid'
  /** Pinned participant: solo layout shows only this track full-frame. */
  private focused?: string
  private frame = 0
  private timestamp = 0
  private lastUpdate = 0
  private exportSession?: { recorder: MediaRecorder; stream: MediaStream }
  private disposed = false
  private state: PlaybackState = { position: 0, playing: false, exporting: false, buffering: false }

  constructor(
    private readonly recording: Recording,
    private readonly canvas: HTMLCanvasElement,
    private readonly trackURL: (track: string) => string,
    private readonly update: (state: PlaybackState) => void,
    private readonly failed: (error: string) => void,
    private readonly finished: (blob: Blob) => void,
  ) {
    this.selected = recording.tracks
    const painter = canvas.getContext('2d')
    if (!painter) throw new Error('Не удалось открыть проигрыватель')
    this.painter = painter
    this.monitor.connect(this.ctx.destination)
    this.prepare(0)
    this.draw([])
  }

  private duration() { return this.recording.durationMs / 1000 }
  private start(track: RecordingTrack) { return track.offsetMs / 1000 }
  private end(track: RecordingTrack) { return (track.offsetMs + track.durationMs) / 1000 }

  select(tracks: RecordingTrack[], mutedUsers: string[] = []) {
    this.selected = tracks
    this.mutedUsers = new Set(mutedUsers)
    const ids = new Set(tracks.map(track => track.id))
    for (const [id, media] of this.media) {
      if (!ids.has(id)) this.release(media)
      else if (media.gain) media.gain.gain.value = this.mutedUsers.has(media.track.username) ? 0 : 1
    }
    this.prepare(this.state.position)
    this.render(false)
  }

  /** Change the arrangement live, exactly like switching views in a call. */
  setLayout(layout: PlaybackLayout) {
    this.layout = layout
    this.render(true)
  }

  /**
   * Pins one participant: the solo layout then shows only them full-frame.
   * Passing undefined clears the pin.
   */
  setFocused(username: string | undefined) {
    this.focused = username
    if (this.layout === 'solo') this.render(true)
  }

  get focusedParticipant() { return this.focused }

  async play() {
    if (this.state.playing) return
    if (this.state.position >= this.duration()) this.seek(0)
    await this.ctx.resume()
    if (this.disposed) return
    this.state.playing = true
    this.timestamp = performance.now()
    this.notify()
    this.frame = requestAnimationFrame(this.tick)
  }

  pause() {
    if (this.state.exporting) return
    this.halt()
  }

  private halt() {
    cancelAnimationFrame(this.frame)
    this.state.playing = false
    this.state.buffering = false
    for (const { element } of this.media.values()) element.pause()
    this.notify()
  }

  seek(position: number) {
    if (this.state.exporting) return
    this.state.position = Math.max(0, Math.min(position, this.duration()))
    this.render(true)
    this.notify()
  }

  async download() {
    if (this.state.exporting || this.selected.length === 0) return
    const audio = this.selected.some(track =>
      (track.kind === 'audio' || track.kind === 'broadcast') && !this.mutedUsers.has(track.username))
    const video = this.selected.some(track => track.mime.startsWith('video/'))
    const mimeType = recorderMime(video, audio)
    if (!mimeType || (video && !this.canvas.captureStream)) throw new Error('Браузер не поддерживает скачивание записи')
    this.halt()
    this.seek(0)
    await this.ctx.resume()
    if (this.disposed) return
    const stream = video ? this.canvas.captureStream(24) : new MediaStream()
    if (audio) stream.addTrack(this.mix.stream.getAudioTracks()[0].clone())
    try {
      const recorder = new MediaRecorder(stream, mimeType.startsWith('video') ? { mimeType, videoBitsPerSecond: 2_500_000 } : { mimeType })
      const chunks: Blob[] = []
      recorder.ondataavailable = ({ data }) => { if (data.size) chunks.push(data) }
      recorder.onstop = () => {
        stream.getTracks().forEach(track => track.stop())
        if (this.exportSession?.recorder !== recorder || this.disposed) return
        this.exportSession = undefined
        this.state.exporting = false
        this.monitor.gain.value = 1
        this.notify()
        const blob = new Blob(chunks, { type: recorder.mimeType.split(';')[0] })
        if (blob.size) this.finished(blob)
        else this.failed('Не удалось собрать скачиваемый файл')
      }
      recorder.onerror = () => {
        this.cancelDownload()
        this.failed('Не удалось собрать скачиваемый файл')
      }
      this.exportSession = { recorder, stream }
      this.state.exporting = true
      this.monitor.gain.value = 0
      await this.play()
    } catch (error) {
      stream.getTracks().forEach(track => track.stop())
      this.cancelDownload()
      throw error
    }
  }

  cancelDownload() {
    const job = this.exportSession
    if (!job) return
    this.exportSession = undefined
    this.state.exporting = false
    this.monitor.gain.value = 1
    if (job.recorder.state !== 'inactive') job.recorder.stop()
    job.stream.getTracks().forEach(track => track.stop())
    this.halt()
  }

  private notify() { this.update({ ...this.state }) }

  private tick = (now: number) => {
    if (!this.state.playing) return
    const elapsed = Math.min(0.25, (now - this.timestamp) / 1000)
    this.timestamp = now
    const old = this.state.position
    const next = Math.min(old + elapsed, this.duration())
    this.prepare(next)
    const before = this.active(old)
    const upcoming = this.active(next)
    this.state.buffering = upcoming.some(({ element }) => element.readyState < HTMLMediaElement.HAVE_CURRENT_DATA && !element.error)
    if (this.state.buffering) {
      for (const { element } of before) element.pause()
      if (this.exportSession?.recorder.state === 'recording') this.exportSession.recorder.pause()
    } else {
      this.state.position = next
      this.render(false)
      const recorder = this.exportSession?.recorder
      if (recorder?.state === 'inactive') recorder.start(1000)
      else if (recorder?.state === 'paused') recorder.resume()
    }
    if (this.state.position >= this.duration()) {
      this.halt()
      const recorder = this.exportSession?.recorder
      if (recorder && recorder.state !== 'inactive') recorder.stop()
      return
    }
    if (now - this.lastUpdate >= 125) {
      this.lastUpdate = now
      this.notify()
    }
    this.frame = requestAnimationFrame(this.tick)
  }

  private prepare(position: number) {
    for (const track of this.selected) {
      if (this.end(track) < position - 1 || this.start(track) > position + 12 || this.media.has(track.id)) continue
      const element = document.createElement(track.mime.startsWith('video/') ? 'video' : 'audio')
      element.preload = 'auto'
      const media: Media = { track, element }
      if (element instanceof HTMLVideoElement) element.playsInline = true
      if (track.kind === 'audio' || track.kind === 'broadcast') {
        media.audio = this.ctx.createMediaElementSource(element)
        media.gain = this.ctx.createGain()
        media.gain.gain.value = this.mutedUsers.has(track.username) ? 0 : 1
        media.audio.connect(media.gain)
        media.gain.connect(this.mix)
        media.gain.connect(this.monitor)
      } else {
        element.muted = true
      }
      element.addEventListener('error', () => {
        if (this.disposed || !this.media.has(track.id)) return
        if (this.state.exporting) this.cancelDownload()
        this.failed(`Недоступна дорожка участника «${track.displayName}»`)
      })
      element.addEventListener('loadeddata', () => {
        if (!this.state.playing && !this.disposed) this.render(true)
      })
      this.media.set(track.id, media)
      element.src = this.trackURL(track.id)
      element.load()
    }
    for (const item of this.media.values()) {
      if (this.end(item.track) < position - 12 || this.start(item.track) > position + 25) this.release(item)
    }
  }

  private active(position: number) {
    return [...this.media.values()].filter(({ track }) => this.start(track) <= position && this.end(track) > position)
  }

  private render(seek: boolean) {
    const position = this.state.position
    this.prepare(position)
    const active = this.active(position)
    const playing = new Set(active.map(item => item.track.id))
    for (const { track, element } of this.media.values()) if (!playing.has(track.id)) element.pause()
    for (const { track, element } of active) {
      if (element.readyState < HTMLMediaElement.HAVE_CURRENT_DATA || element.error) continue
      const mediaTime = position - this.start(track)
      if (seek || Math.abs(element.currentTime - mediaTime) > 0.32) element.currentTime = mediaTime
      if (this.state.playing && element.paused && !element.ended) void element.play().catch(() => {})
    }
    this.draw(active.filter(item => item.element instanceof HTMLVideoElement && item.element.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA))
  }

  private draw(visible: Media[]) {
    const { width, height } = this.canvas
    const paint = this.painter
    paint.fillStyle = '#14161a'
    paint.fillRect(0, 0, width, height)
    // A pin narrows the picture to one participant; without a pin the largest
    // visible source (usually the screen or broadcast) takes the frame.
    let chosen = visible
    if (this.focused) {
      const focused = visible.filter(item => item.track.username === this.focused)
      if (focused.length) chosen = focused
    } else if (this.layout === 'solo') {
      // No pin: show the most "main" source, otherwise the first one.
      const primary = visible.find(item => item.track.kind === 'screen' || item.track.kind === 'broadcast')
      chosen = primary ? [primary] : visible.slice(0, 1)
    }
    const tiles = layoutTiles(this.layout, chosen.length, width, height)
    chosen.forEach(({ element, track }, index) => {
      const video = element as HTMLVideoElement
      if (!video.videoWidth || !video.videoHeight) return
      const tile = tiles[index] ?? { x: 0, y: 0, width, height }
      const scale = Math.min(tile.width / video.videoWidth, tile.height / video.videoHeight)
      const w = video.videoWidth * scale
      const h = video.videoHeight * scale
      paint.drawImage(video, tile.x + (tile.width - w) / 2, tile.y + (tile.height - h) / 2, w, h)
      paint.font = '17px sans-serif'
      const label = track.displayName + (track.kind === 'screen' ? ' · экран' : track.kind === 'broadcast' ? ' · трансляция' : '')
      const labelWidth = Math.min(tile.width - 20, paint.measureText(label).width + 14)
      paint.fillStyle = '#14161ad9'
      paint.fillRect(tile.x + 10, tile.y + tile.height - 35, labelWidth, 24)
      paint.fillStyle = '#fff'
      paint.fillText(label, tile.x + 17, tile.y + tile.height - 17, labelWidth - 12)
    })
  }

  private release(media: Media) {
    this.media.delete(media.track.id)
    media.audio?.disconnect()
    media.gain?.disconnect()
    media.element.pause()
    media.element.removeAttribute('src')
    media.element.load()
  }

  destroy() {
    this.disposed = true
    this.cancelDownload()
    cancelAnimationFrame(this.frame)
    for (const item of this.media.values()) this.release(item)
    void this.ctx.close()
  }
}
