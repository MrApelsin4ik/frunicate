import { conferenceArchive, type CaptureSource } from './archive'

export const maxCaptureMs = 2 * 60 * 60 * 1000

// Timeslice for MediaRecorder. Each slice is appended to the same track file
// on the server, so a dropped connection loses at most one slice and the
// track stays a single downloadable file.
const chunkMs = 5_000

export function recorderMime(video: boolean, withAudio = false) {
  if (typeof MediaRecorder === 'undefined') return undefined
  const types = video
    ? [withAudio ? 'video/webm;codecs=vp8,opus' : 'video/webm;codecs=vp8', 'video/webm', 'video/mp4']
    : ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4']
  return types.find(type => MediaRecorder.isTypeSupported(type))
}

interface Segment {
  source: CaptureSource
  recorder: MediaRecorder
  timer: number
  stop: () => void
  trackId: string
  seq: number
}

interface Chunk {
  trackId: string
  source: CaptureSource
  offsetMs: number
  durationMs: number
  seq: number
  blob: Blob
}

export class ConferenceCapture {
  private readonly startAt = performance.now()
  private readonly segments = new Map<string, Segment>()
  private readonly uploads = new Set<Promise<void>>()
  private readonly queue = new Map<string, Chunk[]>()
  private readonly uploadErrors = new Map<string, string>()
  private readonly retries = new Map<string, number>()
  private finalDuration?: number
  private savedChunks = 0
  private stopping = false
  private failed = false
  private cancelled = false
  private flushing?: Set<string>

  constructor(readonly id: string) {}

  update(sources: CaptureSource[]) {
    if (this.stopping) return
    const wanted = new Map(sources.map(source => [source.key, source]))
    for (const [key, segment] of this.segments) {
      const next = wanted.get(key)?.tracks
      const current = segment.source.tracks
      // A source whose tracks were replaced needs a new file: appending a
      // different codec/device into the same WebM would corrupt it.
      if (next?.length !== current.length || current.some((track, i) => track !== next[i])) this.stopSegment(key)
    }
    for (const source of wanted.values()) {
      if (this.segments.has(source.key) || !source.tracks.some(track => track.readyState === 'live')) continue
      try { this.startSegment(source) } catch { this.failed = true }
    }
  }

  private elapsed() { return Math.round(performance.now() - this.startAt) }

  private startSegment(source: CaptureSource) {
    const offsetMs = this.elapsed()
    if (offsetMs >= maxCaptureMs) return
    const tracks = source.tracks.filter(track => track.readyState === 'live')
    if (tracks.length === 0) return
    const video = tracks.some(track => track.kind === 'video')
    const mimeType = recorderMime(video, tracks.some(track => track.kind === 'audio'))
    if (!mimeType) throw new Error('Браузер не поддерживает запись')
    const recorder = new MediaRecorder(new MediaStream(tracks), {
      mimeType,
      ...(video ? { videoBitsPerSecond: 1_800_000 } : { audioBitsPerSecond: 64_000 }),
    })
    const trackId = crypto.randomUUID()
    let seq = 0
    const done = new Promise<void>(resolve => {
      recorder.onstop = () => { resolve() }
      recorder.onerror = () => { this.failed = true; resolve() }
    })
    recorder.ondataavailable = ({ data }) => {
      if (!data.size || this.cancelled) return
      const current = Math.min(this.elapsed(), maxCaptureMs)
      this.enqueue({
        trackId, source, seq: seq++, offsetMs,
        durationMs: Math.max(1, current - offsetMs),
        blob: new Blob([data], { type: recorder.mimeType.split(';')[0] }),
      })
    }
    // start(chunkMs) makes the recorder emit a self-contained slice that can
    // be appended without re-muxing the whole file.
    recorder.start(chunkMs)
    this.track(done)
    const stop = () => {
      if (recorder.state !== 'inactive') recorder.stop()
    }
    const timer = window.setTimeout(() => {
      this.stopSegment(source.key)
    }, maxCaptureMs - offsetMs)
    this.segments.set(source.key, { source, recorder, timer, stop, trackId, seq })
  }

  private stopSegment(key: string) {
    const segment = this.segments.get(key)
    if (!segment) return
    window.clearTimeout(segment.timer)
    this.segments.delete(key)
    segment.stop()
  }

  private track(task: Promise<void>) {
    this.uploads.add(task)
    void task.finally(() => this.uploads.delete(task))
  }

  private enqueue(chunk: Chunk) {
    const list = this.queue.get(chunk.trackId) ?? []
    list.push(chunk)
    this.queue.set(chunk.trackId, list)
    this.flush(chunk.trackId)
  }

  // Chunks for one track are uploaded strictly in order: the server appends
  // to a single file and rejects a gap, so parallel requests would race.
  private flush(trackId: string) {
    const list = this.queue.get(trackId)
    if (!list?.length) return
    this.flushing ??= new Set()
    if (this.flushing.has(trackId)) return
    this.flushing.add(trackId)
    const task = (async () => {
      try {
        while (list.length) {
          const chunk = list[0]
          try {
            await conferenceArchive.upload(this.id, chunk.trackId, chunk.source, chunk.offsetMs, chunk.durationMs, chunk.seq, chunk.blob)
            list.shift()
            this.savedChunks++
            this.uploadErrors.delete(chunk.trackId)
          } catch (failure) {
            if (failure instanceof Error) this.uploadErrors.set(chunk.trackId, failure.message)
            const attempts = (this.retries.get(chunk.trackId) ?? 0) + 1
            this.retries.set(chunk.trackId, attempts)
            if (attempts >= 3) return
            await new Promise(resolve => setTimeout(resolve, 500 * attempts))
          }
        }
      } finally {
        this.flushing?.delete(trackId)
        if (!list.length) this.queue.delete(trackId)
      }
    })()
    this.track(task)
  }

  async finish() {
    if (!this.stopping) {
      this.stopping = true
      this.finalDuration = Math.max(1, Math.min(maxCaptureMs, this.elapsed()))
      for (const key of this.segments.keys()) this.stopSegment(key)
    }
    while (this.uploads.size) await Promise.all(this.uploads)
    // Retry anything left behind by transient failures before giving up.
    for (const trackId of [...this.queue.keys()]) {
      this.retries.delete(trackId)
      this.flush(trackId)
    }
    while (this.uploads.size) await Promise.all(this.uploads)
    if (this.queue.size) {
      const reason = this.uploadErrors.values().next().value
      throw new Error(reason ?? 'Не удалось загрузить все дорожки. Повторите сохранение.')
    }
    if (!this.savedChunks) throw new Error('В записи нет дорожек')
    await conferenceArchive.finish(this.id, this.finalDuration!)
    return this.failed
  }

  async cancel() {
    this.cancelled = true
    this.stopping = true
    for (const key of this.segments.keys()) this.stopSegment(key)
    this.queue.clear()
    this.uploadErrors.clear()
    await conferenceArchive.cancel(this.id)
  }
}
