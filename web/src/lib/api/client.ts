export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message)
  }
}

export interface UserView {
  username: string
  displayName: string
  isAdmin: boolean
  avatar: string
  publicKey: string
  settings: Record<string, unknown>
  email: string
  emailVerified: boolean
  twoFactorEnabled: boolean
  chatTwoFactorEnabled: boolean
  verificationChannel: 'email' | 'chat'
  avatars: string[]
  totpEnabled: boolean
  bio: string
}

export interface TwoFactorRequired {
  twoFactorRequired: true
  challenge: string
  totp?: boolean
  method: TwoFactorMethod
  emailAvailable: boolean
  chatAvailable: boolean
}

export type SecurityAction = 'email-link' | 'email-unlink' | 'email-factor' | 'chat-factor' | 'totp-enable' | 'totp-disable' |
  'passkey-add' | 'passkey-remove' | 'verification-channel'
export type SecurityMethod = 'password' | 'totp' | 'email'

export type TwoFactorMethod = 'totp' | 'email' | 'chat'

export interface TOTPSetupView {
  secret: string
  otpauthUrl: string
}

export interface PasskeyView {
  id: number
  name: string
  createdAt: string
  lastUsedAt?: string
}

export interface BotView {
  id: number
  username: string
  displayName: string
  createdAt: string
}

export interface StorageUsage {
  totalBytes: number
  measuredAt: number
  partial: boolean
  items: { kind: 'attachments' | 'recordings' | 'postgres' | 'sqlite' | 'backups' | 'cache' | 'other'; bytes: number | null }[]
}

export interface StorageQuotaSettings {
  enabled: boolean
  limitMiB: number
}

export interface SmtpConfigView {
  host: string
  port: number
  username: string
  from: string
  fromName: string
  useTls: boolean
  configured: boolean
  hasPassword: boolean
}

export interface SmtpConfigUpdate {
  host: string
  port: number
  username: string
  password: string
  from: string
  fromName: string
  useTls: boolean
}

export type DeviceKind = 'laptop' | 'smartphone' | 'tablet'

export interface SessionView {
  id: string
  createdAt: string
  lastActiveAt: string
  device: string
  deviceKind?: DeviceKind
  ip: string
  city: string
  current: boolean
}

export interface ContactView {
  username: string
  displayName: string
  avatar: string
  avatars: string[]
  publicKey: string
  unreadCount: number
  isBot?: boolean
  bio?: string
  // Binary online/offline snapshot at fetch time -- see presence.svelte.ts.
  // No "last seen": server intentionally only tracks "has an open chat
  // WebSocket right now", nothing more.
  online?: boolean
}

export interface UserSearchResult {
  username: string
  displayName: string
  avatar: string
  isBot?: boolean
}

export interface ChatMessageView {
  id: number
  from: string
  to: string
  ciphertext: string
  nonce: string
  createdAt: string
}

export interface AndroidRelease {
  versionCode: number
  versionName: string
  publishedAt: string
  size: number
  sha256: string
  url: string
  blocked?: boolean
}

export type ChatType = 'direct_cloud' | 'direct_secret' | 'conference' | 'group' | 'saved' | 'channel' | 'service'
// The type param POST /api/chats accepts -- direct chats only. A conference
// chat is created implicitly by joining a room (see
// api.chats.getOrJoinConference); a group is created via api.groups.create.
export type DirectChatType = 'direct_cloud' | 'direct_secret'

export interface ChatPeer {
  username: string
  displayName: string
  avatar: string
  avatars: string[]
  publicKey: string
  isBot?: boolean
  bio?: string
  // See ContactView.online -- same field, same "no last-seen" boundary.
  online?: boolean
}

export interface ChatMemberView {
  username: string
  displayName: string
  avatar: string
  avatars: string[]
  role: string
}

export interface ChatLastMessagePreview {
  id: number
  viewLimited?: boolean
  from: string
  createdAt: string
  text?: string
  ciphertext?: string
  nonce?: string
}

export type DirectCallState = 'ringing' | 'accepted' | 'declined' | 'missed' | 'busy' | 'cancelled' | 'ended'
export type DirectCallAction = 'accept' | 'decline' | 'cancel' | 'end'

export interface DirectCallView {
  id: string
  chatId: number
  roomCode?: string
  state: DirectCallState
  reason?: string
  outgoing: boolean
  peer: string
  name: string
  avatar?: string
  expiresAt: number
}

export type GeoPoint = { lat: number; lng: number }
export type GeoPayload = GeoPoint | { ciphertext: string; nonce: string }
export type LiveGeoOptions = { durationMs?: number; devices: string[]; allDevices: boolean; showDevices: boolean }
export type GeoDevice = { id: string; name: string; icon: string }
export type LiveGeoShare = { chatId: number; messageId: number; secret: boolean; active: boolean; showDevices: boolean; expiresAt?: number }
export type GeoDeviceFix = GeoPayload & { deviceId?: string; name?: string; icon?: string; deviceKind?: DeviceKind; latest: boolean }

export interface SavedGif {
  id: number
  name: string
  credit?: string
}

export interface StickerItem {
  id: string
  label: string
  mime: string
}

export interface StickerPack {
  code: string
  title: string
  owned: boolean
  installed: boolean
  attribution?: string
  stickers: StickerItem[]
}

export interface ChatTopic {
  id: number
  title: string
  general: boolean
  closed: boolean
  unreadCount: number
  preview?: string
  lastMessageId?: number
}

export interface ChatSummary {
  topicsEnabled?: boolean
  id: number
  type: ChatType
  title: string
  conferenceRoomCode: string
  createdAt: string
  unreadCount: number
  peer?: ChatPeer
  autoDeleteSeconds: number
  lastMessage?: ChatLastMessagePreview
  background?: string
  // Self's role in a channel chat ('owner' | 'admin' | 'member') -- only
  // populated for type 'channel', since that's the only type where role
  // gates anything client-side sees (posting permission).
  role?: string
  // AO: position among this account's pinned chats (lower sorts first) --
  // undefined means not pinned. Server-synced (chat_members.pin_order), not
  // device-local, so it follows the account across devices like Telegram.
  pinOrder?: number
  folderPins?: Record<string, number>
  archived?: boolean
  markedUnread?: boolean
  mutedUntil?: number
}

// Cloud messages come back already-decrypted (text); secret messages come
// back as ciphertext/nonce for the client to decrypt itself -- see
// CloudCipher on the server and e2e.ts here. A deleted message is simply
// gone (hard-deleted server-side), never sent back at all.
export interface ReactionView {
  emoji: string
  usernames: string[]
}

// Poll votes and checklist state live outside the message's ciphertext
// (see message_poll_votes/message_checklist_state server-side) so any chat
// member can vote/check, not just the message's author.
export type InteractionKind = 'poll' | 'checklist'
export type InteractionPolicy = {
  kind: InteractionKind
  allowOthers: boolean
  allowAdd?: boolean
  claimedAdds?: number[]
  allowForward: boolean
  anonymous?: boolean
  multiple?: boolean
  keys: number[]
  forwarded?: boolean
  source?: number
  canAct?: boolean
}

export interface InteractionPerson {
  username: string
  name: string
  avatar?: string
}

export interface PollVoteView {
  optionIndex: number
  usernames: string[]
  people?: InteractionPerson[]
  count?: number
  self?: boolean
}

export type ChecklistAddition = { key: number; text?: string; ciphertext?: string; nonce?: string }

export interface ChecklistStateView {
  itemIndex: number
  checkedBy: string
  person?: InteractionPerson
}

// D.3: view-once messages -- server-tracked metadata alongside the message
// (like pollVotes/checklistState), not part of the encrypted envelope,
// since the server needs to enforce the view/time budget itself.
export interface ViewOnceView {
  maxViews?: number
  seconds?: number
  views: number
  firstViewedAt?: number
  unavailable?: boolean
}

export type MessageSearchFilters = { chat?: number; sender?: string; start?: number; end?: number; kind?: string }

function searchParams(filters: MessageSearchFilters) {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(filters)) if (value) params.set(key, String(value))
  return params
}

export interface MessageSearchHit {
  from?: string
  kinds?: string[]
  topicId?: number
  id: number
  chatId: number
  text: string
  createdAt: string
  rank: number
}

export interface ChatEnvelopeMessageView {
  topicId?: number
  personalPin?: boolean
  id: number
  chatId: number
  from: string
  to: string
  text?: string
  ciphertext?: string
  nonce?: string
  createdAt: string
  editedAt?: string
  replyToId?: number | null
  reactions?: ReactionView[]
  pollVotes?: PollVoteView[]
  pollVoterCount?: number
  checklistState?: ChecklistStateView[]
  checklistAdditions?: ChecklistAddition[]
  interaction?: InteractionPolicy
  viewOnce?: ViewOnceView
}

export interface UserSummary {
  username: string
  displayName: string
  isAdmin: boolean
  createdAt: string
}

export interface InviteView {
  token: string
  createdAt: string
  expiresAt: string | null
  usedAt: string | null
  usedBy: number | null
  maxUses: number
  useCount: number
}

async function checkOk(res: Response) {
  if (res.status === 426 && res.headers.get('X-Frunicate-Update-Required') === '1') {
    window.location.replace('/android?required=1')
  }
  if (res.ok) return
  let message = res.statusText
  try {
    const body = await res.json()
    if (body?.error) message = body.error
  } catch {
    // response body wasn't JSON -- fall back to statusText
  }
  throw new ApiError(res.status, message)
}

function securityHeaders(token: string) {
  return { 'X-Security-Confirmation': token }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
    credentials: 'same-origin',
  })
  await checkOk(res)
  if (res.status === 204) return undefined as T
  return (await res.json()) as T
}

export function stickerUrl(code: string, id: string) {
  return `/api/sticker-packs/${encodeURIComponent(code)}/stickers/${encodeURIComponent(id)}`
}

export function savedGifUrl(id: number) {
  return `/api/saved-gifs/${id}`
}

function liveGeoUrl(share: Pick<LiveGeoShare, 'chatId' | 'messageId'>) {
  return `/api/chats/${share.chatId}/messages/${share.messageId}/live-location`
}

export interface MapPlace {
  name: string
  address?: string
  lat: number
  lng: number
}

export const api = {
  chatFolders: {
    load: () => request<import('../stores/customFolders.svelte').CustomFolder[] | null>('/api/me/chat-folders'),
    save: (data: string) => request<void>('/api/me/chat-folders', { method: 'PUT', body: data }),
  },
  searchPlaces: (query: string, signal?: AbortSignal) =>
    request<MapPlace[]>('/api/map/search', { method: 'POST', body: JSON.stringify({ query }), signal }),
  liveGeo: {
    active: () => request<LiveGeoShare[]>('/api/live-location/active'),
    devices: () => request<GeoDevice[]>('/api/live-location/devices'),
    profile: (device: GeoDevice) => request<GeoDevice>('/api/live-location/devices', { method: 'PUT', body: JSON.stringify(device) }),
    create: (share: LiveGeoShare, options: Omit<LiveGeoOptions, 'durationMs'>, point: GeoPayload, expiresAt?: number) =>
      request<void>(liveGeoUrl(share), { method: 'POST', body: JSON.stringify({ ...options, ...point, expiresAt }) }),
    update: (share: LiveGeoShare, point: GeoPayload) =>
      request<void>(liveGeoUrl(share), { method: 'PATCH', body: JSON.stringify(point) }),
    get: (chatId: number, messageId: number, signal?: AbortSignal) =>
      request<{ active: boolean; showDevices: boolean; points: GeoDeviceFix[] }>(liveGeoUrl({ chatId, messageId }), { signal }),
    stop: (chatId: number, messageId: number) =>
      request<void>(liveGeoUrl({ chatId, messageId }), { method: 'DELETE' }),
  },
  gifs: {
    list: () => request<SavedGif[]>('/api/saved-gifs'),
    save: (blob: Blob, name: string, credit = '') =>
      request<SavedGif>(`/api/saved-gifs?${new URLSearchParams({ name, credit })}`, {
        method: 'POST', body: blob, headers: { 'Content-Type': 'image/gif' },
      }),
    remove: (id: number) => request<void>(savedGifUrl(id), { method: 'DELETE' }),
    async file(item: SavedGif) {
      const response = await fetch(savedGifUrl(item.id))
      await checkOk(response)
      return new File([await response.blob()], item.name.replace(/\.gif$/i, '') + '.gif', { type: 'image/gif' })
    },
  },
  stickers: {
    list: () => request<StickerPack[]>('/api/sticker-packs'),
    get: (code: string) => request<StickerPack>(`/api/sticker-packs/${encodeURIComponent(code)}`),
    create: (title: string) => request<StickerPack>('/api/sticker-packs', {
      method: 'POST', body: JSON.stringify({ title }),
    }),
    install: (code: string, installed: boolean) => request<StickerPack>(`/api/sticker-packs/${encodeURIComponent(code)}/installed`, {
      method: 'PUT', body: JSON.stringify({ installed }),
    }),
    upload: (code: string, file: File, label: string) => request<StickerItem>(
      `/api/sticker-packs/${encodeURIComponent(code)}/stickers?label=${encodeURIComponent(label)}`,
      { method: 'POST', headers: { 'Content-Type': 'application/octet-stream' }, body: file },
    ),
    remove: (code: string, id: string) => request<void>(stickerUrl(code, id), { method: 'DELETE' }),
  },

  registrationStatus: () => request<{ open: boolean }>('/api/registration-status'),

  register: (body: { username: string; password: string; displayName?: string }) =>
    request<UserView>('/api/register', { method: 'POST', body: JSON.stringify(body) }),

  registerWithToken: (token: string, body: { username: string; password: string; displayName?: string }) =>
    request<UserView>(`/api/register/${encodeURIComponent(token)}`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  login: (body: { username: string; password: string }) =>
    request<UserView | TwoFactorRequired>('/api/login', { method: 'POST', body: JSON.stringify(body) }),

  requestTwoFactorCode: (challenge: string, method: 'email' | 'chat') =>
    request<void>('/api/login/2fa/code', { method: 'POST', body: JSON.stringify({ challenge, method }) }),

  loginTwoFactor: (challenge: string, code: string, method: TwoFactorMethod) =>
    request<UserView>('/api/login/2fa', { method: 'POST', body: JSON.stringify({ challenge, code, method }) }),

  // Passkeys (H20). Login is discoverable/passwordless -- begin needs no
  // username, the browser prompts for whichever passkey it knows for this
  // site. See lib/webauthn.ts for the ArrayBuffer<->base64url conversion
  // these options/credential payloads need on the way in and out.
  loginPasskeyBegin: () => request<{ token: string; options: unknown }>('/api/login/passkey/begin', { method: 'POST' }),
  loginPasskeyFinish: (token: string, credential: unknown) =>
    request<UserView>('/api/login/passkey/finish', { method: 'POST', body: JSON.stringify({ token, credential }) }),

  logout: (signal?: AbortSignal) => request<void>('/api/logout', { method: 'POST', signal }),

  me: (signal?: AbortSignal) => request<UserView>('/api/me', { signal, cache: 'no-store' }),

  updateSettings: (settings: Record<string, unknown>) =>
    request<UserView>('/api/me/settings', { method: 'PUT', body: JSON.stringify({ settings }) }),

  updateProfile: (body: { displayName?: string; avatar?: string; bio?: string }) =>
    request<UserView>('/api/me/profile', { method: 'PUT', body: JSON.stringify(body) }),

  updateAvatars: (avatars: string[]) =>
    request<UserView>('/api/me/avatars', { method: 'PUT', body: JSON.stringify({ avatars }) }),

  ice: (room: string) => request<{ iceServers: RTCIceServer[] }>('/api/ice?room=' + encodeURIComponent(room)),

  setPublicKey: (publicKey: string) =>
    request<void>('/api/me/public-key', { method: 'PUT', body: JSON.stringify({ publicKey }) }),

  sessions: {
    list: () => request<SessionView[]>('/api/me/sessions'),
    revoke: (id: string) => request<void>(`/api/me/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    revokeOthers: () => request<void>('/api/me/sessions/revoke-others', { method: 'POST' }),
  },

  chat: {
    contacts: () => request<ContactView[]>('/api/chat/contacts'),
    searchUsers: (q: string) => request<UserSearchResult[]>(`/api/chat/users/search?q=${encodeURIComponent(q)}`),
    commonGroups: (username: string) =>
      request<{ id: number; type: string; title: string }[]>(`/api/chat/users/${encodeURIComponent(username)}/common-groups`),
    addContact: (username: string) =>
      request<ContactView>('/api/chat/contacts', { method: 'POST', body: JSON.stringify({ username }) }),
    removeContact: (username: string) =>
      request<void>(`/api/chat/contacts/${encodeURIComponent(username)}`, { method: 'DELETE' }),
    messages: (username: string, before?: number) =>
      request<ChatMessageView[]>(
        `/api/chat/messages/${encodeURIComponent(username)}${before ? `?before=${before}` : ''}`,
      ),
    send: (to: string, ciphertext: string, nonce: string) =>
      request<ChatMessageView>('/api/chat/messages', { method: 'POST', body: JSON.stringify({ to, ciphertext, nonce }) }),

    attachmentLimit: () => request<{ maxBytes: number; chunkBytes: number }>('/api/chat/attachment-limit'),

    listBlocked: () => request<string[]>('/api/chat/blocked'),
    block: (username: string) => request<void>(`/api/chat/blocked/${encodeURIComponent(username)}`, { method: 'POST' }),
    unblock: (username: string) =>
      request<void>(`/api/chat/blocked/${encodeURIComponent(username)}`, { method: 'DELETE' }),

    // For a secret chat `bytes` is already E2E ciphertext (client-side
    // encrypted); for a cloud chat it's plaintext -- the server encrypts it
    // at rest with CloudCipher, same split as message text. See
    // chatStore.sendFiles, which picks the right shape based on chat.type.
    uploadAttachment: async (chatId: number, bytes: ArrayBuffer): Promise<{ id: number; size: number; createdAt: string }> => {
      const res = await fetch(`/api/chat/attachments?chatId=${chatId}`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/octet-stream' },
        body: bytes,
      })
      await checkOk(res)
      return res.json()
    },

    // Chunked-upload alternative to uploadAttachment, for files past the
    // admin-configured chunk size (attachmentLimit().chunkBytes) -- see
    // chatStore's uploadBytes, which picks between the two.
    initAttachmentUpload: (chatId: number) =>
      request<{ id: number }>(`/api/chat/attachments/init?chatId=${chatId}`, { method: 'POST' }),

    uploadAttachmentChunk: async (id: number, bytes: ArrayBuffer): Promise<void> => {
      const res = await fetch(`/api/chat/attachments/${id}/chunk`, {
        method: 'PUT',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/octet-stream' },
        body: bytes,
      })
      await checkOk(res)
    },

    completeAttachmentUpload: (id: number) =>
      request<{ id: number; size: number; createdAt: string }>(`/api/chat/attachments/${id}/complete`, {
        method: 'POST',
      }),
    cancelAttachmentUpload: (id: number) =>
      request<void>(`/api/chat/attachments/${id}/upload`, { method: 'DELETE' }),

    downloadAttachment: async (id: number, signal?: AbortSignal): Promise<ArrayBuffer> => {
      const res = await fetch(`/api/chat/attachments/${id}`, { credentials: 'same-origin', signal })
      await checkOk(res)
      return res.arrayBuffer()
    },
  },

  chats: {
    list: () => request<ChatSummary[]>('/api/chats'),
    create: (username: string, type: DirectChatType) =>
      request<ChatSummary>('/api/chats', { method: 'POST', body: JSON.stringify({ username, type }) }),
    conferenceChat: (roomCode: string) =>
      request<ChatSummary>(`/api/conference-chats/${encodeURIComponent(roomCode)}`),
    getOrCreateSaved: () => request<ChatSummary>('/api/chats/saved'),
    remove: (chatId: number) => request<void>(`/api/chats/${chatId}`, { method: 'DELETE' }),
    rename: (chatId: number, title: string) =>
      request<{ title: string }>(`/api/chats/${chatId}/title`, { method: 'PATCH', body: JSON.stringify({ title }) }),
    clear: (chatId: number) => request<void>(`/api/chats/${chatId}/clear`, { method: 'POST' }),
    setAutoDelete: (chatId: number, seconds: number) =>
      request<{ seconds: number }>(`/api/chats/${chatId}/auto-delete`, {
        method: 'PUT',
        body: JSON.stringify({ seconds }),
      }),
    setBackground: (chatId: number, background: string) =>
      request<{ background: string }>(`/api/chats/${chatId}/background`, {
        method: 'PUT',
        body: JSON.stringify({ background }),
      }),
    setPin: (chatId: number, pinned: boolean, folder: string) =>
      request<void>(`/api/chats/${chatId}/pin?folder=${encodeURIComponent(folder)}`, { method: pinned ? 'POST' : 'DELETE' }),
    reorderPinned: (chatIds: number[], folder: string) =>
      request<void>('/api/chats/pinned-order', { method: 'PUT', body: JSON.stringify({ chatIds, folder }) }),
    setArchived: (chatId: number, archived: boolean) =>
      request<void>(`/api/chats/${chatId}/archive`, { method: 'PUT', body: JSON.stringify({ archived }) }),
    setMarkedUnread: (chatId: number, unread: boolean) =>
      request<void>(`/api/chats/${chatId}/unread`, { method: 'PUT', body: JSON.stringify({ unread }) }),
    setMuted: (chatId: number, mutedUntil: number, importing = false) =>
      request<{ mutedUntil: number }>(`/api/chats/${chatId}/mute`, {
        method: 'PUT', body: JSON.stringify({ mutedUntil, import: importing }),
      }),
    topics: (chatId: number) => request<ChatTopic[]>(`/api/chats/${chatId}/topics`),
    changeTopic: (chatId: number, body: { title?: string; enable?: boolean; closed?: boolean }, topicId?: number) =>
      request<ChatTopic[]>(`/api/chats/${chatId}/topics${topicId ? `/${topicId}` : ''}`, {
        method: topicId ? 'PUT' : 'POST', body: JSON.stringify(body),
      }),
    readTopic: (chatId: number, topicId: number, through: number) =>
      request<void>(`/api/chats/${chatId}/topics/${topicId}`, { method: 'PUT', body: JSON.stringify({ through }) }),
    messages: (chatId: number, before?: number, topicId?: number, peek?: number | true) => {
      const params = new URLSearchParams()
      if (before) params.set('before', String(before))
      if (topicId) params.set('topic', String(topicId))
      if (peek) params.set('peek', '1')
      if (typeof peek === 'number') params.set('limit', String(peek))
      return request<ChatEnvelopeMessageView[]>(`/api/chats/${chatId}/messages${params.size ? '?' + params : ''}`)
    },
    secretSearchHistory: (signal: AbortSignal, before?: number, filters: MessageSearchFilters = {}) => {
      const params = searchParams({ ...filters, kind: undefined })
      if (before) params.set('before', String(before))
      return request<(Pick<MessageSearchHit, 'id' | 'chatId' | 'createdAt' | 'from' | 'topicId'> & { ciphertext: string; nonce: string })[]>(
        `/api/message-search/secret?${params}`, { signal })
    },
    searchAllMessages: (query: string, signal: AbortSignal, filters: MessageSearchFilters = {}) => {
      const params = searchParams(filters)
      params.set('q', query)
      return request<MessageSearchHit[]>(`/api/message-search?${params}`, { signal })
    },
    searchMessages: (chatId: number, query: string, topicId?: number, signal?: AbortSignal) =>
      request<ChatEnvelopeMessageView[]>(`/api/chats/${chatId}/messages/search?q=${encodeURIComponent(query)}${topicId ? `&topic=${topicId}` : ''}`, { signal }),
    // Cloud chats send {text}; secret chats send {ciphertext, nonce} -- see
    // chatStore.send, which picks the right shape based on the chat's type.
    send: (
      chatId: number,
      body: ({ text: string } | { ciphertext: string; nonce: string }) & {
        replyToId?: number
        viewOnce?: { maxViews?: number; seconds?: number; attachmentIds?: number[] }
        deferredRecipientKey?: string
        topicId?: number
        interaction?: InteractionPolicy
      },
    ) => request<ChatEnvelopeMessageView>(`/api/chats/${chatId}/messages`, { method: 'POST', body: JSON.stringify(body) }),
    viewMessage: (chatId: number, messageId: number) =>
      request<{ deleted: boolean; granted?: boolean; openUntil?: number; viewOnce?: ViewOnceView; message?: ChatEnvelopeMessageView }>(`/api/chats/${chatId}/messages/${messageId}/view`, { method: 'POST' }),
    addReaction: (chatId: number, messageId: number, emoji: string) =>
      request<void>(`/api/chats/${chatId}/messages/${messageId}/reactions`, { method: 'POST', body: JSON.stringify({ emoji }) }),
    removeReaction: (chatId: number, messageId: number, emoji: string) =>
      request<void>(`/api/chats/${chatId}/messages/${messageId}/reactions/${encodeURIComponent(emoji)}`, { method: 'DELETE' }),
    interactionState: (chatId: number, messageId: number) =>
      request<Pick<ChatEnvelopeMessageView, 'interaction' | 'pollVotes' | 'pollVoterCount' | 'checklistState' | 'checklistAdditions'>>(
        `/api/chats/${chatId}/messages/${messageId}/interaction`),
    votePoll: (chatId: number, messageId: number, optionIndex: number, multiple: boolean) =>
      request<void>(`/api/chats/${chatId}/messages/${messageId}/poll/vote`, {
        method: 'POST',
        body: JSON.stringify({ optionIndex, multiple }),
      }),
    appendChecklistItem: (chatId: number, messageId: number, item: { text: string } | { ciphertext: string; nonce: string }) =>
      request<void>(`/api/chats/${chatId}/messages/${messageId}/checklist/items`, { method: 'POST', body: JSON.stringify(item) }),
    toggleChecklistItem: (chatId: number, messageId: number, itemIndex: number) =>
      request<{ checked: boolean } | undefined>(`/api/chats/${chatId}/messages/${messageId}/checklist/toggle`, {
        method: 'POST',
        body: JSON.stringify({ itemIndex }),
      }),
    editMessage: (chatId: number, messageId: number, body: ({ text: string } | { ciphertext: string; nonce: string }) & { interaction?: InteractionPolicy }) =>
      request<ChatEnvelopeMessageView>(`/api/chats/${chatId}/messages/${messageId}`, {
        method: 'PATCH',
        body: JSON.stringify(body),
      }),
    deleteMessage: (chatId: number, messageId: number) =>
      request<{ lastMessage: ChatLastMessagePreview | null }>(`/api/chats/${chatId}/messages/${messageId}?preview=1`, { method: 'DELETE' }),
    pinned: (chatId: number, topicId?: number) =>
      request<ChatEnvelopeMessageView[]>(`/api/chats/${chatId}/pinned${topicId ? `?topic=${topicId}` : ''}`),
    pinMessage: (chatId: number, messageId: number, personal: boolean) =>
      request<void>(`/api/chats/${chatId}/messages/${messageId}/pin${personal ? '?scope=me' : ''}`, { method: 'POST' }),
    unpinMessage: (chatId: number, messageId: number, personal: boolean) =>
      request<void>(`/api/chats/${chatId}/messages/${messageId}/pin${personal ? '?scope=me' : ''}`, { method: 'DELETE' }),
    listMembers: (chatId: number) => request<ChatMemberView[]>(`/api/chats/${chatId}/members`),
    addMember: (chatId: number, username: string) =>
      request<ChatMemberView>(`/api/chats/${chatId}/members`, { method: 'POST', body: JSON.stringify({ username }) }),
    removeMember: (chatId: number, username: string) =>
      request<void>(`/api/chats/${chatId}/members/${encodeURIComponent(username)}`, { method: 'DELETE' }),
    setMemberRole: (chatId: number, username: string, role: 'admin' | 'member') =>
      request<ChatMemberView>(`/api/chats/${chatId}/members/${encodeURIComponent(username)}/role`, {
        method: 'PUT',
        body: JSON.stringify({ role }),
      }),
  },

  groups: {
    create: (title: string, usernames: string[]) =>
      request<ChatSummary>('/api/groups', { method: 'POST', body: JSON.stringify({ title, usernames }) }),
  },

  channels: {
    create: (title: string, usernames: string[]) =>
      request<ChatSummary>('/api/channels', { method: 'POST', body: JSON.stringify({ title, usernames }) }),
  },

  calls: {
    start: (username: string) =>
      request<DirectCallView>('/api/calls', { method: 'POST', body: JSON.stringify({ username }) }),
    active: () => request<DirectCallView | undefined>('/api/calls/active'),
    change: (id: string, action: DirectCallAction) => request<DirectCallView>(`/api/calls/${encodeURIComponent(id)}`, {
      method: 'PUT', body: JSON.stringify({ action }),
    }),
  },

  admin: {
    androidReleases: () => request<AndroidRelease[]>('/api/admin/android/releases'),
    setAndroidReleaseBlocked: (versionCode: number, blocked: boolean) =>
      request<void>(`/api/admin/android/releases/${versionCode}`, { method: 'PUT', body: JSON.stringify({ blocked }) }),
    getStorage: () => request<StorageUsage>('/api/admin/storage'),
    getStorageQuota: () => request<StorageQuotaSettings>('/api/admin/storage/quota'),
    saveStorageQuota: (settings: StorageQuotaSettings) =>
      request<StorageQuotaSettings>('/api/admin/storage/quota', { method: 'PUT', body: JSON.stringify(settings) }),
    getRegistration: () => request<{ open: boolean }>('/api/admin/registration'),
    setRegistration: (open: boolean) =>
      request<{ open: boolean }>('/api/admin/registration', { method: 'PUT', body: JSON.stringify({ open }) }),
    listInvites: () => request<InviteView[]>('/api/admin/invites'),
    createInvite: (ttlSeconds = 0, maxUses = 1) =>
      request<{ token: string }>('/api/admin/invites', {
        method: 'POST',
        body: JSON.stringify({ ttlSeconds, maxUses }),
      }),
    revokeInvite: (token: string) =>
      request<void>(`/api/admin/invites/${encodeURIComponent(token)}`, { method: 'DELETE' }),
    listUsers: () => request<UserSummary[]>('/api/admin/users'),
    getMaxIdleRooms: () => request<{ maxIdleRooms: number }>('/api/admin/settings/max-idle-rooms'),
    setMaxIdleRooms: (maxIdleRooms: number) =>
      request<{ maxIdleRooms: number }>('/api/admin/settings/max-idle-rooms', {
        method: 'PUT',
        body: JSON.stringify({ maxIdleRooms }),
      }),
    getMaxAttachmentSize: () => request<{ maxAttachmentSizeMB: number }>('/api/admin/settings/max-attachment-size'),
    setMaxAttachmentSize: (maxAttachmentSizeMB: number) =>
      request<{ maxAttachmentSizeMB: number }>('/api/admin/settings/max-attachment-size', {
        method: 'PUT',
        body: JSON.stringify({ maxAttachmentSizeMB }),
      }),
    getChunkSize: () => request<{ chunkSizeMB: number }>('/api/admin/settings/attachment-chunk-size'),
    setChunkSize: (chunkSizeMB: number) =>
      request<{ chunkSizeMB: number }>('/api/admin/settings/attachment-chunk-size', {
        method: 'PUT',
        body: JSON.stringify({ chunkSizeMB }),
      }),
    getBroadcastEgress: () => request<{
      mbps: number
      bytesPerSec: number
      measuredMbps?: number
      profiles: { id: string; label: string; mbps: number }[]
    }>('/api/admin/settings/broadcast-egress'),
    setBroadcastEgress: (mbps: number) =>
      request<{ mbps: number; bytesPerSec: number }>('/api/admin/settings/broadcast-egress', {
        method: 'PUT',
        body: JSON.stringify({ mbps }),
      }),
    getSmtpConfig: () => request<SmtpConfigView>('/api/admin/settings/smtp'),
    setSmtpConfig: (body: SmtpConfigUpdate) =>
      request<void>('/api/admin/settings/smtp', { method: 'PUT', body: JSON.stringify(body) }),
    testSmtpConfig: (to?: string) =>
      request<void>('/api/admin/settings/smtp/test', { method: 'POST', body: JSON.stringify({ to }) }),
    bots: {
      list: () => request<BotView[]>('/api/admin/bots'),
      create: (username: string, displayName: string) =>
        request<BotView & { token: string }>('/api/admin/bots', {
          method: 'POST',
          body: JSON.stringify({ username, displayName }),
        }),
      remove: (id: number) => request<void>(`/api/admin/bots/${id}`, { method: 'DELETE' }),
      regenerateToken: (id: number) => request<{ token: string }>(`/api/admin/bots/${id}/regenerate-token`, { method: 'POST' }),
    },
  },

  forgotPassword: (username: string) =>
    request<void>('/api/forgot-password', { method: 'POST', body: JSON.stringify({ username }) }),
  resetPassword: (body: { username: string; code: string; newPassword: string }) =>
    request<void>('/api/reset-password', { method: 'POST', body: JSON.stringify(body) }),

  changePassword: (currentPassword: string, newPassword: string) =>
    request<void>('/api/me/password', { method: 'PUT', body: JSON.stringify({ currentPassword, newPassword }) }),

  securityConfirmation: {
    begin: (action: SecurityAction, password: string) =>
      request<{ token: string; method: SecurityMethod }>('/api/me/security-confirmation', { method: 'POST', body: JSON.stringify({ action, password }) }),
    verify: (token: string, code: string) =>
      request<void>('/api/me/security-confirmation/verify', { method: 'POST', body: JSON.stringify({ token, code }) }),
  },

  email: {
    requestLink: (email: string, grant: string) =>
      request<void>('/api/me/email/request-link', { method: 'POST', body: JSON.stringify({ email }), headers: securityHeaders(grant) }),
    confirmLink: (code: string, grant: string) =>
      request<UserView>('/api/me/email/confirm-link', { method: 'POST', body: JSON.stringify({ code }), headers: securityHeaders(grant) }),
    unlink: (grant: string) => request<UserView>('/api/me/email', { method: 'DELETE', headers: securityHeaders(grant) }),
  },

  setTwoFactor: (enabled: boolean, grant: string) =>
    request<UserView>('/api/me/2fa', { method: 'PUT', body: JSON.stringify({ enabled }), headers: securityHeaders(grant) }),
  setChatTwoFactor: (enabled: boolean, grant: string) =>
    request<UserView>('/api/me/2fa/chat', { method: 'PUT', body: JSON.stringify({ enabled }), headers: securityHeaders(grant) }),

  totp: {
    setup: (grant: string) => request<TOTPSetupView>('/api/me/2fa/totp/setup', { method: 'POST', headers: securityHeaders(grant) }),
    confirm: (code: string, grant: string) =>
      request<UserView>('/api/me/2fa/totp/confirm', { method: 'POST', body: JSON.stringify({ code }), headers: securityHeaders(grant) }),
    disable: (grant: string) => request<UserView>('/api/me/2fa/totp', { method: 'DELETE', headers: securityHeaders(grant) }),
  },

  verificationChannel: {
    request: (channel: 'email' | 'chat', grant: string) =>
      request<void>('/api/me/verification-channel/request', { method: 'POST', body: JSON.stringify({ channel }), headers: securityHeaders(grant) }),
    confirm: (code: string, grant: string) =>
      request<UserView>('/api/me/verification-channel/confirm', { method: 'POST', body: JSON.stringify({ code }), headers: securityHeaders(grant) }),
  },

  passkeys: {
    list: () => request<PasskeyView[]>('/api/me/passkeys'),
    registerBegin: (grant: string) =>
      request<{ token: string; options: unknown }>('/api/me/passkeys/register/begin', { method: 'POST', headers: securityHeaders(grant) }),
    registerFinish: (token: string, name: string, credential: unknown, grant: string) =>
      request<void>('/api/me/passkeys/register/finish', { method: 'POST', body: JSON.stringify({ token, name, credential }), headers: securityHeaders(grant) }),
    remove: (id: number, grant: string) => request<void>(`/api/me/passkeys/${id}`, { method: 'DELETE', headers: securityHeaders(grant) }),
  },
}
