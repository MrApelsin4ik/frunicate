import { customFolders } from './customFolders.svelte'
import { androidChatCache, isConnectionError, MAX_CACHED_FILE_BYTES } from '../androidChatCache'
import { androidRequest, isAndroidApp } from '../android'
// Chat state: contact list (with unread counts), decrypted message cache
// per conversation, and the live-delivery WebSocket. Decryption happens
// here (not in components) so a message only ever gets decrypted once,
// right after it arrives, and every view just reads plaintext off this
// store.
//
// Two parallel systems coexist here on purpose (Phase A of the chat
// rework): the original username-addressed API (contacts, messagesByUser)
// is now internally just "the secret chat with that person" and still
// backs attachments, which aren't chat-aware yet. The newer chat-addressed
// API (chats, messagesByChat) is what powers actual cloud vs secret
// selection. They'll merge once attachments move onto the chat model too.
import { matchMessageSearch } from '../messageSearch'
import type { ContourPoint } from '../media/videoContour'
import {
  api,
  ApiError,
  type ChatEnvelopeMessageView,
  type ChatMessageView,
  type ChatSummary,
  type ChatLastMessagePreview,
  type GeoPayload,
  type GeoPoint,
  type LiveGeoOptions,
  type MessageSearchHit,
  type MessageSearchFilters,
  type ChatTopic,
  type StickerPack,
  type DirectCallView,
  type DirectCallState,
  type StickerItem,
  stickerUrl,
  type ChecklistStateView,
  type InteractionPolicy,
  type ContactView,
  type DirectChatType,
  type PollVoteView,
  type ReactionView,
  type ViewOnceView,
} from '../api/client'
import { authStore } from './auth.svelte'
import { decryptFile, decryptMessage, decryptNativeLocation, encryptFile, encryptMessage, ensureKeyPair, liveLocationKey } from '../crypto/e2e'
import { toastStore } from './toast.svelte'
import { notificationPrefs } from './notificationPrefs.svelte'
import { mutedChats } from './mutedChats.svelte'
import { router } from './router.svelte'
import { directCallStore } from './incomingCall.svelte'
import { presenceStore } from './presence.svelte'

// An album message is a normal encrypted (or, for cloud chats, plaintext)
// text message whose body is this JSON envelope instead of prose -- each
// attachment's bytes are uploaded (and downloaded) separately, this just
// carries the metadata needed to find and decrypt/render them, in the order
// they were attached. Filename/mime type/nonce never touch the server in
// plaintext outside a secret chat's E2E envelope (cloud chats already trust
// the server with content, same as their message text).
export interface FileEnvelope {
  attachmentId: number
  filename: string
  mimeType: string
  size: number
  // Present for secret-chat attachments (client-side E2E, one AES-GCM nonce
  // per file); absent for cloud-chat attachments, which the server encrypts
  // at rest itself and transparently decrypts again on download.
  nonce?: string
  // Set for a voice message or a round "video circle" -- same attachment
  // pipeline as any other file, just a different player in the bubble (see
  // AttachmentBubble). Absent for a plain file/image/video attachment.
  kind?: 'voice' | 'video-circle' | 'sticker'
  contour?: ContourPoint[]
  stickerSource?: 'twemoji'
  // Recording length in whole seconds, set alongside kind.
  duration?: number
}

// Poll/checklist envelopes carry the question/options/items (content, part
// of the message's ciphertext like anything else) but not who voted or
// what's checked -- that's server-tracked metadata (message_poll_votes/
// message_checklist_state) merged in separately by decryptEnvelope, since
// anyone in the chat can vote/check, not just the message's author.
export interface PollMessage {
  question: string
  options: string[]
  multiple: boolean
  votes: PollVoteView[]
  voterCount?: number
  anonymous?: boolean
}

export interface ChecklistMessage {
  baseItems?: string[]
  additionKeys?: number[]
  title: string
  items: string[]
  announceChanges: boolean
  state: ChecklistStateView[]
}

export interface LocationMessage {
  lat: number
  lng: number
  label?: string
  // X: live-sharing -- the sender's coordinates get updated in place (via
  // editMessage, see updateLiveLocation below) until expiresAt, instead of
  // being a one-shot snapshot. `live` stays true even after expiry so the
  // UI can show "sharing ended" rather than silently reverting to a plain
  // pin -- expiresAt having passed is what actually freezes it.
  live?: boolean
  managed?: boolean
  expiresAt?: number
}

type PhoneCallNote = { state: DirectCallState; duration: number }

export function phoneCallLabel(note: PhoneCallNote, outgoing: boolean) {
  if (note.state === 'missed') return 'Пропущенный звонок'
  if (note.state === 'declined') return 'Отклонённый звонок'
  if (note.state === 'busy') return 'Собеседник занят'
  if (note.state === 'cancelled') return 'Отменённый звонок'
  const direction = outgoing ? 'Исходящий звонок' : 'Входящий звонок'
  const seconds = Math.max(0, Math.round(note.duration))
  const duration = `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
  return `${direction} · ${duration}`
}

export interface DecryptedMessage {
  interaction?: InteractionPolicy
  phoneCall?: PhoneCallNote
  topicId?: number
  personalPin?: boolean
  id: number
  from: string
  to: string
  text: string
  files?: FileEnvelope[]
  caption?: string
  createdAt: string
  editedAt?: string
  // Set when this message is a forward -- the original sender's display
  // name (never their username, see privacyPrefs), or undefined if the
  // forwarder chose to hide who it's from.
  forwardedFrom?: string
  replyToId?: number
  replyQuote?: string
  reactions?: ReactionView[]
  poll?: PollMessage
  checklist?: ChecklistMessage
  location?: LocationMessage
  // Set when the sender marked this message sensitive -- see vault.svelte.ts.
  // Masked in the UI until the local vault password is entered.
  sensitive?: boolean
  // Set for a synthetic chat-event announcement (pin/auto-delete-enabled/etc,
  // T/V) -- rendered centered and muted, no bubble/avatar/reactions/menu,
  // like a date divider. Still an ordinary message row server-side (sent by
  // whoever triggered the event), just flagged for special rendering.
  system?: boolean
  otpExpiresAt?: number
  // D.3: view-once media -- present only for messages sent with a view/time
  // budget. Server-tracked (see attachSharedState), not part of the
  // encrypted envelope.
  viewOnce?: ViewOnceView
  // AK: media spoiler -- blurred until tapped to reveal, same
  // revealedSpoilerMessageIds set the text spoiler (D.1) uses.
  spoiler?: boolean
  // AA: "suggest an avatar" -- sent as its own message (see
  // sendAvatarSuggestion) rather than silently changing anything; the
  // recipient sees a preview and an explicit "use this" button that adds it
  // to *their own* avatars list (authStore.updateAvatars), never replacing
  // their current one automatically.
  avatarSuggestion?: FileEnvelope
}

// Parses a message body as an envelope: an attachment album (current
// 'album' shape, or the older single-file 'file' shape from before albums
// existed), a forward (see chatStore.forwardMessage), or one of the H2
// structured message types (poll/checklist/location). Anything else is
// just plain text, not an envelope.
function parseEnvelope(text: string, allowPhoneCall = false): {
  phoneCall?: PhoneCallNote
  files?: FileEnvelope[]
  caption?: string
  replyQuote?: string
  text?: string
  forwardedFrom?: string
  sensitive?: boolean
  poll?: PollMessage
  checklist?: ChecklistMessage
  location?: LocationMessage
  system?: boolean
  otpExpiresAt?: number
  spoiler?: boolean
  avatarSuggestion?: FileEnvelope
} {
  try {
    const parsed = JSON.parse(text)
    const replyQuote = typeof parsed?.replyQuote === 'string' ? parsed.replyQuote.slice(0, 512) : undefined
    if (parsed?.type === 'quoted-reply' && typeof parsed.text === 'string') {
      return { text: parsed.text, replyQuote, sensitive: parsed.sensitive === true }
    }
    if (parsed && parsed.type === 'album' && Array.isArray(parsed.files)) {
      return {
        files: parsed.files,
        replyQuote,
        caption: typeof parsed.caption === 'string' ? parsed.caption : undefined,
        sensitive: parsed.sensitive === true,
        spoiler: parsed.spoiler === true,
      }
    }
    if (parsed && parsed.type === 'file' && typeof parsed.attachmentId === 'number') {
      const { attachmentId, filename, mimeType, size, nonce, kind, duration } = parsed
      return { files: [{ attachmentId, filename, mimeType, size, nonce, kind, duration }] }
    }
    if (parsed && parsed.type === 'avatar-suggestion' && typeof parsed.attachmentId === 'number') {
      const { attachmentId, filename, mimeType, size, nonce } = parsed
      return { avatarSuggestion: { attachmentId, filename, mimeType, size, nonce } }
    }
    if (parsed && parsed.type === 'forward' && typeof parsed.inner === 'string') {
      // Current shape: the original message's own envelope (or plain text),
      // forwarded verbatim -- re-parse it so media/location/poll/checklist
      // survive the forward, not just plain text.
      const forwardedFrom = typeof parsed.from === 'string' ? parsed.from : undefined
      const innerParsed = parseEnvelope(parsed.inner)
      return { ...innerParsed, text: innerParsed.text ?? parsed.inner, forwardedFrom }
    }
    if (parsed && parsed.type === 'forward' && typeof parsed.text === 'string') {
      // Legacy shape from before forwarding preserved structure -- text-only,
      // kept so already-sent forwards still render.
      return { text: parsed.text, forwardedFrom: typeof parsed.from === 'string' ? parsed.from : undefined }
    }
    if (parsed && parsed.type === 'sensitive' && typeof parsed.text === 'string') {
      return { text: parsed.text, sensitive: true }
    }
    if (parsed && parsed.type === 'poll' && typeof parsed.question === 'string' && Array.isArray(parsed.options)) {
      return { poll: { question: parsed.question, options: parsed.options, multiple: !!parsed.multiple, anonymous: parsed.anonymous === true, votes: [] } }
    }
    if (parsed && parsed.type === 'checklist' && typeof parsed.title === 'string' && Array.isArray(parsed.items)) {
      return { checklist: { title: parsed.title, items: parsed.items, announceChanges: parsed.announceChanges === true, state: [] } }
    }
    if (parsed && parsed.type === 'location' && typeof parsed.lat === 'number' && typeof parsed.lng === 'number') {
      return {
        location: {
          lat: parsed.lat,
          lng: parsed.lng,
          label: typeof parsed.label === 'string' ? parsed.label : undefined,
          live: parsed.live === true,
          managed: parsed.managed === true,
          expiresAt: typeof parsed.expiresAt === 'number' ? parsed.expiresAt : undefined,
        },
      }
    }
    if (allowPhoneCall && parsed?.type === 'phone-call' &&
        ['declined', 'missed', 'busy', 'cancelled', 'ended'].includes(parsed.state) &&
        typeof parsed.duration === 'number' && Number.isFinite(parsed.duration)) {
      const phoneCall: PhoneCallNote = { state: parsed.state, duration: parsed.duration }
      return { phoneCall, text: 'Звонок', system: true }
    }
    if (parsed?.type === 'service-otp') {
      return { text: parsed.text, system: true, otpExpiresAt: Number(parsed.expiresAt) || 0 }
    }
    if (parsed && parsed.type === 'system' && typeof parsed.text === 'string') {
      return { text: parsed.text, system: true }
    }
  } catch {
    // plain text message, not an envelope
  }
  return {}
}

// X: same preview-format bug as ChatStore.previewLabel above, but for
// already-decrypted live messages (a fresh push, or a toast) rather than
// the raw envelope text loaded at chat-list time -- poll/checklist/location
// fell through to the raw JSON `text` here too. Mirrors pinnedSummary() in
// ChatView.svelte (kept separate on purpose, see previewLabel's comment).
function messagePreviewText(m: DecryptedMessage): string {
  if (m.otpExpiresAt != null) return 'Код входа в Frunicate'
  if (m.viewOnce) return "Сообщение с ограниченным просмотром"
  // J23: sensitive envelopes decrypt to the real text in m.text (the vault
  // mask only hides it in the message bubble), so without this case a
  // sensitive message's real content leaked straight into the sidebar
  // preview and toast notifications -- worse than the plain "sensitive"
  // JSON leak this preview already guards poll/checklist/location against.
  if (m.sensitive) return '🔒 Скрытое сообщение'
  if (m.poll) return `Опрос — ${m.poll.question}`
  if (m.checklist) return `Чеклист — ${m.checklist.title}`
  if (m.location) return '📍 Геопозиция'
  if (m.files?.length) {
    if (m.files.length === 1 && m.files[0].kind === 'sticker') return 'Стикер'
    if (m.files.length === 1 && !m.caption && m.files[0].kind === 'voice') return '🎤 Голосовое сообщение'
    if (m.files.length === 1 && !m.caption && m.files[0].kind === 'video-circle') return '⭕ Видеосообщение'
    return m.files.length > 1
      ? `📎 ${m.files.length} файла(ов)${m.caption ? `: ${m.caption}` : ''}`
      : `📎 ${m.caption || m.files[0].filename}`
  }
  return m.text
}

type ViewBudget = { maxViews?: number; seconds?: number; attachmentIds?: number[] }

interface SecretOutboxItem {
  chatId: number
  recipient: string
  deferredRecipientKey: string
  ciphertext: string
  nonce: string
  replyToId?: number
  viewOnce?: ViewBudget
  interaction?: InteractionPolicy
  createdAt: number
  error?: string
}

interface SecretOutbox {
  items: SecretOutboxItem[]
  reminders: string[]
}

const OUTBOX_STORAGE_PREFIX = 'p2pcalls:secret-outbox:'

type TimelinePart = 'messages' | 'pins'
type TimelineSnapshot = { items: DecryptedMessage[]; loadedAt: number }
type TimelineScope = {
  chatId: number
  snapshots: Partial<Record<TimelinePart, TimelineSnapshot>>
}

const TIMELINE_CACHE_TTL_MS = 20_000
const TIMELINE_CACHE_SCOPES = 16
const TIMELINE_PUSH_EVENTS = new Set([
  'chat-message', 'chat-message-edited', 'chat-message-deleted', 'chat-cleared', 'chat-deleted',
  'chat-message-pinned', 'chat-message-unpinned', 'chat-reaction-changed',
  'chat-poll-vote-changed', 'chat-checklist-changed', 'chat-topics-changed',
])

function canCacheChat(chat: ChatSummary) {
  return chat.type !== 'direct_secret' && chat.type !== 'service' && !chat.autoDeleteSeconds
}

function canCacheMessage(message: Pick<DecryptedMessage, 'sensitive' | 'otpExpiresAt' | 'viewOnce' | 'location'>) {
  return !message.sensitive && message.otpExpiresAt == null && !message.viewOnce && !message.location?.live
}

class ChatStore {
  contacts = $state<ContactView[]>([])
  contactsLoaded = $state(false)
  messagesByUser = $state<Record<string, DecryptedMessage[]>>({})
  // Which conversation is currently open on screen -- a live push for this
  // user doesn't bump their unread badge (the thread already shows it).
  activeUsername = $state<string | undefined>(undefined)
  activeTopicId: number | undefined = $state()
  topicsByChat: Record<number, ChatTopic[]> = $state({})
  private topicLoads = new Map<number, number>()

  topicForChat(chatId: number) {
    return this.activeChatId === chatId ? this.activeTopicId : undefined
  }

  private applyTopics(chatId: number, topics: ChatTopic[]) {
    this.topicsByChat[chatId] = topics
    const chat = this.chats.find((item) => item.id === chatId)
    if (chat) {
      chat.topicsEnabled = topics.length > 0
      if (chat.topicsEnabled) chat.unreadCount = topics.reduce((total, topic) => total + topic.unreadCount, 0)
    }
  }

  async loadTopics(chatId: number) {
    const request = (this.topicLoads.get(chatId) ?? 0) + 1
    this.topicLoads.set(chatId, request)
    const key = 'topics:' + chatId
    if (isAndroidApp && !this.topicsByChat[chatId]) {
      const cached = await androidChatCache.read<ChatTopic[]>(key)
      if (cached && this.topicLoads.get(chatId) === request) this.applyTopics(chatId, cached)
    }
    if (isAndroidApp && authStore.offline && this.topicsByChat[chatId]) return
    try {
      const topics = await api.chats.topics(chatId)
      if (this.topicLoads.get(chatId) !== request) return
      this.applyTopics(chatId, topics)
      if (isAndroidApp && this.chats.some(chat => chat.id === chatId && canCacheChat(chat))) {
        void androidChatCache.write(key, topics.map(({ preview, ...topic }) => topic), chatId)
      }
    } catch (error) {
      if (!isAndroidApp || !this.topicsByChat[chatId] || !isConnectionError(error)) throw error
    }
  }

  async changeTopic(chatId: number, body: { title?: string; enable?: boolean; closed?: boolean }, topicId?: number) {
    const topics = await api.chats.changeTopic(chatId, body, topicId)
    this.invalidateTimeline(chatId)
    this.applyTopics(chatId, topics)
  }

  private async markTopicRead(chatId: number, topicId: number, messageId: number) {
    if (this.activeChatId !== chatId || this.activeTopicId !== topicId ||
        document.visibilityState !== 'visible' || !messageId) return
    await api.chats.readTopic(chatId, topicId, messageId)
    await this.loadTopics(chatId)
  }

  async markChatRead(chat: ChatSummary) {
    if (chat.markedUnread) await this.setMarkedUnread(chat.id, false)
    if (!chat.unreadCount) return
    if (!chat.topicsEnabled) {
      await this.loadChatMessages(chat.id)
      return
    }
    const topics = await api.chats.topics(chat.id)
    await Promise.all(topics.filter((topic) => topic.unreadCount && topic.lastMessageId)
      .map((topic) => api.chats.readTopic(chat.id, topic.id, topic.lastMessageId!)))
    await this.loadTopics(chat.id)
  }

  acknowledgeActiveTopic() {
    const { activeChatId: chatId, activeTopicId: topicId } = this
    if (!chatId || !topicId) return
    const messageId = this.messagesByChat[chatId]?.at(-1)?.id
    if (messageId) void this.markTopicRead(chatId, topicId, messageId).catch(() => {})
  }

  pendingSearchJump?: { chatId: number; messageId: number }

  chats = $state<ChatSummary[]>([])
  chatsLoaded = $state(false)
  messagesByChat = $state<Record<number, DecryptedMessage[]>>({})
  activeChatId = $state<number | undefined>(undefined)
  sidebarFolder = $state('all')
  // Decrypted preview text for each chat's last message -- keyed by chat
  // id, populated asynchronously after loadChats() (secret-chat previews
  // need a decrypt round trip; cloud/conference/group ones resolve
  // immediately since the server already decrypted them).
  lastMessagePreview = $state<Record<number, string>>({})

  blockedUsernames = $state<string[]>([])
  blockedLoaded = $state(false)

  pinnedByChat = $state<Record<number, DecryptedMessage[]>>({})

  private ws: WebSocket | undefined

  async loadContacts() {
    this.contacts = await api.chat.contacts()
    presenceStore.seed(this.contacts)
    this.contactsLoaded = true
  }

  async loadBlocked() {
    this.blockedUsernames = await api.chat.listBlocked()
    this.blockedLoaded = true
  }

  isBlocked(username: string): boolean {
    return this.blockedUsernames.includes(username)
  }

  async blockUser(username: string) {
    await api.chat.block(username)
    if (!this.blockedUsernames.includes(username)) {
      this.blockedUsernames = [...this.blockedUsernames, username]
    }
  }

  async unblockUser(username: string) {
    await api.chat.unblock(username)
    this.blockedUsernames = this.blockedUsernames.filter((u) => u !== username)
  }

  async addContact(username: string) {
    const contact = await api.chat.addContact(username)
    presenceStore.seed([contact])
    if (!this.contacts.some((c) => c.username === contact.username)) {
      this.contacts = [...this.contacts, contact]
    }
    return contact
  }

  async removeContact(username: string) {
    await api.chat.removeContact(username)
    this.contacts = this.contacts.filter((c) => c.username !== username)
    delete this.messagesByUser[username]
  }

  private async decryptOne(m: ChatMessageView, peerPublicKey: string): Promise<DecryptedMessage> {
    const user = authStore.user!
    const keyPair = await ensureKeyPair(user.username, user.publicKey)
    try {
      const text = await decryptMessage(keyPair.privateKey, peerPublicKey, {
        ciphertext: m.ciphertext,
        nonce: m.nonce,
      })
      return { id: m.id, from: m.from, to: m.to, text, ...parseEnvelope(text), createdAt: m.createdAt }
    } catch {
      return { id: m.id, from: m.from, to: m.to, text: '⚠ не удалось расшифровать', createdAt: m.createdAt }
    }
  }

  async loadMessages(username: string) {
    const contact = this.contacts.find((c) => c.username === username)
    if (!contact?.publicKey) {
      this.messagesByUser[username] = []
      return
    }
    const raw = await api.chat.messages(username)
    this.messagesByUser[username] = await Promise.all(raw.map((m) => this.decryptOne(m, contact.publicKey)))
    contact.unreadCount = 0
  }

  async send(username: string, text: string) {
    const contact = this.requireEncryptableContact(username)
    const user = authStore.user!
    const keyPair = await ensureKeyPair(user.username, user.publicKey)
    const { ciphertext, nonce } = await encryptMessage(keyPair.privateKey, contact.publicKey, text)
    const sent = await api.chat.send(username, ciphertext, nonce)
    const list = this.messagesByUser[username] ?? []
    this.messagesByUser[username] = [
      ...list,
      { id: sent.id, from: sent.from, to: sent.to, text, createdAt: sent.createdAt },
    ]
  }

  private requireEncryptableContact(username: string): ContactView & { publicKey: string } {
    const contact = this.contacts.find((c) => c.username === username)
    if (!contact?.publicKey) {
      throw new Error('У собеседника ещё нет ключа шифрования -- попросите его зайти в приложение хотя бы раз')
    }
    return contact as ContactView & { publicKey: string }
  }

  // ---- chat-addressed API (cloud vs secret) ----

  // Merges the fetched list into `this.chats` instead of replacing it
  // outright. Replacing was the actual bug behind #128 (mobile: chat list
  // shows a last-message preview, but the opened chat has no messages):
  // over a real network (unlike near-zero-latency local dev, where this
  // never showed up), this GET can be *sent* around the same time as an
  // openChat()/createChannel()/etc. POST that appends a brand-new chat to
  // this.chats and immediately calls loadChatMessages(chat.id) -- but get
  // *processed* by the server first, so its response reflects a snapshot
  // from before that chat existed. If that stale response then overwrote
  // this.chats wholesale, it silently dropped the just-appended chat, and
  // every helper here that does `this.chats.find(c => c.id === chatId)`
  // (loadChatMessages included) would find nothing and bail out with no
  // retry, no error -- leaving that chat's messages unloaded forever.
  // Merging only ever adds/updates entries, never removes one that's
  // already present, so a concurrently-appended chat always survives.
  private chatListLoad?: Promise<void>

  loadChats(): Promise<void> {
    if (this.chatListLoad) return this.chatListLoad
    const load = this.fetchChats().finally(() => {
      if (this.chatListLoad === load) this.chatListLoad = undefined
    })
    this.chatListLoad = load
    return load
  }

  async restoreAndroidChats(username: string) {
    const chats = await androidChatCache.read<ChatSummary[]>('chats')
    if (!chats) return
    this.chats = chats
    this.chatsLoaded = true
    mutedChats.hydrate(username, chats)
    for (const chat of chats) void this.loadLastMessagePreview(chat)
  }

  async refreshAndroidChats() {
    await this.loadChats()
    const chatId = this.activeChatId
    if (chatId == null || !this.chats.some(chat => chat.id === chatId)) return
    await this.loadChatMessages(chatId)
  }

  dropAndroidHistory(chatIds: ReadonlySet<number>) {
    for (const chatId of chatIds) {
      this.invalidateTimeline(chatId)
      this.timelineRequests.delete(`${chatId}:messages`)
      this.timelineRequests.delete(`${chatId}:pins`)
      delete this.messagesByChat[chatId]
      delete this.pinnedByChat[chatId]
    }
  }

  private saveAndroidChatList() {
    if (!isAndroidApp || authStore.offline || !this.chatsLoaded) return
    const chats = $state.snapshot(this.chats).map(chat => {
      if (!canCacheChat(chat) || (chat.lastMessage && (chat.lastMessage.viewLimited ||
          !canCacheMessage(parseEnvelope(chat.lastMessage.text ?? ''))))) {
        return { ...chat, lastMessage: undefined }
      }
      return chat
    })
    void androidChatCache.write('chats', chats)
  }

  private async fetchChats() {
    const account = authStore.user
    const startedWith = new Set(this.chats.map(chat => chat.id))
    if (isAndroidApp && authStore.offline) return
    let fetched: ChatSummary[]
    try {
      fetched = await api.chats.list()
    } catch (error) {
      if (isAndroidApp && this.chatsLoaded && isConnectionError(error)) return
      throw error
    }
    if (!account || authStore.user?.username !== account.username) return
    const byId = new Map(this.chats.filter(chat => !isAndroidApp || !startedWith.has(chat.id)).map(chat => [chat.id, chat]))
    for (const c of fetched) byId.set(c.id, c)
    this.chats = [...byId.values()]
    if (isAndroidApp) {
      androidChatCache.retainChats(new Set(this.chats.filter(canCacheChat).map(chat => chat.id)))
      for (const chatId of startedWith) {
        if (!byId.has(chatId)) {
          delete this.messagesByChat[chatId]
          delete this.pinnedByChat[chatId]
          delete this.lastMessagePreview[chatId]
          this.invalidateTimeline(chatId)
        }
      }
    }
    mutedChats.hydrate(account.username, fetched)
    presenceStore.seed(this.chats.flatMap((c) => (c.peer ? [c.peer] : [])))
    this.chatsLoaded = true
    this.saveAndroidChatList()
    for (const chat of this.chats) void this.loadLastMessagePreview(chat)
    this.handleOutboxReminders()
    void this.flushSecretOutbox()
  }

  // X: this used to fall through to the raw envelope JSON for poll/
  // checklist/location messages (and doubly so once forwarded, since a
  // forward's own envelope wraps that same JSON as `inner`) -- parseEnvelope
  // already untangles all of that, this just wasn't reading the fields it
  // returns for non-file types. Same summary format ChatView's
  // pinnedSummary() uses for the pinned-list/search-result rows, kept in
  // sync deliberately rather than shared, since one lives in the store and
  // the other needs a live DecryptedMessage.
  private previewLabel(text: string): string {
    const { files, caption, poll, checklist, location, sensitive, system, otpExpiresAt, text: content } = parseEnvelope(text, true)
    // J23: this was the actual bug report -- the raw `{"type":"sensitive",...}`
    // envelope fell through to `return text` below (the *input* param, still
    // JSON, unlike parseEnvelope's returned `text` field which is the
    // unwrapped message) and rendered verbatim in the sidebar chat-list row.
    if (otpExpiresAt != null) return 'Код входа в Frunicate'
    if (sensitive) return '🔒 Скрытое сообщение'
    if (poll) return `Опрос — ${poll.question}`
    if (checklist) return `Чеклист — ${checklist.title}`
    if (location) return '📍 Геопозиция'
    if (files && files.length > 0) {
      if (files.length === 1 && files[0].kind === 'sticker') return 'Стикер'
      if (files.length === 1 && !caption && files[0].kind === 'voice') return '🎤 Голосовое сообщение'
      if (files.length === 1 && !caption && files[0].kind === 'video-circle') return '⭕ Видеосообщение'
      const label = caption || (files.length > 1 ? `${files.length} файла(ов)` : files[0].filename)
      return `📎 ${label}`
    }
    return system ? content ?? text : text
  }

  private async loadLastMessagePreview(chat: ChatSummary) {
    const last = chat.lastMessage
    if (!last) {
      delete this.lastMessagePreview[chat.id]
      return
    }
    if (last.viewLimited) {
      this.lastMessagePreview[chat.id] = 'Сообщение с ограниченным просмотром'
      return
    }
    if (chat.type !== 'direct_secret') {
      this.lastMessagePreview[chat.id] = this.previewLabel(last.text ?? '')
      return
    }

    delete this.lastMessagePreview[chat.id]
    const user = authStore.user
    if (!user || !chat.peer?.publicKey || !last.ciphertext || !last.nonce) return

    let label: string
    try {
      const keyPair = await ensureKeyPair(user.username, user.publicKey)
      const text = await decryptMessage(keyPair.privateKey, chat.peer.publicKey, {
        ciphertext: last.ciphertext,
        nonce: last.nonce,
      })
      label = this.previewLabel(text)
    } catch {
      label = '⚠ не удалось расшифровать'
    }
    if (authStore.user?.username === user.username &&
        this.chats.find((entry) => entry.id === chat.id)?.lastMessage === last) {
      this.lastMessagePreview[chat.id] = label
    }
  }

  private setLastMessage(chat: ChatSummary, message: ChatEnvelopeMessageView) {
    chat.lastMessage = {
      id: message.id,
      viewLimited: !!message.viewOnce,
      from: message.from,
      createdAt: message.createdAt,
      text: message.text,
      ciphertext: message.ciphertext,
      nonce: message.nonce,
    }
    void this.loadLastMessagePreview(chat)
  }

  private rememberOpenedChat(chat: ChatSummary): ChatSummary {
    const existing = this.chats.find(entry => entry.id === chat.id)
    if (existing) return existing
    this.chats = [...this.chats, chat]
    return chat
  }

  /** Gets or creates the chat of `type` with `username`, caching it in
   * `chats`. Call this before loadChatMessages/sendToChat. */
  async openChat(username: string, type: DirectChatType): Promise<ChatSummary> {
    let chat = this.chats.find((c) => c.type === type && c.peer?.username === username)
    if (!chat) {
      chat = await api.chats.create(username, type)
      if (chat.peer) presenceStore.seed([chat.peer])
      return this.rememberOpenedChat(chat)
    }
    return chat
  }

  /** Opens the conference chat after the server has granted membership. */
  async openConferenceChat(roomCode: string): Promise<ChatSummary> {
    let chat = this.chats.find((c) => c.type === 'conference' && c.conferenceRoomCode === roomCode)
    if (!chat) {
      chat = await api.chats.conferenceChat(roomCode)
      return this.rememberOpenedChat(chat)
    }
    return chat
  }

  /**
   * Loads a conference chat's messages with their timestamps, for replaying it
   * alongside a recording. Read-only: it does not touch unread counters or the
   * live timeline, so opening a recording never marks messages as read.
   */
  async conferenceTranscript(roomCode: string): Promise<{ id: number; from: string; text: string; at: number }[]> {
    const chat = await this.openConferenceChat(roomCode)
    const topic = chat.topicsEnabled ? (await api.chats.topics(chat.id))[0]?.id : undefined
    if (chat.topicsEnabled && !topic) return []
    const raw = await api.chats.messages(chat.id, undefined, topic, true)
    const messages = await Promise.all(raw.map(message => this.decryptEnvelope(message, chat)))
    return messages
      .filter((message): message is DecryptedMessage => Boolean(message))
      .map(message => ({
        id: message.id,
        from: message.from,
        text: message.text || message.caption || '',
        at: Date.parse(message.createdAt) || 0,
      }))
      .filter(message => message.text)
      .sort((a, b) => a.id - b.id)
  }

  private isServerEncrypted(chat: ChatSummary): boolean {
    return chat.type !== 'direct_secret'
  }

  /** Gets or creates the caller's "Избранное" (saved messages) self-chat. */
  async openSavedChat(): Promise<ChatSummary> {
    let chat = this.chats.find((c) => c.type === 'saved')
    if (!chat) {
      chat = await api.chats.getOrCreateSaved()
      return this.rememberOpenedChat(chat)
    }
    return chat
  }

  async createGroup(title: string, usernames: string[]): Promise<ChatSummary> {
    const chat = await api.groups.create(title, usernames)
    this.chats = [...this.chats, { ...chat, role: 'owner' }]
    return chat
  }

  /** Channels are broadcast-only (H11): the creator is the owner and can
   * post, everyone else joins read-only (role 'member') until promoted --
   * see setMemberRole. */
  async createChannel(title: string, usernames: string[]): Promise<ChatSummary> {
    const chat = await api.channels.create(title, usernames)
    this.chats = [...this.chats, { ...chat, role: 'owner' }]
    return chat
  }

  listMembers(chatId: number) {
    return api.chats.listMembers(chatId)
  }

  async addMember(chatId: number, username: string) {
    return api.chats.addMember(chatId, username)
  }

  async setMemberRole(chatId: number, username: string, role: 'admin' | 'member') {
    return api.chats.setMemberRole(chatId, username, role)
  }

  /** Removes username from a group -- pass the current account's own
   * username to leave it. */
  async removeMember(chatId: number, username: string) {
    await api.chats.removeMember(chatId, username)
    if (username === authStore.user?.username) {
      this.invalidateTimeline(chatId)
      this.chats = this.chats.filter((c) => c.id !== chatId)
      delete this.messagesByChat[chatId]
      delete this.pinnedByChat[chatId]
    }
  }

  // Merges in the server-tracked poll votes / checklist state -- these
  // never round-trip through parseEnvelope since they're not part of the
  // message's (possibly encrypted) body, see PollMessage/ChecklistMessage.
  private async attachSharedState(chatId: number, msg: DecryptedMessage, m: Partial<ChatEnvelopeMessageView>): Promise<DecryptedMessage> {
    if (m.interaction) msg.interaction = m.interaction
    if (msg.poll) msg.poll = { ...msg.poll, votes: m.pollVotes ?? [], voterCount: m.pollVoterCount,
      anonymous: m.interaction?.anonymous ?? msg.poll.anonymous, multiple: m.interaction?.multiple ?? msg.poll.multiple }
    if (msg.checklist) {
      const baseItems = msg.checklist.baseItems ?? msg.checklist.items
      const additions = m.checklistAdditions ?? []
      const labels = await Promise.all(additions.map(async item => {
        if (item.text != null) return item.text
        if (!item.ciphertext || !item.nonce) return 'Недоступный пункт'
        try {
          const { privateKey, peerKey } = await this.secretChatKeys(chatId)
          return await decryptMessage(privateKey, peerKey, { ciphertext: item.ciphertext, nonce: item.nonce })
        } catch { return 'Недоступный пункт' }
      }))
      msg.checklist = { ...msg.checklist, baseItems, items: [...baseItems, ...labels],
        additionKeys: additions.map(item => item.key), state: m.checklistState ?? [] }
    }
    if (m.viewOnce) msg.viewOnce = m.viewOnce
    return msg
  }

  private async decryptEnvelope(m: ChatEnvelopeMessageView, chat: ChatSummary): Promise<DecryptedMessage> {
    const extra = { topicId: m.topicId, replyToId: m.replyToId ?? undefined, reactions: m.reactions, personalPin: m.personalPin }
    if (m.viewOnce && m.text == null && m.ciphertext == null) {
      return { id: m.id, from: m.from, to: m.to, text: '', createdAt: m.createdAt, viewOnce: m.viewOnce, ...extra }
    }
    if (this.isServerEncrypted(chat)) {
      const text = m.text ?? ''
      return this.attachSharedState(chat.id,
        { id: m.id, from: m.from, to: m.to, text, ...parseEnvelope(text, chat.type === 'direct_cloud'), createdAt: m.createdAt, editedAt: m.editedAt, ...extra },
        m,
      )
    }
    if (!chat.peer?.publicKey) {
      return { id: m.id, from: m.from, to: m.to, text: '⚠ нет ключа для расшифровки', createdAt: m.createdAt, ...extra }
    }
    const user = authStore.user!
    const keyPair = await ensureKeyPair(user.username, user.publicKey)
    try {
      const text = await decryptMessage(keyPair.privateKey, chat.peer.publicKey, {
        ciphertext: m.ciphertext ?? '',
        nonce: m.nonce ?? '',
      })
      return this.attachSharedState(chat.id,
        { id: m.id, from: m.from, to: m.to, text, ...parseEnvelope(text), createdAt: m.createdAt, editedAt: m.editedAt, ...extra },
        m,
      )
    } catch {
      return { id: m.id, from: m.from, to: m.to, text: '⚠ не удалось расшифровать', createdAt: m.createdAt, ...extra }
    }
  }

  private timelineCache = new Map<string, TimelineScope>()
  private timelineRequests = new Map<string, symbol>()

  private invalidateTimeline(chatId: number) {
    for (const [key, scope] of this.timelineCache) {
      if (scope.chatId === chatId) this.timelineCache.delete(key)
    }
  }

  private timelineScope(chatId: number, topicId?: number) {
    const key = `${chatId}:${topicId ?? ''}`
    const scope = this.timelineCache.get(key) ?? { chatId, snapshots: {} }
    this.timelineCache.delete(key)
    this.timelineCache.set(key, scope)
    if (this.timelineCache.size > TIMELINE_CACHE_SCOPES) {
      const oldest = this.timelineCache.keys().next().value
      if (oldest !== undefined) this.timelineCache.delete(oldest)
    }
    return { key, scope }
  }

  private async readTimeline(
    chatId: number, part: TimelinePart, through?: number, reuse = false, acknowledge = true,
  ) {
    const chat = this.chats.find((c) => c.id === chatId)
    if (!chat) return
    const topicId = this.topicForChat(chatId)
    if (chat.topicsEnabled && !topicId) return
    const projection = part === 'messages' ? this.messagesByChat : this.pinnedByChat
    const unread = topicId
      ? this.topicsByChat[chatId]?.find((topic) => topic.id === topicId)?.unreadCount
      : chat.unreadCount
    const requestKey = `${chatId}:${part}`
    const request = Symbol()
    this.timelineRequests.set(requestKey, request)
    const diskKey = isAndroidApp && part === 'messages' && through == null && canCacheChat(chat)
      ? `timeline:${chatId}:${topicId ?? ''}` : undefined
    const isCurrent = () => this.timelineRequests.get(requestKey) === request && this.topicForChat(chatId) === topicId
    let restored = false
    let fetched = false

    try {
      if (diskKey) {
        const saved = await androidChatCache.read<DecryptedMessage[]>(diskKey)
        if (!isCurrent()) return
        if (saved && (!projection[chatId]?.length || authStore.offline)) {
          projection[chatId] = saved
          restored = true
        }
      }
      if (isAndroidApp && authStore.offline) return
      // A push can arrive while HTTP is loading or a secret page is decrypting.
      // Retry once against the new state before considering the response reusable.
      for (let attempt = 0; attempt < 2; attempt++) {
        const { key, scope } = this.timelineScope(chatId, topicId)
        const cached = scope.snapshots[part]
        if (reuse && through == null && (part === 'pins' || unread === 0) &&
            this.wsStatus === 'connected' && cached && Date.now() - cached.loadedAt < TIMELINE_CACHE_TTL_MS) {
          projection[chatId] = cached.items
          return
        }

        const raw = part === 'pins'
          ? await api.chats.pinned(chatId, topicId)
          : await api.chats.messages(chatId, through == null ? undefined : through + 1, topicId, !acknowledge || undefined)
        if (this.timelineRequests.get(requestKey) !== request) return
        const items = await Promise.all(raw.map((m) => this.decryptEnvelope(m, chat)))
        if (this.timelineRequests.get(requestKey) !== request || this.topicForChat(chatId) !== topicId ||
            !this.chats.some((item) => item.id === chatId)) return
        const current = this.timelineCache.get(key) === scope
        if (!current && attempt === 0 && this.activeChatId === chatId) continue
        if (through == null) {
          delete scope.snapshots[part]
          if (current && this.wsStatus === 'connected' && items.length <= 100 &&
              !items.some((message) => message.viewOnce || message.sensitive)) {
            scope.snapshots[part] = { items, loadedAt: Date.now() }
          }
        }
        projection[chatId] = items
        fetched = true
        if (diskKey && this.chats.some(item => item.id === chatId && canCacheChat(item))) {
          this.saveAndroidTimeline(chatId, topicId, items)
        }
        if (part === 'messages' && acknowledge && through == null) {
          if (!topicId) chat.unreadCount = 0
          else if (through == null) await this.markTopicRead(chatId, topicId, items.at(-1)?.id ?? 0)
        }
        return
      }
    } catch (error) {
      if (diskKey && error instanceof ApiError && [401, 403, 404].includes(error.status)) {
        androidChatCache.forgetChat(chatId)
        if (isCurrent()) delete projection[chatId]
      }
      if (!diskKey || !(restored || fetched || projection[chatId]) || !isConnectionError(error)) throw error
    } finally {
      if (this.timelineRequests.get(requestKey) === request) this.timelineRequests.delete(requestKey)
    }
  }

  private saveAndroidTimeline(chatId: number, topicId: number | undefined, items: DecryptedMessage[]) {
    void androidChatCache.write(`timeline:${chatId}:${topicId ?? ''}`,
      $state.snapshot(items.filter(canCacheMessage).slice(-100)), chatId)
  }

  loadChatMessages(chatId: number, through?: number, reuse = false, acknowledge = true) {
    return this.readTimeline(chatId, 'messages', through, reuse, acknowledge)
  }

  private refetchChatMessages(chatId: number) {
    return this.readTimeline(chatId, 'messages', undefined, false, false)
  }

  async previewChat(chat: ChatSummary) {
    const topic = chat.topicsEnabled ? (await api.chats.topics(chat.id))[0]?.id : undefined
    if (chat.topicsEnabled && !topic) return []
    const raw = await api.chats.messages(chat.id, undefined, topic, 12)
    return Promise.all(raw.map(message => this.decryptEnvelope(message, chat)))
  }

  loadPinned(chatId: number, reuse = false) {
    return this.readTimeline(chatId, 'pins', undefined, reuse)
  }

  private secretSearchCache = new Map<number, { nonce: string; ciphertext: string; text: string; kinds: string[] }>()

  async searchSecretMessages(query: string, signal: AbortSignal, onResults: (hits: MessageSearchHit[]) => void, scopedChat?: number, filters: MessageSearchFilters = {}) {
    const user = authStore.user
    if (!user || !this.chats.some(chat => chat.type === 'direct_secret' && (!scopedChat || chat.id === scopedChat))) return
    const peerKeys = new Map(this.chats.filter(chat => chat.type === 'direct_secret' && chat.peer?.publicKey)
      .map(chat => [chat.id, chat.peer!.publicKey]))
    const match = matchMessageSearch(query)
    const { privateKey } = await ensureKeyPair(user.username, user.publicKey)
    let before: number | undefined
    let hits: MessageSearchHit[] = []

    while (!signal.aborted && authStore.user?.username === user.username) {
      const page = await api.chats.secretSearchHistory(signal, before, { ...filters, chat: scopedChat })
      const batch = await Promise.all(page.map(async message => {
        const peerKey = peerKeys.get(message.chatId)
        if (!peerKey || signal.aborted) return
        const { id, chatId, ciphertext, nonce, createdAt, from, topicId } = message
        const cached = this.secretSearchCache.get(id)
        let text = cached?.nonce === nonce && cached.ciphertext === ciphertext ? cached.text : undefined
        let kinds = cached?.kinds ?? []
        if (text === undefined) {
          try {
            const plaintext = await decryptMessage(privateKey, peerKey, { ciphertext, nonce })
            const parsed = parseEnvelope(plaintext)
            text = parsed.sensitive || parsed.spoiler || parsed.otpExpiresAt ? '' : (parsed.poll
              ? [parsed.poll.question, ...parsed.poll.options].join(' · ')
              : parsed.checklist ? [parsed.checklist.title, ...parsed.checklist.items].join(' · ')
              : parsed.files ? [parsed.caption, ...parsed.files.map(file => file.filename)].filter(Boolean).join(' · ')
              : parsed.location ? parsed.location.label ?? ''
              : parsed.text ?? plaintext).replace(/\|\|[\s\S]*?\|\|/g, '▧')
            kinds = parsed.sensitive || parsed.spoiler || parsed.otpExpiresAt ? [] : [...new Set(parsed.files?.map(file => {
              if (file.kind === 'sticker') return 'sticker'
              const main = file.mimeType?.split('/')[0]
              return main === 'image' ? 'photo' : main === 'video' || main === 'audio' ? main : 'document'
            }))]
            if (/https?:\/\//.test(text)) kinds.push('link')
          } catch { return }
          if (signal.aborted || authStore.user?.username !== user.username) return
          if (this.secretSearchCache.size >= 20000) this.secretSearchCache.delete(this.secretSearchCache.keys().next().value!)
          this.secretSearchCache.set(id, { nonce, ciphertext, text, kinds })
        }
        if (filters.kind && !kinds.includes(filters.kind) && !(filters.kind === 'media' && kinds.some(kind => kind === 'photo' || kind === 'video'))) return
        const rank = !query ? (text || kinds.length ? 3 : 0) : text ? match(text) : 0
        if (rank) return { id, chatId, createdAt, from, topicId, text, rank, kinds }
      }))
      if (signal.aborted) return
      hits = [...hits, ...batch.filter(hit => hit !== undefined)]
        .sort((a, b) => b.rank - a.rank || b.id - a.id).slice(0, 50)
      onResults(hits)
      if (page.length < 200 || hits.filter(hit => hit.rank === 3).length === 50) return
      before = page.at(-1)?.id
    }
  }

  /** Server-side search for server-encrypted chats (not direct_secret, which
   * the server can't decrypt) -- ChatView falls back to a local fuzzy search
   * over already-loaded messages for direct_secret. */
  async searchMessages(chatId: number, query: string, signal?: AbortSignal): Promise<DecryptedMessage[]> {
    const chat = this.chats.find((c) => c.id === chatId)
    if (!chat || !query.trim()) return []
    const raw = await api.chats.searchMessages(chatId, query, this.topicForChat(chatId), signal)
    return Promise.all(raw.map((m) => this.decryptEnvelope(m, chat)))
  }

  async pinMessage(chatId: number, messageId: number, personal: boolean) {
    await api.chats.pinMessage(chatId, messageId, personal)
    this.invalidateTimeline(chatId)
    await this.loadPinned(chatId)
  }

  async unpinMessage(chatId: number, messageId: number, personal: boolean) {
    await api.chats.unpinMessage(chatId, messageId, personal)
    this.invalidateTimeline(chatId)
    await this.loadPinned(chatId)
  }

  private selfReacted(m: DecryptedMessage, emoji: string): boolean {
    const self = authStore.user?.username
    return (m.reactions ?? []).some((r) => r.emoji === emoji && r.usernames.includes(self ?? ''))
  }

  /** Optimistic: patches the local reaction list immediately, then confirms
   * with the server -- other participants find out via the
   * chat-reaction-changed push, which just re-fetches the message list. */
  async toggleReaction(chatId: number, messageId: number, emoji: string) {
    const list = this.messagesByChat[chatId]
    const m = list?.find((msg) => msg.id === messageId)
    if (!m) return
    const self = authStore.user?.username ?? ''
    const already = this.selfReacted(m, emoji)
    const reactions = (m.reactions ?? []).map((r) => ({ ...r, usernames: [...r.usernames] }))
    if (already) {
      const entry = reactions.find((r) => r.emoji === emoji)
      if (entry) entry.usernames = entry.usernames.filter((u) => u !== self)
    } else {
      const entry = reactions.find((r) => r.emoji === emoji)
      if (entry) entry.usernames.push(self)
      else reactions.push({ emoji, usernames: [self] })
    }
    m.reactions = reactions.filter((r) => r.usernames.length > 0)
    this.messagesByChat[chatId] = [...(list ?? [])]
    try {
      if (already) await api.chats.removeReaction(chatId, messageId, emoji)
      else await api.chats.addReaction(chatId, messageId, emoji)
      this.invalidateTimeline(chatId)
    } catch {
      await this.loadChatMessages(chatId)
    }
  }

  private outboxRevision = $state(0)
  private sendingOutbox = $state<Set<string>>(new Set())
  private flushingOutbox = false
  private rescanOutbox = false
  private outboxRetry: ReturnType<typeof setTimeout> | undefined
  private onOutboxStorage = (event: StorageEvent) => {
    if (event.key?.startsWith(OUTBOX_STORAGE_PREFIX)) this.outboxRevision++
  }

  private readOutbox(user: string): SecretOutbox {
    try {
      const saved = JSON.parse(localStorage.getItem(OUTBOX_STORAGE_PREFIX + user) ?? '{}')
      return {
        items: Array.isArray(saved.items) ? saved.items : [],
        reminders: Array.isArray(saved.reminders) ? saved.reminders : [],
      }
    } catch {
      return { items: [], reminders: [] }
    }
  }

  private writeOutbox(user: string, outbox: SecretOutbox) {
    localStorage.setItem(OUTBOX_STORAGE_PREFIX + user, JSON.stringify(outbox))
    this.outboxRevision++
  }

  queuedSecretMessages(chatId: number): SecretOutboxItem[] {
    const user = authStore.user?.username
    void this.outboxRevision
    return user ? this.readOutbox(user).items.filter((item) => item.chatId === chatId) : []
  }

  isQueuedMessageSending(nonce: string): boolean {
    return this.sendingOutbox.has(nonce)
  }

  cancelQueuedSecretMessage(nonce: string) {
    const user = authStore.user?.username
    if (!user || this.sendingOutbox.has(nonce)) return
    const outbox = this.readOutbox(user)
    outbox.items = outbox.items.filter((item) => item.nonce !== nonce)
    this.writeOutbox(user, outbox)
  }

  remindWhenOnline(recipient: string) {
    const user = authStore.user?.username
    if (!user) return
    const outbox = this.readOutbox(user)
    if (!outbox.reminders.includes(recipient)) outbox.reminders.push(recipient)
    this.writeOutbox(user, outbox)
    this.handleOutboxReminders()
  }

  private handleOutboxReminders() {
    const user = authStore.user?.username
    if (!user || this.wsStatus !== 'connected') return
    const outbox = this.readOutbox(user)
    const online = outbox.reminders.filter((peer) => presenceStore.isOnline(peer))
    if (!online.length) return
    outbox.reminders = outbox.reminders.filter((peer) => !online.includes(peer))
    this.writeOutbox(user, outbox)
    for (const recipient of online) {
      toastStore.show({
        title: 'Собеседник в сети',
        body: `@${recipient}: черновик секретного сообщения готов к отправке`,
        onClick: () => router.navigate(`#/chat/${recipient}/secret`),
      })
    }
  }

  private async refreshOutboxPresence() {
    const user = authStore.user?.username
    if (!user) return
    const outbox = this.readOutbox(user)
    if (outbox.items.length || outbox.reminders.length) await this.loadChats()
  }

  private async flushSecretOutbox() {
    const user = authStore.user?.username
    if (!user || this.wsStatus !== 'connected') return
    if (this.flushingOutbox) {
      this.rescanOutbox = true
      return
    }
    this.flushingOutbox = true
    clearTimeout(this.outboxRetry)
    try {
      for (const item of this.readOutbox(user).items) {
        if (authStore.user?.username !== user || this.wsStatus !== 'connected') break
        if (item.error || !presenceStore.isOnline(item.recipient)) continue
        if (!this.readOutbox(user).items.some((current) => current.nonce === item.nonce)) continue
        this.sendingOutbox = new Set([...this.sendingOutbox, item.nonce])
        try {
          const sent = await api.chats.send(item.chatId, {
            ciphertext: item.ciphertext, nonce: item.nonce, replyToId: item.replyToId,
            viewOnce: item.viewOnce, deferredRecipientKey: item.deferredRecipientKey, interaction: item.interaction,
          })
          const outbox = this.readOutbox(user)
          outbox.items = outbox.items.filter((entry) => entry.nonce !== item.nonce)
          this.writeOutbox(user, outbox)
          if (sent && authStore.user?.username === user) {
            this.invalidateTimeline(item.chatId)
            const chat = this.chats.find((c) => c.id === item.chatId)
            if (chat) {
              const message = await this.decryptEnvelope(sent, chat)
              const list = this.messagesByChat[item.chatId] ?? []
              if (!list.some((m) => m.id === message.id)) this.messagesByChat[item.chatId] = [...list, message]
              this.lastMessagePreview[item.chatId] = messagePreviewText(message)
            }
          }
        } catch (err) {
          if (err instanceof ApiError && err.status === 409) {
            presenceStore.set(item.recipient, false)
          } else if (err instanceof ApiError && err.status >= 400 && err.status < 500 && err.status !== 429) {
            const outbox = this.readOutbox(user)
            const pending = outbox.items.find((entry) => entry.nonce === item.nonce)
            if (pending) {
              pending.error = err.status === 422 ? 'Ключ собеседника изменился' : 'Отправка недоступна'
              this.writeOutbox(user, outbox)
            }
          } else {
            clearTimeout(this.outboxRetry)
            this.outboxRetry = setTimeout(() => void this.flushSecretOutbox(), 15_000)
          }
        } finally {
          this.sendingOutbox = new Set([...this.sendingOutbox].filter((nonce) => nonce !== item.nonce))
        }
      }
    } finally {
      this.flushingOutbox = false
      if (this.rescanOutbox) {
        this.rescanOutbox = false
        void this.flushSecretOutbox()
      }
    }
  }

  async sendToChat(chatId: number, text: string, replyToId?: number, viewOnce?: ViewBudget): Promise<number>
  async sendToChat(chatId: number, text: string, replyToId: number | undefined, viewOnce: ViewBudget | undefined, deferred: boolean, topicId?: number | null, interaction?: InteractionPolicy): Promise<number | undefined>
  async sendToChat(chatId: number, text: string, replyToId?: number, viewOnce?: ViewBudget, deferred = false, topicId: number | null | undefined = this.topicForChat(chatId), interaction?: InteractionPolicy) {
    const chat = this.chats.find((c) => c.id === chatId)
    if (!chat) throw new Error('Чат не найден')

    const viewBudget = viewOnce && { ...viewOnce, attachmentIds: parseEnvelope(text).files?.map((file) => file.attachmentId) }
    let sent: ChatEnvelopeMessageView
    if (this.isServerEncrypted(chat)) {
      sent = await api.chats.send(chatId, { text, replyToId, viewOnce: viewBudget, topicId: topicId ?? undefined, interaction })
    } else {
      if (!chat.peer?.publicKey) {
        throw new Error('У собеседника ещё нет ключа шифрования -- попросите его зайти в приложение хотя бы раз')
      }
      const user = authStore.user!
      const keyPair = await ensureKeyPair(user.username, user.publicKey)
      const { ciphertext, nonce } = await encryptMessage(keyPair.privateKey, chat.peer.publicKey, text)
      if (deferred) {
        const outbox = this.readOutbox(user.username)
        outbox.items.push({
          chatId, recipient: chat.peer.username, deferredRecipientKey: chat.peer.publicKey,
          ciphertext, nonce, replyToId, viewOnce: viewBudget, interaction, createdAt: Date.now(),
        })
        this.writeOutbox(user.username, outbox)
        void this.flushSecretOutbox()
        return
      }
      sent = await api.chats.send(chatId, { ciphertext, nonce, replyToId, viewOnce: viewBudget, interaction })
    }

    this.invalidateTimeline(chatId)
    const latest = this.chats.find((entry) => entry.id === chatId)
    if (latest && (latest.lastMessage?.id ?? 0) < sent.id) this.setLastMessage(latest, sent)
    const message = await this.decryptEnvelope(sent, chat)
    if (!sent.topicId || this.topicForChat(chatId) === sent.topicId) {
      const list = this.messagesByChat[chatId] ?? []
      if (!list.some((item) => item.id === message.id)) this.messagesByChat[chatId] = [...list, message]
    }
    if (isAndroidApp && latest && canCacheChat(latest) && this.activeChatId === chatId && this.activeTopicId === (sent.topicId || undefined)) {
      this.saveAndroidTimeline(chatId, this.activeTopicId, this.messagesByChat[chatId] ?? [])
    }
    this.saveAndroidChatList()
    if (sent.topicId) void this.loadTopics(chatId).catch(() => {})
    return sent.id
  }

  /** Uploads `files` (in order) and sends them as a single album message --
   * each file is its own upload call, but only one encrypted envelope
   * referencing all of them ever gets sent, so multiple attachments always
   * arrive as one message with their order preserved. */
  async sendFiles(
    chatId: number,
    files: File[],
    caption?: string,
    sensitive?: boolean,
    viewOnce?: { maxViews?: number; seconds?: number },
    spoiler?: boolean,
    deferred = false,
    reply?: { id: number; quote?: string },
  ) {
    const topicId = this.topicForChat(chatId) ?? null
    const chat = this.chats.find((c) => c.id === chatId)
    if (!chat) throw new Error('Чат не найден')
    const entries = await this.uploadFileEntries(chat, files)
    const envelope: Record<string, unknown> = { type: 'album', files: entries }
    if (caption) envelope.caption = caption
    if (reply?.quote) envelope.replyQuote = reply.quote
    // D.2: "send as sensitive" previously only worked for plain text --
    // toggling it then attaching a file silently dropped the flag, since
    // sendFiles had no way to carry it at all.
    if (sensitive) envelope.sensitive = true
    // AK: same idea as text spoiler (||text||, section D.1) but for media --
    // blurred until the recipient taps to reveal (see ChatView's
    // revealedSpoilerMessageIds, shared with the text version).
    if (spoiler) envelope.spoiler = true
    await this.sendToChat(chatId, JSON.stringify(envelope), reply?.id, viewOnce, deferred, topicId)
  }

  async sendSticker(chatId: number, pack: StickerPack, sticker: StickerItem, viewBudget?: ViewBudget, deferred = false) {
    const chat = this.chats.find((item) => item.id === chatId)
    if (!chat) throw new Error('Чат не найден')
    const topicId = this.topicForChat(chatId)
    const response = await fetch(stickerUrl(pack.code, sticker.id))
    if (!response.ok) throw new Error('Стикер недоступен')
    const ext = sticker.mime.startsWith('image/') ? sticker.mime.slice('image/'.length) : 'tgs'
    const blob = await response.blob()
    const file = new File([blob], `${sticker.label}.${ext}`, { type: sticker.mime })
    const [entry] = await this.uploadFileEntries(chat, [file])
    entry.kind = 'sticker'
    if (pack.code === 'twemoji') entry.stickerSource = 'twemoji'
    await this.sendToChat(chatId, JSON.stringify({ type: 'album', files: [entry] }), undefined, viewBudget, deferred, topicId)
  }

  /** AA: "suggest an avatar" -- one image, sent as its own message type so
   * it's unambiguous in the timeline (not just "a photo"). Uploads through
   * the same encrypted-or-plain path as any other attachment. */
  async sendAvatarSuggestion(chatId: number, file: File) {
    const chat = this.chats.find((c) => c.id === chatId)
    if (!chat) throw new Error('Чат не найден')
    const [entry] = await this.uploadFileEntries(chat, [file])
    await this.sendToChat(chatId, JSON.stringify({ type: 'avatar-suggestion', ...entry }))
  }

  async viewMessage(chatId: number, messageId: number) {
    const result = await api.chats.viewMessage(chatId, messageId)
    this.invalidateTimeline(chatId)
    const chat = this.chats.find((c) => c.id === chatId)
    const revealed = result.message && chat ? await this.decryptEnvelope(result.message, chat) : undefined
    const list = this.messagesByChat[chatId]
    if (list) {
      this.messagesByChat[chatId] = result.deleted
        ? list.filter((m) => m.id !== messageId)
        : list.map((m) => m.id === messageId ? { ...m, ...revealed, viewOnce: result.viewOnce } : m)
    }
    return result
  }

  /** Uploads a recording as an album with the compact player kind. */
  async sendMediaMessage(
    chatId: number, blob: Blob, kind: 'voice' | 'video-circle', durationSec: number,
    viewOnce?: { maxViews?: number; seconds?: number }, spoiler = false, deferred = false, contour?: ContourPoint[],
  ) {
    const topicId = this.topicForChat(chatId)
    const chat = this.chats.find((c) => c.id === chatId)
    if (!chat) throw new Error('Чат не найден')
    const ext = blob.type.includes('mp4') ? 'mp4' : 'webm'
    const file = new File([blob], `${kind}-${Date.now()}.${ext}`, { type: blob.type || 'audio/webm' })
    const entries = await this.uploadFileEntries(chat, [file])
    entries[0].kind = kind
    entries[0].duration = Math.round(durationSec)
    if (contour) entries[0].contour = contour
    await this.sendToChat(chatId, JSON.stringify({ type: 'album', files: entries, spoiler }), undefined, viewOnce, deferred, topicId)
  }

  async sendPoll(chatId: number, question: string, options: string[], policy: InteractionPolicy, deferred = false) {
    await this.sendToChat(chatId, JSON.stringify({ type: 'poll', question, options, ...policy }),
      undefined, undefined, deferred, this.topicForChat(chatId), policy)
  }

  async sendChecklist(chatId: number, title: string, items: string[], announceChanges: boolean, policy: InteractionPolicy, deferred = false) {
    await this.sendToChat(chatId, JSON.stringify({ type: 'checklist', title, items, announceChanges, ...policy }),
      undefined, undefined, deferred, this.topicForChat(chatId), policy)
  }

  async sendLocation(chatId: number, lat: number, lng: number, label?: string, deferred = false) {
    return this.sendToChat(chatId, JSON.stringify({ type: 'location', lat, lng, label }), undefined, undefined, deferred)
  }

  async startLiveLocation(chatId: number, point: GeoPoint, options: LiveGeoOptions) {
    const secret = this.chats.find(chat => chat.id === chatId)?.type === 'direct_secret'
    const encoded = await this.locationPayload(chatId, point, secret)
    const { durationMs, ...sharing } = options
    const expiresAt = durationMs == null ? undefined : Date.now() + durationMs
    const topicId = this.topicForChat(chatId)
    const messageId = await this.sendToChat(chatId, JSON.stringify({ type: 'location', ...point, live: true, managed: true, expiresAt }),
      undefined, undefined, false, topicId)
    if (!messageId) throw new Error('Не удалось отправить геопозицию')
    const share = { chatId, messageId, secret, active: true, showDevices: options.showDevices, expiresAt }
    try {
      await api.liveGeo.create(share, sharing, encoded, expiresAt)
      return share
    } catch (err) {
      await this.deleteMessage(chatId, messageId).catch(() => {})
      throw err
    }
  }

  private async secretChatKeys(chatId: number) {
    if (!this.chats.some(chat => chat.id === chatId)) await this.loadChats()
    const chat = this.chats.find(chat => chat.id === chatId)
    if (!authStore.user || !chat?.peer?.publicKey) throw new Error('Ключ шифрования недоступен')
    const { username, publicKey } = authStore.user
    const keys = await ensureKeyPair(username, publicKey)
    return { privateKey: keys.privateKey, peerKey: chat.peer.publicKey }
  }

  async locationPayload(chatId: number, point: GeoPoint, secret: boolean): Promise<GeoPayload> {
    if (!secret) return point
    const { privateKey, peerKey } = await this.secretChatKeys(chatId)
    return encryptMessage(privateKey, peerKey, JSON.stringify(point))
  }

  async nativeLocationKey(chatId: number, messageId: number): Promise<string> {
    const { privateKey, peerKey } = await this.secretChatKeys(chatId)
    const bytes = new Uint8Array(await liveLocationKey(privateKey, peerKey, messageId))
    return btoa(String.fromCharCode(...bytes))
  }

  async readLocationPayload(chatId: number, messageId: number, point: GeoPayload): Promise<GeoPoint> {
    if ('lat' in point) return { lat: point.lat, lng: point.lng }
    const { privateKey, peerKey } = await this.secretChatKeys(chatId)
    const plaintext = point.ciphertext.startsWith('v2.')
      ? await decryptNativeLocation(privateKey, peerKey, messageId, point)
      : await decryptMessage(privateKey, peerKey, point)
    const decoded = JSON.parse(plaintext) as GeoPoint
    if (!Number.isFinite(decoded.lat) || !Number.isFinite(decoded.lng) || Math.abs(decoded.lat) > 90 || Math.abs(decoded.lng) > 180) {
      throw new Error('Некорректные координаты')
    }
    return decoded
  }

  /** A chat-event announcement (pin/auto-delete-enabled/etc) -- rendered
   * centered/muted client-side (DecryptedMessage.system), but otherwise an
   * ordinary message from whoever triggered the event. */
  async sendSystemMessage(chatId: number, text: string, deferred = false) {
    await this.sendToChat(chatId, JSON.stringify({ type: 'system', text }), undefined, undefined, deferred)
  }

  private async refreshInteraction(chatId: number, messageId: number) {
    this.invalidateTimeline(chatId)
    const state = await api.chats.interactionState(chatId, messageId)
    const list = this.messagesByChat[chatId]
    const index = list?.findIndex(message => message.id === messageId) ?? -1
    if (!list || index < 0) return
    const message = list[index]
    const updated = await this.attachSharedState(chatId, { ...message }, state)
    if (list[index] === message) list[index] = updated
  }

  private pendingPollVotes = new Set<string>()

  async votePoll(chatId: number, messageId: number, optionIndex: number) {
    const key = `${chatId}:${messageId}`
    const message = this.messagesByChat[chatId]?.find(item => item.id === messageId)
    if (!message?.poll || this.pendingPollVotes.has(key)) return
    this.pendingPollVotes.add(key)
    try {
      await api.chats.votePoll(chatId, messageId, optionIndex, message.poll.multiple)
      await this.refreshInteraction(chatId, messageId)
    } finally {
      this.pendingPollVotes.delete(key)
    }
  }

  async appendChecklistItem(chatId: number, messageId: number, text: string) {
    const secret = this.chats.find(chat => chat.id === chatId)?.type === 'direct_secret'
    let item: { text: string } | { ciphertext: string; nonce: string } = { text }
    if (secret) {
      const { privateKey, peerKey } = await this.secretChatKeys(chatId)
      item = await encryptMessage(privateKey, peerKey, text)
    }
    await api.chats.appendChecklistItem(chatId, messageId, item)
    await this.refreshInteraction(chatId, messageId)
  }

  private pendingChecklistItems = new Set<string>()

  async toggleChecklistItem(chatId: number, messageId: number, itemIndex: number) {
    const key = `${chatId}:${messageId}:${itemIndex}`
    const checklist = this.messagesByChat[chatId]?.find((m) => m.id === messageId)?.checklist
    const item = checklist?.items[itemIndex]
    if (!checklist || item == null || this.pendingChecklistItems.has(key)) return
    this.pendingChecklistItems.add(key)

    try {
      const result = await api.chats.toggleChecklistItem(chatId, messageId, itemIndex)
      const checked = result?.checked ?? true
      await this.refreshInteraction(chatId, messageId)

      if (checklist.announceChanges && !this.messagesByChat[chatId]?.find(m => m.id === messageId)?.interaction?.forwarded) {
        const action = checked ? 'Отмечен пункт' : 'Снята отметка с пункта'
        await this.sendSystemMessage(chatId, `${action} «${item}» в чек-листе «${checklist.title}»`)
          .catch(() => { throw new Error('Отметка сохранена, но запись об изменении отправить не удалось') })
      }
    } finally {
      this.pendingChecklistItems.delete(key)
    }
  }

  /** Replaces a message's attachments/caption in place. `items` is the
   * final desired file list, in order -- entries with `existing` set are
   * kept as-is (already uploaded, just re-referenced), entries with `file`
   * set are freshly uploaded. An empty `items` array with a caption edits
   * the message down to plain text (media fully removed). */
  async editMessageWithFiles(
    chatId: number,
    messageId: number,
    items: { file?: File; existing?: FileEnvelope }[],
    caption?: string,
  ) {
    const chat = this.chats.find((c) => c.id === chatId)
    if (!chat) throw new Error('Чат не найден')

    const newFiles = items.filter((i): i is { file: File } => !!i.file).map((i) => i.file)
    const uploaded = newFiles.length > 0 ? await this.uploadFileEntries(chat, newFiles) : []
    let uploadedIdx = 0
    const entries: FileEnvelope[] = items.map((i) => (i.existing ? i.existing : uploaded[uploadedIdx++]))

    let newText: string
    if (entries.length > 0) {
      const envelope: Record<string, unknown> = { type: 'album', files: entries }
      if (caption) envelope.caption = caption
      newText = JSON.stringify(envelope)
    } else {
      newText = caption ?? ''
    }
    await this.editMessage(chatId, messageId, newText)
  }

  /** Uploads `bytes` as one attachment, transparently switching to the
   * chunked init/chunk/complete endpoints once it's past `chunkBytes` --
   * a flaky connection then only has to retry the one failing chunk
   * instead of the whole file. Below that threshold it's a single PUT,
   * unchanged from before chunking existed. */
  private async uploadBytes(
    chatId: number,
    bytes: ArrayBuffer,
    chunkBytes: number,
  ): Promise<{ id: number; size: number; createdAt: string }> {
    if (bytes.byteLength <= chunkBytes) {
      return api.chat.uploadAttachment(chatId, bytes)
    }
    const { id } = await api.chat.initAttachmentUpload(chatId)
    try {
      for (let offset = 0; offset < bytes.byteLength; offset += chunkBytes) {
        await api.chat.uploadAttachmentChunk(id, bytes.slice(offset, offset + chunkBytes))
      }
      return await api.chat.completeAttachmentUpload(id)
    } catch (error) {
      void api.chat.cancelAttachmentUpload(id).catch(() => {})
      throw error
    }
  }

  private async uploadFileEntries(chat: ChatSummary, files: File[]): Promise<FileEnvelope[]> {
    if (files.length === 0) return []
    const limit = await api.chat.attachmentLimit()
    for (const f of files) {
      if (f.size > limit.maxBytes) {
        throw new Error(`Файл «${f.name}» слишком большой -- лимит ${Math.round(limit.maxBytes / 1024 / 1024)} МБ`)
      }
    }

    const entries: FileEnvelope[] = []
    if (chat.type === 'direct_secret') {
      if (!chat.peer?.publicKey) {
        throw new Error('У собеседника ещё нет ключа шифрования -- попросите его зайти в приложение хотя бы раз')
      }
      const user = authStore.user!
      const keyPair = await ensureKeyPair(user.username, user.publicKey)
      for (const f of files) {
        const raw = await f.arrayBuffer()
        const { ciphertext, nonce } = await encryptFile(keyPair.privateKey, chat.peer.publicKey, raw)
        const uploaded = await this.uploadBytes(chat.id, ciphertext, limit.chunkBytes)
        entries.push({
          attachmentId: uploaded.id,
          filename: f.name,
          mimeType: f.type || 'application/octet-stream',
          size: f.size,
          nonce,
        })
      }
    } else {
      for (const f of files) {
        const raw = await f.arrayBuffer()
        const uploaded = await this.uploadBytes(chat.id, raw, limit.chunkBytes)
        entries.push({
          attachmentId: uploaded.id,
          filename: f.name,
          mimeType: f.type || 'application/octet-stream',
          size: f.size,
        })
      }
    }
    return entries
  }

  /** Downloads an attachment from `chatId`, returning it as a Blob ready to
   * preview inline or save. Cloud attachments come back already plaintext
   * (the server decrypts them with CloudCipher); secret ones need
   * client-side E2E decryption first. */
  async downloadFile(chatId: number, file: FileEnvelope, signal?: AbortSignal): Promise<Blob> {
    const chat = this.chats.find((c) => c.id === chatId)
    if (!chat) throw new Error('Чат не найден')
    const cacheableMessage = () => {
      if (!isAndroidApp || !canCacheChat(chat) || file.size > MAX_CACHED_FILE_BYTES || !this.chats.includes(chat)) return
      return this.messagesByChat[chatId]?.find(message => canCacheMessage(message) &&
        message.files?.some(item => item.attachmentId === file.attachmentId))
    }
    if (cacheableMessage()) {
      const cached = await androidChatCache.file(chatId, file.attachmentId)
      signal?.throwIfAborted()
      if (cached && cacheableMessage()) return cached
    }
    const raw = await api.chat.downloadAttachment(file.attachmentId, signal)
    if (chat.type === 'direct_secret') {
      if (!chat.peer?.publicKey || !file.nonce) throw new Error('Не удалось расшифровать файл')
      const user = authStore.user!
      const keyPair = await ensureKeyPair(user.username, user.publicKey)
      const plainBuf = await decryptFile(keyPair.privateKey, chat.peer.publicKey, raw, file.nonce)
      return new Blob([plainBuf], { type: file.mimeType })
    }
    const blob = new Blob([raw], { type: file.mimeType })
    const message = cacheableMessage()
    if (message) void androidChatCache.saveFile(chatId, file, message.id, blob)
    return blob
  }

  /** Forwards one message into another chat, preserving its structure --
   * text, media/album (incl. voice/video-circle kind + duration), location,
   * poll and checklist all survive. Files are downloaded (decrypting them
   * first if the source chat is E2E) and re-uploaded to the target chat
   * rather than reusing the original attachmentId: a target chat member
   * generally isn't authorized to download an attachment that belongs to a
   * different chat, and a secret chat's files are encrypted for that
   * chat's own key pair, not the target's. `from` is the attribution label
   * to show, or null to forward without one. */
  async forwardMessage(
    sourceChatId: number,
    targetChatId: number,
    message: DecryptedMessage,
    from: string | null,
    stripCaption = false,
    deferred = false,
    topicId?: number,
  ) {
    if (message.viewOnce) throw new Error('Сообщение с ограниченным просмотром нельзя переслать')
    const targetChat = this.chats.find((c) => c.id === targetChatId)
    if (!targetChat) throw new Error('Чат не найден')

    let inner: string
    let policy: InteractionPolicy | undefined
    if (message.files && message.files.length > 0) {
      const originals = message.files
      const blobs = await Promise.all(originals.map((f) => this.downloadFile(sourceChatId, f)))
      const files = blobs.map((blob, i) => new File([blob], originals[i].filename, { type: originals[i].mimeType }))
      const entries = await this.uploadFileEntries(targetChat, files)
      entries.forEach((e, i) => {
        e.kind = originals[i].kind
        e.duration = originals[i].duration
        e.contour = originals[i].contour
        e.stickerSource = originals[i].stickerSource
      })
      const envelope: Record<string, unknown> = { type: 'album', files: entries }
      if (message.caption && !stripCaption) envelope.caption = message.caption
      inner = JSON.stringify(envelope)
    } else if (message.location) {
      const { lat, lng, label } = message.location
      inner = JSON.stringify({ type: 'location', lat, lng, label })
    } else if (message.poll) {
      policy = {
        kind: 'poll', allowOthers: false, allowForward: false, forwarded: true, source: message.id,
        multiple: message.poll.multiple, anonymous: message.poll.anonymous,
        keys: message.interaction?.keys ?? message.poll.options.map((_, i) => i),
      }
      inner = JSON.stringify({ type: 'poll', question: message.poll.question, options: message.poll.options,
        multiple: policy.multiple, anonymous: policy.anonymous, keys: policy.keys })
    } else if (message.checklist) {
      policy = { kind: 'checklist', allowOthers: false, allowForward: false, forwarded: true, source: message.id,
        keys: message.interaction?.keys ?? message.checklist.items.map((_, i) => i) }
      inner = JSON.stringify({ type: 'checklist', title: message.checklist.title, items: message.checklist.items, keys: policy.keys })
    } else {
      inner = message.text
    }

    await this.sendToChat(targetChatId, JSON.stringify({ type: 'forward', from, inner }), undefined, undefined, deferred, topicId ?? null, policy)
  }

  /** Edits a text message this user sent -- only sender-owned, non-file,
   * non-deleted messages are editable server-side; this doesn't re-check
   * that locally, the server call just fails if it isn't. */
  async editMessage(chatId: number, messageId: number, newText: string, interaction?: InteractionPolicy) {
    const original = this.messagesByChat[chatId]?.find(message => message.id === messageId)
    if (original?.replyQuote) newText = JSON.stringify({ type: 'quoted-reply', text: newText,
      sensitive: original.sensitive, replyQuote: original.replyQuote })

    const chat = this.chats.find((c) => c.id === chatId)
    if (!chat) throw new Error('Чат не найден')

    // X: was `chat.type === 'direct_cloud'` -- correct when this only had to
    // distinguish direct_cloud from direct_secret, but AN routes group/
    // channel/conference/saved through this same editMessage() now too
    // (poll/checklist edits, live-location updates below). All of those are
    // server-encrypted, same as direct_cloud, but aren't 'direct_cloud'
    // themselves -- they fell into the E2E branch and threw on
    // `chat.peer.publicKey` being undefined (those chat types have no
    // `peer` at all). Use the same isServerEncrypted() check every other
    // send/receive path here already relies on.
    let sent: ChatEnvelopeMessageView
    if (this.isServerEncrypted(chat)) {
      sent = await api.chats.editMessage(chatId, messageId, { text: newText, interaction })
    } else {
      if (!chat.peer?.publicKey) {
        throw new Error('У собеседника ещё нет ключа шифрования -- попросите его зайти в приложение хотя бы раз')
      }
      const user = authStore.user!
      const keyPair = await ensureKeyPair(user.username, user.publicKey)
      const { ciphertext, nonce } = await encryptMessage(keyPair.privateKey, chat.peer.publicKey, newText)
      sent = await api.chats.editMessage(chatId, messageId, { ciphertext, nonce, interaction })
    }

    this.invalidateTimeline(chatId)
    await this.handleChatMessageEdited(chatId, sent)
    if (interaction) await this.refreshInteraction(chatId, messageId)
  }

  async deleteMessage(chatId: number, messageId: number) {
    const result = await api.chats.deleteMessage(chatId, messageId)
    this.invalidateTimeline(chatId)
    this.handleChatMessageDeleted(chatId, messageId, result?.lastMessage)
  }

  /** Clears the shared conversation while keeping its membership. */
  async clearChat(chatId: number) {
    await api.chats.clear(chatId)
    this.invalidateTimeline(chatId)
    this.handleChatCleared(chatId)
  }

  /** Deletes the chat itself, for both members. */
  async deleteChat(chatId: number) {
    await api.chats.remove(chatId)
    if (isAndroidApp) androidChatCache.forgetChat(chatId)
    this.invalidateTimeline(chatId)
    this.chats = this.chats.filter((c) => c.id !== chatId)
    delete this.messagesByChat[chatId]
    delete this.pinnedByChat[chatId]
  }

  async setAutoDelete(chatId: number, seconds: number) {
    await api.chats.setAutoDelete(chatId, seconds)
    if (isAndroidApp) androidChatCache.forgetChat(chatId)
    const chat = this.chats.find((c) => c.id === chatId)
    if (chat) chat.autoDeleteSeconds = seconds
    this.saveAndroidChatList()
  }

  /** Sets the chat's shared-with-everyone background (empty string clears
   * it, falling back to each member's own default). */
  async setChatBackground(chatId: number, background: string) {
    await api.chats.setBackground(chatId, background)
    const chat = this.chats.find((c) => c.id === chatId)
    if (chat) chat.background = background
  }

  async setChatPins(chatIds: number[], pinned: boolean, folder: string) {
    try {
      for (const id of chatIds) await api.chats.setPin(id, pinned, folder)
    } finally {
      await this.refreshSidebar()
    }
  }

  async reorderPinnedChats(chatIds: number[], folder: string) {
    await api.chats.reorderPinned(chatIds, folder)
    await this.refreshSidebar()
  }

  async setMarkedUnread(chatId: number, unread: boolean) {
    await api.chats.setMarkedUnread(chatId, unread)
    this.applyMarkedUnread(chatId, unread)
  }

  private applyMarkedUnread(chatId: number, unread: boolean) {
    const chat = this.chats.find(entry => entry.id === chatId)
    if (chat && Boolean(chat.markedUnread) !== unread) {
      chat.markedUnread = unread
      this.saveAndroidChatList()
    }
  }

  async setArchived(chatId: number, archived: boolean) {
    await api.chats.setArchived(chatId, archived)
    const chat = this.chats.find((entry) => entry.id === chatId)
    if (chat) chat.archived = archived
  }

  private async refreshSidebar() {
    const user = authStore.user?.username
    const chats = await api.chats.list()
    if (!user || authStore.user?.username !== user) return
    const byId = new Map(chats.map((chat) => [chat.id, chat]))
    for (const chat of this.chats) {
      const latest = byId.get(chat.id)
      if (!latest) continue
      chat.pinOrder = latest.pinOrder
      chat.folderPins = latest.folderPins
      chat.archived = latest.archived
    }
  }

  /** Renames a group chat (owner-only, enforced server-side). */
  async renameChat(chatId: number, title: string) {
    const { title: saved } = await api.chats.rename(chatId, title)
    const chat = this.chats.find((c) => c.id === chatId)
    if (chat) chat.title = saved
  }

  private wantConnected = false
  private reconnectDelay = 1000
  private reconnectTimer = 0

  // Reactive connection state for the header's WS status icon (K).
  // `reconnectAt` is the epoch-ms timestamp of the next scheduled retry --
  // the UI derives a "seconds remaining" countdown from it with its own tick.
  wsStatus = $state<'connecting' | 'connected' | 'disconnected'>('disconnected')
  reconnectAt = $state<number | undefined>(undefined)

  connect() {
    this.wantConnected = true
    this.openSocket()
    // Laptop sleep/wifi drop doesn't always fire a close event promptly --
    // catching up the moment the tab becomes visible again means a missed
    // push gets noticed a lot sooner than waiting on TCP timeouts.
    document.addEventListener('visibilitychange', this.onVisibilityChange)
  }

  private onVisibilityChange = () => {
    if (document.visibilityState === 'visible' && this.wantConnected && !this.ws) {
      this.openSocket()
    }
  }

  private openSocket() {
    if (this.ws) return
    this.wsStatus = 'connecting'
    this.reconnectAt = undefined
    const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const ws = new WebSocket(`${protocol}//${location.host}/api/chat/ws`)
    this.ws = ws
    ws.onopen = () => {
      const reconnected = this.reconnectDelay > 1000
      if (reconnected) this.timelineCache.clear()
      this.reconnectDelay = 1000
      this.wsStatus = 'connected'
      if (isAndroidApp) void authStore.revalidateOffline()
      void directCallStore.refresh()
      window.addEventListener('storage', this.onOutboxStorage)
      if (reconnected && this.chatsLoaded) {
        const chatId = this.activeChatId
        const topicId = this.activeTopicId
        void this.loadChats().then(async () => {
          if (!chatId || chatId !== this.activeChatId || topicId !== this.activeTopicId) return
          const chat = this.chats.find((item) => item.id === chatId)
          if (chat?.type === 'group') await this.loadTopics(chatId)
          if ((isAndroidApp && chat) || (topicId && this.topicForChat(chatId) === topicId)) await this.loadChatMessages(chatId)
        }).catch(() => {})
      } else {
        void this.refreshOutboxPresence().catch(() => {})
      }
    }
    ws.onmessage = (e) => void this.handlePush(e.data)
    ws.onclose = () => {
      if (this.ws !== ws) return
      this.ws = undefined
      this.timelineCache.clear()
      if (!this.wantConnected) return
      this.wsStatus = 'disconnected'
      clearTimeout(this.reconnectTimer)
      this.reconnectAt = Date.now() + this.reconnectDelay
      this.reconnectTimer = window.setTimeout(() => this.openSocket(), this.reconnectDelay)
      this.reconnectDelay = Math.min(this.reconnectDelay * 2, 15000)
    }
  }

  disconnect() {
    this.secretSearchCache.clear()
    this.timelineCache.clear()
    this.timelineRequests.clear()
    window.removeEventListener('storage', this.onOutboxStorage)
    clearTimeout(this.outboxRetry)
    this.wantConnected = false
    this.wsStatus = 'disconnected'
    this.reconnectAt = undefined
    clearTimeout(this.reconnectTimer)
    document.removeEventListener('visibilitychange', this.onVisibilityChange)
    this.ws?.close()
    this.ws = undefined
    this.contacts = []
    this.contactsLoaded = false
    this.messagesByUser = {}
    this.chats = []
    mutedChats.reset()
    this.chatsLoaded = false
    this.chatListLoad = undefined
    this.messagesByChat = {}
    this.pinnedByChat = {}
    this.lastMessagePreview = {}
    this.activeChatId = undefined
    this.sidebarFolder = 'all'
    this.activeTopicId = undefined
    this.topicsByChat = {}
    this.topicLoads.clear()
    directCallStore.reset()
  }

  private async handlePush(raw: string) {
    let data: {
      type?: string
      message?: ChatMessageView
      chatId?: number
      messageId?: number
      lastMessage?: ChatLastMessagePreview | null
      archived?: boolean
      unread?: boolean
      unarchived?: boolean
      mutedUntil?: number
      seconds?: number
      chat?: ChatSummary
      call?: DirectCallView
      from?: string
      displayName?: string
      avatar?: string
      title?: string
      background?: string
      username?: string
      online?: boolean
    }
    try {
      data = JSON.parse(raw)
    } catch {
      return
    }
    if (data.chatId != null && data.type && TIMELINE_PUSH_EVENTS.has(data.type)) {
      this.invalidateTimeline(data.chatId)
    }
    if (isAndroidApp && data.chatId != null && data.type &&
        ['chat-deleted', 'chat-auto-delete', 'chat-topics-changed'].includes(data.type)) {
      androidChatCache.forgetChat(data.chatId)
    }
    if (data.unarchived && data.chatId != null) {
      const chat = this.chats.find((entry) => entry.id === data.chatId)
      if (chat) chat.archived = false
    }
    if (data.type === 'direct-call' && data.call) {
      directCallStore.receive(data.call)
      return
    }
    if (data.type === 'chat-folders-changed') {
      void customFolders.sync(authStore.user?.username)
      return
    }
    if (data.type === 'presence' && typeof data.username === 'string' && typeof data.online === 'boolean') {
      presenceStore.set(data.username, data.online)
      if (data.online) {
        this.handleOutboxReminders()
        void this.flushSecretOutbox()
      }
      return
    }
    if (data.type === 'message' && data.message) {
      await this.handleLegacyPush(data.message)
    } else if (data.type === 'chat-message' && data.chatId != null && data.message) {
      await this.handleChatPush(data.chatId, data.message as unknown as ChatEnvelopeMessageView)
    } else if (data.type === 'chat-message-edited' && data.chatId != null && data.message) {
      await this.handleChatMessageEdited(data.chatId, data.message as unknown as ChatEnvelopeMessageView)
    } else if (data.type === 'chat-message-deleted' && data.chatId != null && data.messageId != null) {
      this.handleChatMessageDeleted(data.chatId, data.messageId, data.lastMessage)
    } else if (data.type === 'chat-cleared' && data.chatId != null) {
      this.handleChatCleared(data.chatId)
    } else if (data.type === 'chat-deleted' && data.chatId != null) {
      this.chats = this.chats.filter((c) => c.id !== data.chatId)
      delete this.messagesByChat[data.chatId]
      delete this.pinnedByChat[data.chatId]
    } else if (data.type === 'chat-archive' && data.chatId != null && data.archived != null) {
      const chat = this.chats.find((entry) => entry.id === data.chatId)
      if (chat) chat.archived = data.archived
    } else if (data.type === 'chat-unread' && data.chatId != null && data.unread != null) {
      this.applyMarkedUnread(data.chatId, data.unread)
    } else if (data.type === 'chat-mute' && data.chatId != null && data.mutedUntil != null) {
      mutedChats.apply(data.chatId, data.mutedUntil)
    } else if (data.type === 'chat-auto-delete' && data.chatId != null && data.seconds != null) {
      const chat = this.chats.find((c) => c.id === data.chatId)
      if (chat) chat.autoDeleteSeconds = data.seconds
    } else if (data.type === 'chat-renamed' && data.chatId != null && data.title != null) {
      const chat = this.chats.find((c) => c.id === data.chatId)
      if (chat) chat.title = data.title
    } else if (data.type === 'chat-background-changed' && data.chatId != null) {
      const chat = this.chats.find((c) => c.id === data.chatId)
      if (chat) chat.background = data.background ?? ''
    } else if (data.type === 'chat-message-pinned' && data.chatId != null) {
      await this.loadPinned(data.chatId)
    } else if (data.type === 'chat-message-unpinned' && data.chatId != null) {
      await this.loadPinned(data.chatId)
    } else if (data.type === 'chat-reaction-changed' && data.chatId != null) {
      // No per-reaction payload is pushed (see setReaction on the server) --
      // simplest correct thing is to re-fetch the message list, which is
      // small enough in this app that it's not worth a finer-grained event.
      if (this.messagesByChat[data.chatId]) await this.refetchChatMessages(data.chatId)
    } else if (
      (data.type === 'chat-poll-vote-changed' || data.type === 'chat-checklist-changed') &&
      data.chatId != null
    ) {
      const id = data.messageId
      if (id != null && this.messagesByChat[data.chatId]?.some(message => message.id === id)) {
        await this.refreshInteraction(data.chatId, id).catch(() => {})
      }
    } else if (data.type === 'chat-member-role-changed' && data.chatId != null) {
      // Only affects whether *this* account can post in a channel -- cheap
      // enough to just re-fetch the one chat's role rather than the whole list.
      const chats = await api.chats.list()
      const updated = chats.find((c) => c.id === data.chatId)
      if (updated) this.chats = this.chats.map((c) => (c.id === data.chatId ? { ...c, role: updated.role } : c))
    } else if ((data.type === 'chat-topics-changed' || data.type === 'chat-topic-read') && data.chatId != null) {
      await this.loadTopics(data.chatId)
    } else if (data.type === 'chat-created' && data.chat) {
      // Someone added this account to a group (or a conference chat it
      // hadn't seen yet) -- pick it up without needing a manual refresh.
      if (!this.chats.some((c) => c.id === data.chat!.id)) {
        this.chats = [...this.chats, data.chat]
      }
    }
    if (data.chatId != null || data.type === 'chat-created') this.saveAndroidChatList()
  }

  private async handleChatMessageEdited(chatId: number, m: ChatEnvelopeMessageView) {
    const chat = this.chats.find((c) => c.id === chatId)
    if (!chat) return
    if (chat.lastMessage?.id === m.id) this.setLastMessage(chat, m)
    const cacheable = isAndroidApp && canCacheChat(chat)
    if (!cacheable && !this.messagesByChat[chatId]?.some((message) => message.id === m.id)) return
    const decrypted = await this.decryptEnvelope(m, chat)
    if (cacheable) {
      void androidChatCache.updateMessage(chatId, m.id, canCacheMessage(decrypted) ? decrypted : undefined)
      this.saveAndroidChatList()
    }
    const list = this.messagesByChat[chatId]
    if (list) this.messagesByChat[chatId] = list.map((message) => message.id === m.id ? decrypted : message)
  }

  private handleChatMessageDeleted(chatId: number, messageId: number, lastMessage?: ChatLastMessagePreview | null) {
    if (isAndroidApp) void androidChatCache.updateMessage(chatId, messageId)
    const chat = this.chats.find((c) => c.id === chatId)
    if (chat?.lastMessage?.id === messageId) {
      chat.lastMessage = lastMessage ?? undefined
      void this.loadLastMessagePreview(chat)
    }
    const list = this.messagesByChat[chatId]
    if (list) this.messagesByChat[chatId] = list.filter((m) => m.id !== messageId)
    const pinned = this.pinnedByChat[chatId]
    if (pinned?.some((m) => m.id === messageId)) {
      this.pinnedByChat[chatId] = pinned.filter((m) => m.id !== messageId)
    }
    this.saveAndroidChatList()
  }

  private handleChatCleared(chatId: number) {
    if (isAndroidApp) androidChatCache.forgetChat(chatId)
    const chat = this.chats.find((c) => c.id === chatId)
    if (chat) chat.lastMessage = undefined
    delete this.lastMessagePreview[chatId]
    this.messagesByChat[chatId] = []
    this.pinnedByChat[chatId] = []
    this.saveAndroidChatList()
  }

  private async handleLegacyPush(m: ChatMessageView) {
    let contact = this.contacts.find((c) => c.username === m.from)
    if (!contact) {
      // First message from someone not yet in our contact list -- the
      // server auto-adds both directions on send, so refetch to pick them
      // up rather than dropping the message.
      await this.loadContacts()
      contact = this.contacts.find((c) => c.username === m.from)
      if (!contact) return
    }

    const decrypted = await this.decryptOne(m, contact.publicKey)
    const list = this.messagesByUser[m.from]
    if (list) {
      this.messagesByUser[m.from] = [...list, decrypted]
    }
    if (this.activeUsername !== m.from) {
      contact.unreadCount += 1
      // J1 mute check needs a chatId -- this legacy (pre-`chats`) push path
      // is keyed by username, so look up the matching chat if one exists.
      const legacyChatId = this.chats.find((c) => c.peer?.username === m.from)?.id
      this.notify(legacyChatId, contact.displayName, decrypted, m.from)
    }
  }

  private async handleChatPush(chatId: number, m: ChatEnvelopeMessageView) {
    let chat = this.chats.find((c) => c.id === chatId)
    const loaded = !!chat
    if (!chat) {
      await this.loadChats()
      chat = this.chats.find((c) => c.id === chatId)
      if (!chat) return
    }

    if ((chat.lastMessage?.id ?? 0) < m.id) this.setLastMessage(chat, m)
    const decrypted = await this.decryptEnvelope(m, chat)
    const list = this.messagesByChat[chatId]
    const topicVisible = !m.topicId || (this.activeChatId === chatId && this.activeTopicId === m.topicId)
    if (topicVisible && list && !list.some((message) => message.id === m.id)) {
      this.messagesByChat[chatId] = [...list, decrypted]
      if (isAndroidApp && canCacheChat(chat) && this.activeChatId === chatId &&
          this.activeTopicId === (m.topicId || undefined)) {
        this.saveAndroidTimeline(chatId, this.activeTopicId, this.messagesByChat[chatId])
      }
    }
    if (m.topicId) {
      if (topicVisible) this.acknowledgeActiveTopic()
      else void this.loadTopics(chatId).catch(() => {})
      if (!topicVisible) {
        this.notify(chatId, chat.title, decrypted, m.from, `#/chat/g/${chatId}/t/${m.topicId}`)
      }
      return
    }
    if (decrypted.phoneCall && m.from === authStore.user?.username) return
    if (this.activeChatId !== chatId) {
      if (loaded) chat.unreadCount += 1
      const href = chat.type === 'service' ? `#/chat/g/${chatId}` : undefined
      this.notify(chatId, chat.peer?.displayName ?? (href ? 'Frunicate' : m.from), decrypted, m.from, href)
    } else if (chat.type === 'service') {
      void this.refetchChatMessages(chatId).catch(() => {})
    }
  }

  // J1: "Заглушить" (ProfileViewerModal action row) -- muted chats still get
  // the unread counter above (that's a factual badge, not a notification),
  // just no toast/native popup for it.
  private notify(chatId: number | undefined, title: string, decrypted: DecryptedMessage, fromUsername: string, href = `#/chat/${fromUsername}`) {
    if (chatId != null && mutedChats.isMuted(chatId)) return
    const preview = messagePreviewText(decrypted)
    toastStore.show({
      title,
      body: preview,
      onClick: () => router.navigate(href),
    })
    if (notificationPrefs.enabled && document.visibilityState !== 'visible') {
      if (isAndroidApp) {
        if (chatId != null) void androidRequest('notify', { kind: 'message', chat: chatId })
        return
      }
      const n = new Notification(title, { body: preview })
      n.onclick = () => {
        window.focus()
        router.navigate(href)
      }
    }
  }
}

export const chatStore = new ChatStore()
