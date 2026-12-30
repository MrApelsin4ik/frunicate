/**
 * Local conference recording.
 *
 * The recording is written on the participant's own device, not on the server:
 * the same per-source MediaRecorder chunks the server-side recorder uses are
 * kept in IndexedDB together with a manifest. A finished local recording can
 * later be uploaded into the conference recording centre, where it is treated
 * exactly like a server recording (per-source download, interactive playback,
 * layout choice).
 *
 * The format is intentionally the same track model the server uses, so the
 * import path is a plain upload rather than a conversion.
 */

export interface LocalTrack {
  id: string
  username: string
  displayName: string
  kind: 'audio' | 'camera' | 'screen' | 'broadcast'
  offsetMs: number
  durationMs: number
  mime: string
}

export interface LocalRecording {
  id: string
  room: string
  title: string
  startedAt: number
  durationMs: number
  /** 'recording' while capture is running, 'ready' once finished. */
  status: 'recording' | 'ready'
  tracks: LocalTrack[]
}

const DB_NAME = 'frunicate-local-recordings'
const DB_VERSION = 1
const STORE = 'recordings'
const CHUNKS = 'chunks'

function openDatabase(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, DB_VERSION)
    request.onupgradeneeded = () => {
      const db = request.result
      if (!db.objectStoreNames.contains(STORE)) db.createObjectStore(STORE, { keyPath: 'id' })
      // Chunks are keyed by `${recordingId}:${trackId}:${seq}` so they can be
      // written in arrival order and read back sorted.
      if (!db.objectStoreNames.contains(CHUNKS)) db.createObjectStore(CHUNKS)
    }
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => reject(request.error ?? new Error('Не удалось открыть хранилище записей'))
  })
}

function tx<T>(db: IDBDatabase, store: string, mode: IDBTransactionMode,
  run: (store: IDBObjectStore) => IDBRequest<T> | void): Promise<T> {
  return new Promise((resolve, reject) => {
    const transaction = db.transaction(store, mode)
    const objectStore = transaction.objectStore(store)
    let result: T
    const request = run(objectStore)
    if (request) request.onsuccess = () => { result = request.result }
    transaction.oncomplete = () => resolve(result)
    transaction.onerror = () => reject(transaction.error ?? new Error('Ошибка хранилища записей'))
    transaction.onabort = () => reject(transaction.error ?? new Error('Ошибка хранилища записей'))
  })
}

const chunkKey = (recordingId: string, trackId: string, seq: number) =>
  `${recordingId}:${trackId}:${String(seq).padStart(8, '0')}`

export async function saveLocalManifest(recording: LocalRecording): Promise<void> {
  const db = await openDatabase()
  try {
    await tx(db, STORE, 'readwrite', store => store.put(recording))
  } finally {
    db.close()
  }
}

export async function appendLocalChunk(recordingId: string, trackId: string, seq: number, blob: Blob): Promise<void> {
  const db = await openDatabase()
  try {
    await tx(db, CHUNKS, 'readwrite', store => store.put(blob, chunkKey(recordingId, trackId, seq)))
  } finally {
    db.close()
  }
}

export async function listLocalRecordings(): Promise<LocalRecording[]> {
  const db = await openDatabase()
  try {
    const all = await tx<LocalRecording[]>(db, STORE, 'readonly', store => store.getAll())
    return (all ?? []).sort((a, b) => b.startedAt - a.startedAt)
  } finally {
    db.close()
  }
}

/** Reads a track's chunks back in order and joins them into one blob. */
export async function readLocalTrack(recordingId: string, trackId: string): Promise<Blob | undefined> {
  const db = await openDatabase()
  try {
    const range = IDBKeyRange.bound(
      `${recordingId}:${trackId}:`,
      `${recordingId}:${trackId}:\uffff`,
    )
    const blobs = await tx<Blob[]>(db, CHUNKS, 'readonly', store => store.getAll(range))
    if (!blobs?.length) return undefined
    return new Blob(blobs, { type: blobs[0].type })
  } finally {
    db.close()
  }
}

export async function deleteLocalRecording(recordingId: string): Promise<void> {
  const db = await openDatabase()
  try {
    await tx(db, STORE, 'readwrite', store => store.delete(recordingId))
    // Chunks share a prefix, so they are removed by cursor rather than by key.
    await new Promise<void>((resolve, reject) => {
      const transaction = db.transaction(CHUNKS, 'readwrite')
      const cursorRequest = transaction.objectStore(CHUNKS).openCursor(
        IDBKeyRange.bound(`${recordingId}:`, `${recordingId}:\uffff`),
      )
      cursorRequest.onsuccess = () => {
        const cursor = cursorRequest.result
        if (!cursor) return
        cursor.delete()
        cursor.continue()
      }
      transaction.oncomplete = () => resolve()
      transaction.onerror = () => reject(transaction.error ?? new Error('Ошибка очистки'))
    })
  } finally {
    db.close()
  }
}

/** Rough size of a recording, for the storage list. */
export async function localRecordingSize(recording: LocalRecording): Promise<number> {
  let total = 0
  for (const track of recording.tracks) {
    const blob = await readLocalTrack(recording.id, track.id)
    total += blob?.size ?? 0
  }
  return total
}

export function formatLocalSize(bytes: number): string {
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} КБ`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} МБ`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} ГБ`
}
