import { conferenceArchive } from './archive'
import { readLocalTrack, type LocalRecording } from './localRecording'

/** Matches the server's MaxChunkSize (16 MiB) with headroom. */
const uploadChunkBytes = 8 * 1024 * 1024

/**
 * Uploads a locally captured recording into the conference recording centre.
 *
 * The server exposes the same start/track/finish flow the live recorder uses,
 * so this is a straight upload: each track's stored chunks are concatenated and
 * sliced into order-preserving pieces (the server appends to one file and
 * rejects gaps), then the recording is closed.
 */
export async function importLocalRecording(
  recording: LocalRecording,
  onProgress?: (fraction: number) => void,
): Promise<void> {
  if (!recording.tracks.length) throw new Error('В записи нет дорожек')
  const started = await conferenceArchive.importLocal(
    recording.room, recording.title, recording.startedAt,
  )
  let uploaded = 0
  const totalTracks = recording.tracks.length

  for (const track of recording.tracks) {
    const blob = await readLocalTrack(recording.id, track.id)
    if (!blob || !blob.size) continue
    let seq = 0
    for (let offset = 0; offset < blob.size; offset += uploadChunkBytes) {
      const piece = blob.slice(offset, Math.min(offset + uploadChunkBytes, blob.size))
      // A source with no offset in the local manifest would confuse the
      // timeline, so default to the track's own start.
      await conferenceArchive.upload(
        started.id, track.id,
        { key: track.id, username: track.username, kind: track.kind, tracks: [] },
        track.offsetMs, track.durationMs, seq, piece,
      )
      seq++
    }
    uploaded++
    onProgress?.(uploaded / totalTracks)
  }

  await conferenceArchive.finish(started.id, Math.max(1, recording.durationMs))
}
