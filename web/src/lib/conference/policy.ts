import { ApiError } from '../api/client'

export const conferenceRight = {
  microphone: 1 << 0,
  camera: 1 << 1,
  screen: 1 << 2,
  startRecording: 1 << 3,
  stopRecording: 1 << 4,
  broadcast: 1 << 5,
  chat: 1 << 6,
}

export const conferencePermissions = [
  { right: conferenceRight.microphone, label: 'Включать микрофон' },
  { right: conferenceRight.camera, label: 'Включать камеру' },
  { right: conferenceRight.screen, label: 'Демонстрировать экран' },
  { right: conferenceRight.startRecording, label: 'Начинать запись' },
  { right: conferenceRight.stopRecording, label: 'Останавливать запись' },
  { right: conferenceRight.broadcast, label: 'Запускать трансляцию OBS' },
  { right: conferenceRight.chat, label: 'Писать в чате' },
]

export interface ConferenceSettings {
  defaultRights: number
  broadcastLimit: number
  suppressOtherVideo: boolean
  /** Owner-run conferences: allow peer-to-peer broadcasting at all. */
  p2pBroadcast: boolean
  /** Owner's ceiling for every participant (they may go lower, not higher). */
  p2pMaxHeight: number
  p2pMaxFps: number
  /** Owner-run conferences: allow recording onto a participant's device. */
  localRecording: boolean
}

export interface ParticipantRights {
  rights: number
  custom: boolean
}

export interface ConferencePolicy extends ConferenceSettings {
  limited: boolean
  canManage: boolean
  title: string
  rights: number
  /**
   * Resolved ceiling for this participant. An equal conference allows the
   * technical maximum; an owner-run one only what the owner enabled.
   */
  p2pAllowed: boolean
  p2pLimitHeight: number
  p2pLimitFps: number
  /** Always true in an equal conference, otherwise whatever the owner chose. */
  localRecordingAllowed: boolean
  members?: Record<string, ParticipantRights>
}

/** Height/fps bounds shared with the server. */
export const P2P_HEIGHTS = [360, 480, 720, 1080, 1440, 2160] as const
export const P2P_FPS = [5, 10, 15, 24, 30, 60] as const
export const P2P_MAX_HEIGHT = 2160
export const P2P_MAX_FPS = 60

async function update(path: string, body: unknown): Promise<ConferencePolicy> {
  const response = await fetch(path, {
    method: 'PUT', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!response.ok) {
    const { error } = await response.json().catch(() => ({}))
    throw new ApiError(response.status, error || 'Не удалось изменить настройки конференции')
  }
  return response.json()
}

const resource = (room: string) => `/api/conferences/${encodeURIComponent(room)}/settings`
export const conferencePolicyAPI = {
  save: (room: string, settings: ConferenceSettings) => update(resource(room), settings),
  rename: (room: string, title: string) => update(resource(room) + '/name', { title }),
  participant: (room: string, username: string, rights: number | null) =>
    update(`${resource(room)}/participants/${encodeURIComponent(username)}`, { rights }),
}
