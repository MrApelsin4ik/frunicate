import { ApiError } from '../api/client'

export type TrackKind = 'audio' | 'camera' | 'screen' | 'broadcast'
export interface RecordingTrack {
  id: string
  username: string
  displayName: string
  kind: TrackKind
  offsetMs: number
  durationMs: number
  mime: string
}
export interface RecordingSummary {
  id: string
  startedAt: number
  durationMs: number
  canShare?: boolean
}
export interface Recording extends RecordingSummary {
  name: string
  ownerUsername?: string
  tracks: RecordingTrack[]
}
export type Layout = 'grid' | 'speaker' | 'screen' | 'solo'
export interface LayoutPreference {
  layout: Layout
  includeChat: boolean
}
export interface MixBody {
  layout: Layout
  voices?: string[]
  chat?: { offsetMs: number; name: string; text: string }[]
}

export interface ConferenceEntry {
  room: string
  name: string
  personalName: string
  lastJoinedAt: number
  owner: boolean
  hasChat: boolean
  canInvite: boolean
  participants: { username: string; displayName: string; owner: boolean }[]
  recordings: RecordingSummary[]
}
export interface CaptureSource {
  key: string
  username: string
  kind: TrackKind
  tracks: MediaStreamTrack[]
}

async function request<T>(url: string, init?: RequestInit, as: 'json' | 'blob' = 'json'): Promise<T> {
  const response = await fetch(url, init)
  if (!response.ok) {
    // An error body is always JSON, even for a request that expects a blob.
    const failure = await response.json().catch(() => null)
    throw new ApiError(response.status, failure?.error ?? 'Не удалось выполнить запрос')
  }
  if (response.status === 204) return undefined as T
  if (as === 'blob') return response.blob() as Promise<T>
  return response.json() as Promise<T>
}

function json(method: string, body: unknown): RequestInit {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }
}

const roomRecording = (room: string) => `/api/conferences/${encodeURIComponent(room)}/recording`
const item = (id: string) => `/api/conference-recordings/${encodeURIComponent(id)}`

export const conferenceArchive = {
  history: () => request<ConferenceEntry[]>('/api/conference-history'),
  rename: (room: string, name: string) =>
    request<void>(`/api/conference-history/${encodeURIComponent(room)}/name`, json('PUT', { name })),
  invite: (room: string, password: string, lifetime?: number) =>
    request<{ token: string; expiresAt?: number }>(`/api/conference-history/${encodeURIComponent(room)}/invite`,
      json('POST', { password, lifetime })),
  openInvite: (token: string, password?: string) =>
    request<{ room: string; ticket: string }>('/api/conference-invites/open', json('POST', { token, password })),
  status: (room: string) => request<{ active: boolean; canRecord: boolean; canStop: boolean; shouldFinish: boolean }>(roomRecording(room)),
  stop: (room: string) => request<void>(roomRecording(room) + '/stop', { method: 'POST' }),
  start: (room: string) => request<RecordingSummary>(roomRecording(room), { method: 'POST' }),
  /**
   * Creates a server-side recording from a locally captured one. The tracks are
   * then uploaded through `upload` and the recording is closed with `finish`,
   * exactly like a live capture.
   */
  importLocal: (room: string, title: string, sourceStartedAt: number) =>
    request<RecordingSummary>(roomRecording(room) + '/import', json('POST', { title, sourceStartedAt })),
  finish: (id: string, durationMs: number) => request<void>(`${item(id)}/finish`, json('POST', { durationMs })),
  heartbeat: (id: string) => request<void>(`${item(id)}/heartbeat`, { method: 'POST' }),
  cancel: (id: string) => request<void>(item(id), { method: 'DELETE' }),
  deleteSaved: (id: string) => request<void>(item(id) + '/saved', { method: 'DELETE' }),
  upload: (recordingID: string, id: string, source: CaptureSource, offsetMs: number, durationMs: number, seq: number, blob: Blob) => {
    const query = new URLSearchParams({ username: source.username, kind: source.kind, offsetMs: String(offsetMs), durationMs: String(durationMs), seq: String(seq) })
    return request<void>(`${item(recordingID)}/tracks/${id}?${query}`,
      { method: 'PUT', headers: { 'Content-Type': blob.type }, body: blob })
  },
  get: (id: string) => request<Recording>(item(id)),
  /**
   * Server-side mix. The server composites the stored tracks once and caches
   * the file, so downloading does not replay the recording in real time
   * (a 2h conference used to take 2h to export).
   *
   * The chat is passed in the body rather than the query: it can be long, and
   * it is already decrypted in the browser (the server never needs the key).
   */
  mix: (id: string, body: MixBody) => request<Blob>(`${item(id)}/mix`, json('POST', body), 'blob'),
  /** Same export for a shared link, authorised by the recording cookie. */
  publicMix: (id: string, body: MixBody) =>
    request<Blob>(`/api/public/recording-media/${encodeURIComponent(id)}/mix`, json('POST', body), 'blob'),
  share: (id: string, password: string, lifetime: number) =>
    request<{ token: string; expiresAt: number }>(`${item(id)}/links`, json('POST', { password, lifetime })),
  public: (key: string, password?: string) =>
    request<Recording>('/api/public/recordings/open', json('POST', { token: key, password })),
  trackURL: (id: string, track: string) => `${item(id)}/tracks/${encodeURIComponent(track)}`,
  publicTrackURL: (id: string, track: string) =>
    `/api/public/recording-media/${encodeURIComponent(id)}/tracks/${encodeURIComponent(track)}`,
}

export function recordingTime(seconds: number): string {
  const minutes = Math.floor(seconds / 60)
  return `${minutes}:${String(Math.floor(seconds % 60)).padStart(2, '0')}`
}
