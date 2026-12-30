import {
  appendLocalChunk, deleteLocalRecording, saveLocalManifest,
  type LocalRecording, type LocalTrack,
} from './localRecording'
import { maxCaptureMs, recorderMime } from './capture'
import type { CaptureSource } from './archive'

const chunkMs = 5_000

interface Segment {
  source: CaptureSource
  recorder: MediaRecorder
  trackId: string
  seq: number
  offsetMs: number
  timer: number
}

/**
 * Records a conference onto the local device.
 *
 * Mirrors the server-side recorder's capture logic (one MediaRecorder per
 * source, 5s slices, offsets relative to the start) but writes chunks into
 * IndexedDB instead of uploading them. The resulting manifest uses the same
 * track model as the server, so importing is a plain upload, not a conversion.
 */
export class LocalCapture {
  private readonly startAt = performance.now()
  private readonly segments = new Map<string, Segment>()
  private readonly writes = new Set<Promise<void>>()
  private manifest: LocalRecording
  private stopping = false
  private cancelled = false
  private failed = false
  private finalDuration = 0

  constructor(
    readonly id: string,
    private readonly room: string,
    private readonly title: string,
  ) {
    this.manifest = {
      id, room, title, startedAt: Date.now(), durationMs: 0, status: 'recording', tracks: [],
    }
  }

  /** Persists the initial manifest so a crash still leaves a recoverable entry. */
  async begin(): Promise<void> {
    await saveLocalManifest(this.manifest)
  }

  update(sources: CaptureSource[]) {
    if (this.stopping) return
    const wanted = new Map(sources.map(source => [source.key, source]))
    for (const [key, segment] of this.segments) {
      const next = wanted.get(key)?.tracks
      const current = segment.source.tracks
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
    if (!tracks.length) return
    const video = tracks.some(track => track.kind === 'video')
    const mimeType = recorderMime(video, tracks.some(track => track.kind === 'audio'))
    if (!mimeType) throw new Error('Браузер не поддерживает запись')
    const recorder = new MediaRecorder(new MediaStream(tracks), {
      mimeType,
      ...(video ? { videoBitsPerSecond: 1_800_000 } : { audioBitsPerSecond: 64_000 }),
    })
    const trackId = crypto.randomUUID()
    const entry: LocalTrack = {
      id: trackId,
      username: source.username,
      // The local manifest stores usernames; the recording centre resolves
      // display names for its own account when the recording is imported.
      displayName: source.username,
      kind: source.kind,
      offsetMs,
      durationMs: 1,
      mime: recorder.mimeType.split(';')[0],
    }
    this.manifest.tracks.push(entry)
    let seq = 0
    recorder.ondataavailable = ({ data }) => {
      if (!data.size || this.cancelled) return
      const chunkSeq = seq++
      entry.durationMs = Math.max(1, Math.min(this.elapsed(), maxCaptureMs) - offsetMs)
      const write = appendLocalChunk(this.id, trackId, chunkSeq, data)
        .catch(() => { this.failed = true })
      this.writes.add(write)
      void write.finally(() => this.writes.delete(write))
    }
    recorder.start(chunkMs)
    const timer = window.setTimeout(() => this.stopSegment(source.key), maxCaptureMs - offsetMs)
    this.segments.set(source.key, { source, recorder, trackId, seq, offsetMs, timer })
  }

  private stopSegment(key: string) {
    const segment = this.segments.get(key)
    if (!segment) return
    window.clearTimeout(segment.timer)
    this.segments.delete(key)
    if (segment.recorder.state !== 'inactive') segment.recorder.stop()
  }

  async finish(): Promise<{ recording: LocalRecording; failed: boolean }> {
    if (!this.stopping) {
      this.stopping = true
      this.finalDuration = Math.max(1, Math.min(maxCaptureMs, this.elapsed()))
      for (const key of this.segments.keys()) this.stopSegment(key)
    }
    // MediaRecorder emits its last slice asynchronously after stop().
    await new Promise(resolve => setTimeout(resolve, 250))
    while (this.writes.size) await Promise.all([...this.writes])
    this.manifest = {
      ...this.manifest,
      durationMs: this.finalDuration,
      status: 'ready',
      tracks: this.manifest.tracks.filter(track => track.durationMs > 0),
    }
    await saveLocalManifest(this.manifest)
    if (!this.manifest.tracks.length) {
      await deleteLocalRecording(this.id).catch(() => {})
      throw new Error('В записи нет дорожек')
    }
    return { recording: this.manifest, failed: this.failed }
  }

  async cancel(): Promise<void> {
    this.cancelled = true
    this.stopping = true
    for (const key of this.segments.keys()) this.stopSegment(key)
    await deleteLocalRecording(this.id).catch(() => {})
  }
}
