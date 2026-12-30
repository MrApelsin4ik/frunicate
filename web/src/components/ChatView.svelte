<script lang="ts">
  import { androidRequest, isAndroidApp, saveAndroidDocument } from '../lib/android'
  import { onDestroy, onMount, tick, untrack } from 'svelte'
  import { router } from '../lib/stores/router.svelte'
  import { directCallStore } from '../lib/stores/incomingCall.svelte'
  import { chatStore, phoneCallLabel, type DecryptedMessage, type FileEnvelope } from '../lib/stores/chat.svelte'
  import { mutedChats } from '../lib/stores/mutedChats.svelte'
  import { chatPrefs, type DeleteScope } from '../lib/stores/chatPrefs.svelte'
  import { messageVisibility } from '../lib/stores/messageVisibility.svelte'
  import { chatAppearance, type ChatBackground } from '../lib/stores/chatAppearance.svelte'
  import { vaultStore } from '../lib/stores/vault.svelte'
  import { resizeImageToDataUrl } from '../lib/imageResize'
  import ChatLoadingSkeleton from './ChatLoadingSkeleton.svelte'
  import VaultUnlockModal from './VaultUnlockModal.svelte'
  import ComposerMediaPicker from './ComposerMediaPicker.svelte'
  import { liveGeo } from '../lib/stores/liveGeo.svelte'
  import InteractionOptions from './InteractionOptions.svelte'
  import PeopleAvatars from './PeopleAvatars.svelte'
  import type { InteractionPolicy, LiveGeoOptions } from '../lib/api/client'
  import { toastStore } from '../lib/stores/toast.svelte'
  import { animatedEmojiUrl } from '../lib/animatedEmoji'
  import { privacyPrefs } from '../lib/stores/privacyPrefs.svelte'
  import { authStore } from '../lib/stores/auth.svelte'
  import { api, ApiError, type DirectChatType, type UserSearchResult, type ChatMemberView, type ChatSummary, type MessageSearchHit, type MessageSearchFilters, type StickerPack, type StickerItem } from '../lib/api/client'
  import { markRoomCreated, setRoomMeta } from '../lib/stores/roomCreation'
  import { randomRoomCode } from '../lib/roomCode'
  import { renderMarkdown } from '../lib/markdown'
  import { emojiOnlyCount } from '../lib/emoji'
  import { searchEmoji, type EmojiEntry } from '../lib/emojiSuggestions'
  import { fuzzyMatch } from '../lib/fuzzyMatch'
  import { contactOverrides } from '../lib/stores/contactOverrides.svelte'
  import ProfileViewerModal from './ProfileViewerModal.svelte'
  import ChatBackgroundModal from './ChatBackgroundModal.svelte'
  import FolderEditorModal from './FolderEditorModal.svelte'
  import CameraCaptureModal from './CameraCaptureModal.svelte'
  import PhotoEditorModal from './PhotoEditorModal.svelte'
  import VideoEditorModal from './VideoEditorModal.svelte'
  import StickerPacksModal from './StickerPacksModal.svelte'
  import LocationShareModal from './LocationShareModal.svelte'
  import LocationViewModal from './LocationViewModal.svelte'
  import MapView from './MapView.svelte'
  import { customFolders, type CustomFolder, type FolderIcon } from '../lib/stores/customFolders.svelte'
  import Avatar from './Avatar.svelte'
  import AppHeader from './AppHeader.svelte'
  import AppMenuButton from './AppMenuButton.svelte'
  import { rememberVideoNoteCamera, videoNoteCamera, type VideoNoteCamera } from '../lib/videoNoteCamera'
  import Icon, { type IconName } from './Icon.svelte'
  import VideoContourEditor from './VideoContourEditor.svelte'
  import { contourClipPath, type ContourPoint } from '../lib/media/videoContour'
  import VideoThumbnail from './VideoThumbnail.svelte'
  import AttachmentBubble from './AttachmentBubble.svelte'
  import { startRecording, type RecordingSession } from '../lib/mediaRecorder'
  import { audioPlayerStore } from '../lib/stores/audioPlayer.svelte'
  import { presenceStore } from '../lib/stores/presence.svelte'

  // H/AN: "saved" routes Избранное through this exact component instead of
  // the separate full-screen ConferenceChatPanel it used to share with
  // conference/group/channel chat -- gets it the whole normal pipeline
  // (sidebar, media/polls/forwards/search/pins/view-once/spoilers/...) for
  // free instead of the much smaller feature set that panel hand-rolled.
  // AN extends the same trick to group/channel chats (groupChatId, opened
  // by id like clicking a chat in the sidebar already does) and conference
  // chats (conferenceRoomCode, opened/joined by room code). Exactly one of
  // username/saved/groupChatId/conferenceRoomCode is meaningful at a time.
  let {
    username: pageUsername,
    saved: pageSaved = false,
    groupChatId: pageGroupChatId,
    conferenceRoomCode: pageConferenceRoomCode,
    activeConference,
    activeConferenceCanWrite = true,
    sharedStickerPack,
  }: {
    username?: string
    saved?: boolean
    groupChatId?: number
    conferenceRoomCode?: string
    activeConference?: string
    activeConferenceCanWrite?: boolean
    sharedStickerPack?: string
  } = $props()

  let conferenceChatRoute = $state('#/chat')
  const chatRoute = $derived(activeConference ? conferenceChatRoute : router.hash)
  const segments = $derived(activeConference ? chatRoute.split('?')[0].slice(2).split('/') : router.segments)
  const saved = $derived(activeConference ? segments[1] === 'saved' : pageSaved)
  const groupChatId = $derived(activeConference
    ? segments[1] === 'g' && segments[2] ? Number(segments[2]) : undefined
    : pageGroupChatId)
  const conferenceRoomCode = $derived(activeConference
    ? segments[1] === 'c' ? segments[2] : undefined
    : pageConferenceRoomCode)
  const username = $derived(activeConference
    ? !saved && groupChatId === undefined && !conferenceRoomCode ? segments[1] : undefined
    : pageUsername)

  const archiveOpen = $derived(new URLSearchParams(chatRoute.split('?')[1]).get('archive') === '1')

  function sidebarHref(path: string) {
    return archiveOpen && path.startsWith('#/chat') ? `${path}?archive=1` : path
  }

  function navigateChat(path: string) {
    if (activeConference) conferenceChatRoute = sidebarHref(path)
    else router.navigate(sidebarHref(path))
  }

  function closeArchive() {
    if (activeConference) conferenceChatRoute = '#/chat'
    else router.navigate('#/chat')
  }

  const topicIdInRoute = $derived(groupChatId && segments[3] === 't' ? Number(segments[4]) || undefined : undefined)

  function topicHref(chatId: number, topicId?: number) {
    return `#/chat/g/${chatId}${topicId ? `/t/${topicId}` : ''}`
  }

  const chatType: DirectChatType = $derived(username && segments[2] === 'secret' ? 'direct_secret' : 'direct_cloud')
  const conferencePin = $derived(activeConference
    ? chatStore.chats.find((chat) => chat.type === 'conference' && chat.conferenceRoomCode === activeConference)
    : undefined)

  const offline = $derived(isAndroidApp && authStore.offline)
  let historyLoading = $state(false)
  let chatListError = $state(false)

  $effect(() => {
    if (offline) return
    untrack(() => {
      if (!chatStore.contactsLoaded) void chatStore.loadContacts().catch(() => {})
      if (!chatStore.chatsLoaded) void chatStore.loadChats().then(() => { chatListError = false }).catch(() => { chatListError = true })
      if (!chatStore.blockedLoaded) void chatStore.loadBlocked().catch(() => {})
    })
  })

  function formatPreviewTime(iso: string): string {
    const d = new Date(iso)
    const today = new Date()
    if (d.toDateString() === today.toDateString()) return formatTime(iso)
    return d.toLocaleDateString([], { day: 'numeric', month: 'short' })
  }

  $effect(() => {
    const route = chatRoute
    const peer = username
    const room = conferenceRoomCode
    const group = groupChatId
    const topic = topicIdInRoute
    const isSaved = saved
    const type = chatType
    let cancelled = false
    untrack(() => {
      readingScope = undefined
      unreadStart = undefined
      showLatest = false
      scrollRevision++
    })
    historyLoading = Boolean(peer || room || group || isSaved)
    chatStore.activeUsername = isSaved ? authStore.user?.username : peer
    chatStore.activeChatId = undefined
    chatStore.activeTopicId = undefined

    async function open() {
      if (group != null && !chatStore.chats.some((chat) => chat.id === group)) {
        await chatStore.loadChats()
      }
      const chat = isSaved ? await chatStore.openSavedChat()
        : room ? await chatStore.openConferenceChat(room)
        : group != null ? chatStore.chats.find((chat) => chat.id === group)
        : peer ? await chatStore.openChat(peer, type)
        : undefined
      if (!chat || cancelled || chatRoute !== route) return
      if (chat.type === 'group' && (chat.topicsEnabled || topic)) await chatStore.loadTopics(chat.id)
      if (cancelled || chatRoute !== route) return
      if (chat.markedUnread && !offline) void chatStore.setMarkedUnread(chat.id, false).catch(() => {})
      if (chatStore.topicsByChat[chat.id]?.length || topic) {
        chatStore.activeChatId = chat.id
        if (!topic || !chatStore.topicsByChat[chat.id]?.some((item) => item.id === topic)) return
        chatStore.activeTopicId = topic
        chatStore.messagesByChat[chat.id] = []
        chatStore.pinnedByChat[chat.id] = []
      } else {
        chatStore.activeChatId = chat.id
      }
      enteringUnread = topic
        ? chatStore.topicsByChat[chat.id]?.find(item => item.id === topic)?.unreadCount
        : chat.unreadCount
      const history = loadOpenedChat(chat.id)
      void chatStore.loadPinned(chat.id, true).catch(() => {})
      await history
    }

    untrack(() => {
      void open().catch((err) => {
        if (!cancelled && !offline) sendError = err instanceof Error ? err.message : 'Не удалось загрузить чат'
      }).finally(() => { if (!cancelled) historyLoading = false })
    })
    return () => { cancelled = true }
  })

  onDestroy(() => {
    chatStore.activeUsername = undefined
    chatStore.activeChatId = undefined
    chatStore.activeTopicId = undefined
  })

  // Saved Messages has no other party -- render it with yourself as the
  // "contact" (same trick Telegram itself uses internally), so every other
  // derivation/handler below that expects a ChatPeer-shaped contact just
  // works unmodified.
  const selfContact = $derived(
    authStore.user
      ? {
          username: authStore.user.username,
          displayName: authStore.user.displayName,
          avatar: authStore.user.avatar,
          avatars: authStore.user.avatars,
          publicKey: authStore.user.publicKey,
          isBot: false,
          bio: authStore.user.bio,
        }
      : undefined,
  )

  // AN: group/channel/conference chats have no single "other party" either
  // -- same trick as selfContact above, a synthetic ChatPeer-shaped stand-in
  // built from the chat's own title, so the rest of the component (header,
  // profile-modal trigger, etc) doesn't need its own separate code path.
  const activeChatRecord = $derived(chatStore.chats.find((c) => c.id === chatStore.activeChatId))
  const groupTopics = $derived(chatStore.topicsByChat[groupChatId ?? -1] ?? [])
  const selectedTopic = $derived(groupTopics.find((item) => item.id === topicIdInRoute))
  const canManageTopics = $derived(activeChatRecord?.type === 'group' &&
    (activeChatRecord.role === 'owner' || activeChatRecord.role === 'admin'))
  let topicEditor = $state<{ id?: number; title: string; closed: boolean; general?: boolean }>()
  let topicBusy = $state(false)
  let topicError = $state('')

  function openTopicEditor(topic?: typeof selectedTopic) {
    topicError = ''
    topicEditor = topic ? { id: topic.id, title: topic.title, closed: topic.closed, general: topic.general }
      : { title: '', closed: false }
  }

  async function saveTopic(e: SubmitEvent) {
    e.preventDefault()
    if (!topicEditor) return
    const { id, title, closed, general } = topicEditor
    await updateTopics(id ? { title, closed: general ? undefined : closed } : { title }, id)
  }

  async function updateTopics(body: { title?: string; enable?: boolean; closed?: boolean }, id?: number) {
    if (groupChatId == null || topicBusy) return
    const group = groupChatId
    topicError = ''
    topicBusy = true
    try {
      await chatStore.changeTopic(group, body, id)
      topicEditor = undefined
      chatMenuOpen = false
    } catch (err) {
      topicError = err instanceof Error ? err.message : 'Не удалось сохранить тему'
    } finally {
      topicBusy = false
    }
  }

  const isServiceChat = $derived(activeChatRecord?.type === 'service')
  const isGroupLike = $derived(
    isServiceChat || activeChatRecord?.type === 'group' || activeChatRecord?.type === 'channel' || activeChatRecord?.type === 'conference',
  )
  const isChannelChat = $derived(activeChatRecord?.type === 'channel')
  let otpClock = $state(Date.now())
  $effect(() => {
    if (!isServiceChat) return
    otpClock = Date.now()
    const timer = window.setInterval(() => { otpClock = Date.now() }, 1000)
    return () => { clearInterval(timer) }
  })
  const canPostChannel = $derived(!isChannelChat || activeChatRecord?.role === 'owner' || activeChatRecord?.role === 'admin')
  const groupContact = $derived(
    isGroupLike
      ? {
          username: '',
          displayName: activeChatRecord?.title || (conferenceRoomCode ? `Конференция ${conferenceRoomCode}` : 'Чат'),
          avatar: '',
          avatars: [],
          publicKey: '',
          isBot: false,
          bio: '',
        }
      : undefined,
  )

  // A chat no longer implies being contacts (O) -- resolve identity from
  // whichever direct chat (cloud or secret) already exists for this
  // username first (openChat's $effect above creates one on the fly for
  // anyone found via search, contact or not), falling back to the contacts
  // list for the rare case a chat somehow isn't loaded yet.
  const contact = $derived(
    saved
      ? selfContact
      : isGroupLike
        ? groupContact
        : (chatStore.chats.find((c) => (c.type === 'direct_cloud' || c.type === 'direct_secret') && c.peer?.username === username)
            ?.peer ?? chatStore.contacts.find((c) => c.username === username)),
  )
  const contactBlocked = $derived(contact ? chatStore.isBlocked(contact.username) : false)
  const isContact = $derived(!!username && chatStore.contacts.some((c) => c.username === username))
  // "в сети" subtitle: only a direct chat's other party, never a bot, never
  // the "Избранное" self-chat, never group/channel/conference (those show
  // members/description in the header instead -- online-status spec §7).
  const showPeerPresence = $derived(
    !saved && !isGroupLike && !!contact && !contact.isBot && presenceStore.isOnline(contact.username),
  )

  // ---- AN: group/channel membership management, ported from
  // ConferenceChatPanel (member list/add/remove/role, rename, leave/
  // delete) -- same store methods, just wired into this component's
  // thread-header instead of that one's. Conferences don't get this menu
  // (no membership concept beyond "currently in the call"). ----
  let membersOpen = $state(false)
  let membersRoot: HTMLDivElement | undefined = $state()
  let groupMembers = $state<ChatMemberView[]>([])
  let membersLoading = $state(false)
  let addGroupMemberUsername = $state('')
  let groupMemberError = $state('')
  const isOwner = $derived(groupMembers.some((m) => m.username === authStore.user?.username && m.role === 'owner'))

  let renamingGroup = $state(false)
  let renameGroupValue = $state('')

  function startRenameGroup() {
    renameGroupValue = activeChatRecord?.title ?? ''
    renamingGroup = true
  }

  async function confirmRenameGroup(e: Event) {
    e.preventDefault()
    const value = renameGroupValue.trim()
    if (!value || chatStore.activeChatId == null) return
    groupMemberError = ''
    try {
      await chatStore.renameChat(chatStore.activeChatId, value)
      renamingGroup = false
    } catch (err) {
      groupMemberError = err instanceof Error ? err.message : 'Не удалось переименовать'
    }
  }

  async function deleteGroupChat() {
    if (chatStore.activeChatId == null) return
    const noun = isChannelChat ? 'канал' : 'группу'
    if (!confirm(`Удалить ${noun} для всех участников? Это необратимо.`)) return
    await chatStore.deleteChat(chatStore.activeChatId)
    navigateChat('#/chat')
  }

  let groupRoleBusy = $state<string | undefined>(undefined)

  async function setGroupMemberRole(username: string, role: 'admin' | 'member') {
    if (chatStore.activeChatId == null) return
    groupRoleBusy = username
    groupMemberError = ''
    try {
      const updated = await chatStore.setMemberRole(chatStore.activeChatId, username, role)
      groupMembers = groupMembers.map((m) => (m.username === username ? updated : m))
    } catch (err) {
      groupMemberError = err instanceof Error ? err.message : 'Не удалось изменить роль'
    } finally {
      groupRoleBusy = undefined
    }
  }

  async function toggleMembers() {
    membersOpen = !membersOpen
    if (!membersOpen) renamingGroup = false
    if (membersOpen && chatStore.activeChatId != null) {
      membersLoading = true
      groupMemberError = ''
      try {
        groupMembers = await chatStore.listMembers(chatStore.activeChatId)
      } catch (err) {
        groupMemberError = err instanceof Error ? err.message : 'Не удалось загрузить участников'
      } finally {
        membersLoading = false
      }
    }
  }

  async function addGroupMember(e: Event) {
    e.preventDefault()
    const value = addGroupMemberUsername.trim()
    if (!value || chatStore.activeChatId == null) return
    groupMemberError = ''
    try {
      const member = await chatStore.addMember(chatStore.activeChatId, value)
      groupMembers = [...groupMembers, member]
      addGroupMemberUsername = ''
    } catch (err) {
      groupMemberError = err instanceof ApiError && err.status === 404 ? 'Пользователь не найден' : 'Не удалось добавить'
    }
  }

  async function removeGroupMember(username: string) {
    if (chatStore.activeChatId == null) return
    groupMemberError = ''
    try {
      await chatStore.removeMember(chatStore.activeChatId, username)
      groupMembers = groupMembers.filter((m) => m.username !== username)
    } catch (err) {
      groupMemberError = err instanceof Error ? err.message : 'Не удалось удалить'
    }
  }

  async function leaveGroupChat() {
    if (chatStore.activeChatId == null || !authStore.user) return
    await chatStore.removeMember(chatStore.activeChatId, authStore.user.username)
    navigateChat('#/chat')
  }
  // "x" on the add-contact banner just hides it for the rest of the
  // session, not a persistent per-user setting -- reopening the chat later
  // brings it back if they're still not a contact.
  let addContactBannerDismissed = $state<Set<string>>(new Set())
  // F: "delete for me only" is a device-local hide (see messageVisibility.ts
  // for why), applied as a client-side filter -- the underlying array in
  // chatStore is untouched, so this can't accidentally affect other devices
  // or the other party.
  const messages = $derived.by(() => {
    if ((!username && !saved && groupChatId == null && !conferenceRoomCode) || chatStore.activeChatId == null) return []
    const chatId = chatStore.activeChatId
    const all = chatStore.messagesByChat[chatId] ?? []
    return all.filter((m) => (topicIdInRoute === undefined || m.topicId === topicIdInRoute) &&
      !messageVisibility.isHidden(chatId, m.id, m.createdAt))
  })

  // ---- profile viewer + local contact customization (H1) ----
  let profileModalOpen = $state(false)

  function contactDisplayName(c: { username: string; displayName: string }): string {
    return contactOverrides.displayNameFor(c.username, c.displayName)
  }

  function contactAvatarUrl(c: { username: string; avatar: string }): string {
    return contactOverrides.avatarFor(c.username, c.avatar)
  }

  function toggleChatType() {
    if (username) navigateChat(`#/chat/${username}${chatType === 'direct_cloud' ? '/secret' : ''}`)
  }

  // ---- resizable sidebar (desktop three-column layout only -- the drag
  // handle itself is CSS-hidden on mobile, see .resize-handle) ----
  let chatShellEl: HTMLDivElement | undefined = $state()
  const SIDEBAR_MIN = 260
  const SIDEBAR_MAX = 560
  let sidebarWidth = $state(Number(localStorage.getItem('p2pcalls:sidebar-width')) || 360)
  let resizingSidebar = $state(false)

  // S: the folder rail itself is now resizable too (was a hardcoded 64px
  // constant) -- narrow stays icon-only, wide enough shows labels next to
  // the icons (see RAIL_LABEL_THRESHOLD / .folder-rail-btn span below).
  const RAIL_MIN = 64
  const RAIL_MAX = 200
  const RAIL_LABEL_THRESHOLD = 90
  let railWidth = $state(Number(localStorage.getItem('p2pcalls:rail-width')) || 64)
  let resizingRail = $state(false)

  function onSidebarResizeStart(e: PointerEvent) {
    e.preventDefault()
    resizingSidebar = true
    window.addEventListener('pointermove', onSidebarResizeMove)
    window.addEventListener('pointerup', onSidebarResizeEnd)
  }

  function onSidebarResizeMove(e: PointerEvent) {
    if (!chatShellEl) return
    const shellLeft = chatShellEl.getBoundingClientRect().left
    sidebarWidth = Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, e.clientX - shellLeft - railWidth))
  }

  function onSidebarResizeEnd() {
    resizingSidebar = false
    window.removeEventListener('pointermove', onSidebarResizeMove)
    window.removeEventListener('pointerup', onSidebarResizeEnd)
    localStorage.setItem('p2pcalls:sidebar-width', String(sidebarWidth))
  }

  function onRailResizeStart(e: PointerEvent) {
    e.preventDefault()
    resizingRail = true
    window.addEventListener('pointermove', onRailResizeMove)
    window.addEventListener('pointerup', onRailResizeEnd)
  }

  function onRailResizeMove(e: PointerEvent) {
    if (!chatShellEl) return
    const shellLeft = chatShellEl.getBoundingClientRect().left
    railWidth = Math.min(RAIL_MAX, Math.max(RAIL_MIN, e.clientX - shellLeft))
  }

  function onRailResizeEnd() {
    resizingRail = false
    window.removeEventListener('pointermove', onRailResizeMove)
    window.removeEventListener('pointerup', onRailResizeEnd)
    localStorage.setItem('p2pcalls:rail-width', String(railWidth))
  }

  onDestroy(() => {
    window.removeEventListener('pointermove', onSidebarResizeMove)
    window.removeEventListener('pointerup', onSidebarResizeEnd)
    window.removeEventListener('pointermove', onRailResizeMove)
    window.removeEventListener('pointerup', onRailResizeEnd)
  })

  let contactSearch = $state('')
  let filtersOpen = $state(false)
  let filterChat = $state<number>()
  let filterSender = $state('')
  let filterStart = $state('')
  let filterEnd = $state('')
  let filterKind = $state('')
  let searchList = $state<HTMLDivElement>()
  let resultReturnPosition = $state<number>()
  const searchFilters = $derived<MessageSearchFilters>({
    chat: filterChat,
    sender: filterSender.trim().replace(/^@/, '') || undefined,
    start: filterStart ? Math.floor(new Date(filterStart + 'T00:00:00').getTime() / 1000) : undefined,
    end: filterEnd ? Math.floor((new Date(filterEnd + 'T00:00:00').setHours(24, 0, 0, 0)) / 1000) : undefined,
    kind: filterKind || undefined,
  })
  const searchingMessages = $derived(contactSearch.trim().length >= 2 ||
    (!contactSearch.trim() && Object.values(searchFilters).some(Boolean)))

  function resetSearchFilters() {
    filterChat = undefined
    filterSender = filterStart = filterEnd = filterKind = ''
  }

  function goBackToSearch() {
    navigateChat('#/chat')
    void tick().then(() => {
      if (searchList && resultReturnPosition !== undefined) searchList.scrollTop = resultReturnPosition
      resultReturnPosition = undefined
    })
  }

  function openMediaCalendar(chatId: number) {
    contactSearch = ''
    resetSearchFilters()
    filterChat = chatId
    filterKind = 'media'
    filtersOpen = true
    chatMenuOpen = false
    navigateChat('#/chat')
  }
  let cloudSearchHits = $state<MessageSearchHit[]>([])
  let secretSearchHits = $state<MessageSearchHit[]>([])
  let messageSearchPending = $state(false)
  let messageSearchError = $state(false)
  let openingOlderResult = $state(false)
  let olderReadingWindow = $state(false)
  const savedChatMatches = $derived(!contactSearch.trim() || fuzzyMatch(contactSearch.trim(), 'Избранное'))

  $effect(() => {
    const query = contactSearch.trim()
    cloudSearchHits = []
    secretSearchHits = []
    messageSearchError = false
    const filters = searchFilters
    messageSearchPending = searchingMessages
    if (!searchingMessages) return
    const controller = new AbortController()
    const timer = setTimeout(async () => {
      const search = await Promise.allSettled([
        api.chats.searchAllMessages(query, controller.signal, filters).then(hits => {
          if (!controller.signal.aborted) cloudSearchHits = hits
        }),
        chatStore.searchSecretMessages(query, controller.signal, hits => { secretSearchHits = hits }, filters.chat, filters),
      ])
      if (!controller.signal.aborted) {
        messageSearchPending = false
        messageSearchError = search.some(result => result.status === 'rejected')
      }
    }, 200)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  })

  const messageSearchHits = $derived([...cloudSearchHits, ...secretSearchHits]
    .filter(hit => !messageVisibility.isHidden(hit.chatId, hit.id, hit.createdAt))
    .sort((a, b) => b.rank - a.rank || b.id - a.id).slice(0, 50))

  const chatsById = $derived(new Map(chatStore.chats.map(chat => [chat.id, chat])))

  function searchHitLabel(chat: (typeof chatStore.chats)[number] | undefined): string {
    if (!chat) return 'Чат'
    return chat.type === 'direct_secret' ? `${forwardTargetLabel(chat)} · Секретный чат` : forwardTargetLabel(chat)
  }

  function openGlobalSearchHit(hit: MessageSearchHit) {
    const chat = chatsById.get(hit.chatId)
    if (!chat) return
    const route = hit.topicId ? topicHref(chat.id, hit.topicId) : chatHref(chat)
    chatStore.pendingSearchJump = { chatId: chat.id, messageId: hit.id }
    resultReturnPosition = searchList?.scrollTop ?? 0
    if (chatRoute !== sidebarHref(route)) navigateChat(route)
    else void loadOpenedChat(chat.id).catch(() => { sendError = 'Не удалось открыть сообщение' })
  }

  async function loadOpenedChat(chatId: number) {
    const pending = chatStore.pendingSearchJump
    const jump = pending?.chatId === chatId ? pending : undefined
    const key = draftKey?.replace(':draft:', ':reading:')
    const anchor = !jump && key ? savedReadingPosition(key) : undefined
    const cached = jump && chatStore.messagesByChat[chatId]?.some((m) =>
      m.id === jump.messageId && (m.topicId || undefined) === chatStore.activeTopicId)
    if (jump) chatStore.pendingSearchJump = undefined
    openingOlderResult = Boolean(jump)
    olderReadingWindow = false
    if (!cached) await chatStore.loadChatMessages(chatId, jump?.messageId, true, !jump && !anchor)
    const earliest = chatStore.messagesByChat[chatId]?.[0]?.id
    if (!offline && anchor && earliest && anchor.id < earliest && chatStore.activeChatId === chatId && draftKey?.replace(':draft:', ':reading:') === key) {
      await chatStore.loadChatMessages(chatId, anchor.id, false, false)
      olderReadingWindow = chatStore.messagesByChat[chatId]?.some(message => message.id === anchor.id) ?? false
    }
    if (jump && chatStore.activeChatId === chatId) {
      await tick()
      if (listEl?.querySelector('#msg-' + jump.messageId)) scrollToMessage(jump.messageId)
      else toastStore.show({ title: 'Исходное сообщение недоступно' })
    }
  }

  function returnToLatest() {
    const chatId = chatStore.activeChatId
    if (chatId == null) return
    void chatStore.loadChatMessages(chatId, undefined, true).then(async () => { openingOlderResult = false; olderReadingWindow = false; await tick(); goToLatest() })
      .catch(() => { sendError = 'Не удалось загрузить последние сообщения' })
  }

  let addSearchResults = $state<UserSearchResult[]>([])
  let addSearchPending = $state(false)
  let addSearchError = $state(false)

  // Message-preview text doubles as a (limited) global message search --
  // it only covers each chat's last message, not full history, since that's
  // all that's cheaply available without loading every chat's messages up
  // front. Good enough to find "which chat was that in", not a full-text
  // index.
  function chatMatchesPreview(chatId: number, q: string): boolean {
    const preview = chatStore.lastMessagePreview[chatId]
    return !!preview && fuzzyMatch(q, preview)
  }

  // Still used by the group-member picker (inviting from your address book
  // is a separate concern from "which direct chats do I have" below).
  const filteredContacts = $derived.by(() => {
    const q = contactSearch.trim()
    if (!q) return chatStore.contacts
    return chatStore.contacts.filter((c) => {
      if (fuzzyMatch(q, c.displayName) || fuzzyMatch(q, c.username) || fuzzyMatch(q, contactDisplayName(c))) return true
      return chatStore.chats.some((chat) => chat.peer?.username === c.username && chatMatchesPreview(chat.id, q))
    })
  })

  type FolderId = 'all' | 'direct' | 'conference' | 'group'
  let embeddedFolder = $state('all')
  const activeFolder = $derived(activeConference ? embeddedFolder : chatStore.sidebarFolder)

  function selectFolder(id: string) {
    if (activeConference) embeddedFolder = id
    else chatStore.sidebarFolder = id
    selectedChatIds = new Set()
    closeChatContext()
    onPinnedDragEnd()
  }
  const folders: { id: FolderId; label: string; icon: IconName }[] = [
    { id: 'all', label: 'Все', icon: 'grid' },
    { id: 'direct', label: 'Личные', icon: 'person' },
    { id: 'conference', label: 'С конференций', icon: 'chat' },
    { id: 'group', label: 'Группы', icon: 'users' },
  ]

  const activeCustomFolder = $derived(customFolders.folders.find((f) => f.id === activeFolder))
  let folderEditorOpen = $state(false)
  let folderManagerOpen = $state(false)
  let folderSeedChatIds = $state<number[]>([])

  $effect(() => {
    const account = authStore.user?.username
    const offlineNow = offline
    untrack(() => { if (!offlineNow || account) void customFolders.sync(account) })
  })

  function openFolderManager(chatIds: number[] = []) {
    void customFolders.sync(authStore.user?.username)
    folderSeedChatIds = chatIds
    folderManagerOpen = true
  }

  function chooseFolder(folder: CustomFolder) {
    if (!folderSeedChatIds.length) {
      openEditFolder(folder)
      return
    }
    customFolders.update(folder.id, { chatIds: [...new Set([...folder.chatIds, ...folderSeedChatIds])],
      excludedChatIds: folder.excludedChatIds?.filter(id => !folderSeedChatIds.includes(id)) })
    closeFolderManager()
    toastStore.show({ title: `Добавлено в «${folder.name}»` })
  }

  function closeFolderManager() {
    folderManagerOpen = false
    folderSeedChatIds = []
  }
  let folderEditorTarget = $state<CustomFolder | undefined>(undefined)

  function openNewFolder() {
    folderEditorTarget = undefined
    folderEditorOpen = true
  }

  function openEditFolder(f: CustomFolder) {
    folderEditorTarget = f
    folderEditorOpen = true
  }

  function closeFolderEditor() {
    folderEditorOpen = false
    // If the folder being edited was just deleted while active, fall back
    // to "Все" instead of leaving activeFolder pointing at nothing.
    if (folderEditorTarget && !customFolders.get(folderEditorTarget.id) && activeFolder === folderEditorTarget.id) {
      selectFolder('all')
    }
  }

  const pinFolder = $derived(archiveOpen ? 'archive' : activeFolder === 'all' ? '' : activeFolder)

  function sidebarPinOrder(chat: ChatSummary, folder = pinFolder) {
    return folder ? chat.folderPins?.[folder] : chat.pinOrder
  }

  const sidebarChats = $derived.by(() => {
    const query = contactSearch.trim()
    const chats = chatStore.chats.filter((chat) => {
      if (Boolean(chat.archived) !== archiveOpen) return false
      if (query && !fuzzyMatch(query, sidebarChatTitle(chat)) &&
          !fuzzyMatch(query, chat.peer?.username ?? '') && !chatMatchesPreview(chat.id, query)) return false
      if (archiveOpen || chat.id === conferencePin?.id) return true
      if (activeCustomFolder) {
        const { chatIds, excludedChatIds, include, unreadOnly } = activeCustomFolder
        if (excludedChatIds?.includes(chat.id)) return false
        if (chatIds?.includes(chat.id)) return true
        const matches = include === 'all' || (include === 'direct' ? Boolean(chat.peer) : include === chat.type)
        return matches && (!unreadOnly || chat.unreadCount > 0 || Boolean(chat.markedUnread))
      }
      if (activeFolder === 'direct') return Boolean(chat.peer || chat.type === 'saved')
      if (activeFolder === 'group') return chat.type === 'group' || chat.type === 'channel'
      if (activeFolder === 'conference') return chat.type === 'conference'
      return chat.type !== 'conference' || chatPrefs.showConferenceInAll || sidebarPinOrder(chat) != null
    })
    return chats
  })

  const sidebarRows = $derived.by(() => {
    const rows: { chat: ChatSummary; latest: ChatSummary; unread: number; markedUnread: boolean }[] = []
    const peers = new Map<string, ChatSummary[]>()
    const combineDirect = !archiveOpen && (activeFolder === 'all' || activeFolder === 'direct')
    const activity = (chat: ChatSummary) => chat.lastMessage?.createdAt ?? chat.createdAt
    const addRow = (chat: ChatSummary) => rows.push({ chat, latest: chat, unread: chat.unreadCount, markedUnread: Boolean(chat.markedUnread) })
    for (const chat of sidebarChats) {
      if (!combineDirect || !chat.peer) {
        addRow(chat)
        continue
      }
      const key = chat.peer.username
      const threads = peers.get(key) ?? []
      threads.push(chat)
      peers.set(key, threads)
    }
    for (const threads of peers.values()) {
      const pins = threads.filter((chat) => sidebarPinOrder(chat) != null)
      if (pins.length > 1) {
        pins.forEach(addRow)
        continue
      }
      const primary = pins[0] ?? threads.find((chat) => chat.type === 'direct_cloud') ?? threads[0]
      const latest = threads.reduce((a, b) => activity(b) > activity(a) ? b : a)
      rows.push({ chat: primary, latest, unread: threads.reduce((sum, chat) => sum + chat.unreadCount, 0), markedUnread: threads.some(chat => chat.markedUnread) })
    }
    return rows.sort((a, b) => {
      const aPin = sidebarPinOrder(a.chat)
      const bPin = sidebarPinOrder(b.chat)
      if (aPin != null || bPin != null) {
        return (aPin ?? Infinity) - (bPin ?? Infinity) || a.chat.id - b.chat.id
      }
      if (a.chat.id === conferencePin?.id || b.chat.id === conferencePin?.id) return a.chat.id === conferencePin?.id ? -1 : 1
      return activity(b.latest).localeCompare(activity(a.latest)) || b.chat.id - a.chat.id
    })
  })

  const pinnedChats = $derived(sidebarRows.map((row) => row.chat).filter((chat) => sidebarPinOrder(chat) != null))
  const showSavedPlaceholder = $derived(!archiveOpen && (activeFolder === 'all' || activeFolder === 'direct') &&
    savedChatMatches && !chatStore.chats.some((chat) => chat.type === 'saved'))

  // ---- create group/channel modal (H11: same picker UI, different kind) ----
  let listActionsOpen = $state(false)
  let listActionsRoot = $state<HTMLDivElement>()
  let listActionsButton = $state<HTMLButtonElement>()
  let createGroupOpen = $state(false)
  let createGroupKind = $state<'group' | 'channel'>('group')
  let groupTitle = $state('')
  let groupMemberUsernames = $state<Set<string>>(new Set())
  let creatingGroup = $state(false)
  let createGroupError = $state('')

  function openCreateGroup(kind: 'group' | 'channel' = 'group') {
    listActionsOpen = false
    createGroupKind = kind
    groupTitle = ''
    groupMemberUsernames = new Set()
    createGroupError = ''
    createGroupOpen = true
  }

  function toggleGroupMember(username: string) {
    const next = new Set(groupMemberUsernames)
    if (next.has(username)) next.delete(username)
    else next.add(username)
    groupMemberUsernames = next
  }

  async function submitCreateGroup(e: Event) {
    e.preventDefault()
    const title = groupTitle.trim()
    if (!title || creatingGroup) return
    creatingGroup = true
    createGroupError = ''
    try {
      const chat =
        createGroupKind === 'channel'
          ? await chatStore.createChannel(title, [...groupMemberUsernames])
          : await chatStore.createGroup(title, [...groupMemberUsernames])
      createGroupOpen = false
      navigateChat(`#/chat/g/${chat.id}`)
    } catch (err) {
      createGroupError =
        err instanceof Error ? err.message : `Не удалось создать ${createGroupKind === 'channel' ? 'канал' : 'группу'}`
    } finally {
      creatingGroup = false
    }
  }

  // Search-as-you-type by username OR display name (O) -- the single
  // sidebar search field (contactSearch, also used to filter the chat list
  // below) doubles as the global people-search query. Picking a person (or
  // submitting an exact username) just opens a chat with them -- it no
  // longer adds a contact as a side effect (see openChat's $effect above and
  // the chat-header "add to contacts?" banner / profile modal for the
  // now-separate, explicit add). An unknown username 404s inside openChat
  // and surfaces via the thread pane's own "Пользователь не найден" empty
  // state, so there's no separate error state to manage here.
  $effect(() => {
    const q = contactSearch.trim()
    addSearchResults = []
    addSearchError = false
    addSearchPending = q.length >= 2
    if (q.length < 2) return
    let current = true
    const timer = setTimeout(async () => {
      try {
        const results = await api.chat.searchUsers(q)
        if (current) addSearchResults = results
      } catch {
        if (current) addSearchError = true
      } finally {
        if (current) addSearchPending = false
      }
    }, 250)
    return () => {
      current = false
      clearTimeout(timer)
    }
  })

  function openChatWith(target: string) {
    const value = target.trim()
    if (!value) return
    contactSearch = ''
    addSearchResults = []
    navigateChat(`#/chat/${value}`)
  }

  function addContact(e: Event) {
    e.preventDefault()
    openChatWith(contactSearch)
  }

  // ---- confirmation modal for destructive actions ----
  // Contact removal has its own self-contained confirm modal now (O, see
  // ProfileViewerModal) rather than routing through this generic one.
  type ConfirmKind = 'delete-message' | 'delete-messages' | 'clear-chat' | 'delete-chat'
  // F: which kinds offer the "for everyone" / "only for me" choice --
  // delete-chat (the whole thread) doesn't, that's a bigger action than
  // this spec item covers.
  const SCOPED_CONFIRM_KINDS: ConfirmKind[] = ['delete-message', 'delete-messages', 'clear-chat']
  let confirmAction = $state<
    { kind: ConfirmKind; id?: number; ids?: number[]; username?: string; localOnly?: boolean; title: string; body: string } | undefined
  >(undefined)
  let confirmBusy = $state(false)
  let confirmDeleteScope = $state<DeleteScope>('everyone')

  function askConfirm(
    kind: ConfirmKind,
    opts: { id?: number; ids?: number[]; username?: string; localOnly?: boolean; title: string; body: string },
  ) {
    confirmAction = { kind, ...opts }
    confirmDeleteScope = chatPrefs.defaultDeleteScope
  }

  async function runConfirmed() {
    if (!confirmAction || confirmBusy) return
    const action = confirmAction
    const forMeOnly = action.localOnly || (SCOPED_CONFIRM_KINDS.includes(action.kind) && confirmDeleteScope === 'me')
    confirmBusy = true
    try {
      if (action.kind === 'delete-message' && chatStore.activeChatId && action.id != null) {
        if (forMeOnly) messageVisibility.hideMessages([action.id])
        else await chatStore.deleteMessage(chatStore.activeChatId, action.id)
      } else if (action.kind === 'delete-messages' && chatStore.activeChatId && action.ids) {
        if (forMeOnly) {
          messageVisibility.hideMessages(action.ids)
        } else {
          for (const id of action.ids) {
            await chatStore.deleteMessage(chatStore.activeChatId, id)
          }
        }
        exitSelectMode()
      } else if (action.kind === 'clear-chat') {
        const chatId = action.id ?? chatStore.activeChatId
        if (chatId == null) return
        if (forMeOnly) messageVisibility.clearChatForMe(chatId, Date.now() / 1000)
        else await chatStore.clearChat(chatId)
      } else if (action.kind === 'delete-chat') {
        const chatId = action.id ?? chatStore.activeChatId
        if (chatId == null) return
        const wasActive = chatId === chatStore.activeChatId
        await chatStore.deleteChat(chatId)
        if (wasActive) navigateChat('#/chat')
      }
      confirmAction = undefined
    } catch (err) {
      sendError = err instanceof Error ? err.message : 'Не удалось выполнить действие'
      confirmAction = undefined
    } finally {
      confirmBusy = false
    }
  }

  // ---- per-chat settings menu: clear history / delete chat / auto-delete ----
  let chatMenuOpen = $state(false)
  let chatMenuRoot: HTMLDivElement | undefined = $state()

  const autoDeleteOptions: { seconds: number; label: string }[] = [
    { seconds: 0, label: 'Выкл.' },
    { seconds: 86400, label: '1 день' },
    { seconds: 604800, label: '1 неделя' },
    { seconds: 2592000, label: '30 дней' },
  ]
  const AUTO_DELETE_CUSTOM = -1

  function currentChatAutoDelete(): number {
    return chatStore.chats.find((c) => c.id === chatStore.activeChatId)?.autoDeleteSeconds ?? 0
  }

  // "Свой вариант" (V) -- the <select> shows a synthetic -1 option that
  // reveals day/hour/minute/second inputs instead of applying immediately;
  // any value not in the preset list (i.e. an already-applied custom one)
  // also renders as that same option via customAutoDeleteActive below.
  let customAutoDeleteOpen = $state(false)
  let customDays = $state(0)
  let customHours = $state(0)
  let customMinutes = $state(0)
  let customSeconds = $state(0)
  const customAutoDeleteActive = $derived(
    currentChatAutoDelete() > 0 && !autoDeleteOptions.some((o) => o.seconds === currentChatAutoDelete()),
  )

  async function applyAutoDelete(seconds: number) {
    if (!chatStore.activeChatId) return
    const wasOff = currentChatAutoDelete() === 0
    try {
      await chatStore.setAutoDelete(chatStore.activeChatId, seconds)
      // V: announce turning it on (there's no "just for me" auto-delete
      // mode server-side -- auto_delete_seconds is a single chat-wide
      // column, so every change here already is "for everyone").
      if (wasOff && seconds > 0 && contact) {
        const label = autoDeleteOptions.find((o) => o.seconds === seconds)?.label ?? formatCustomAutoDelete(seconds)
        const who = authStore.user?.displayName || authStore.user?.username || ''
        await chatStore.sendSystemMessage(chatStore.activeChatId, `${who} включил(а) автоудаление сообщений: ${label}`)
      }
    } catch (err) {
      sendError = err instanceof Error ? err.message : 'Не удалось изменить автоудаление'
    }
  }

  async function onAutoDeleteChange(e: Event) {
    const value = Number((e.target as HTMLSelectElement).value)
    if (value === AUTO_DELETE_CUSTOM) {
      customAutoDeleteOpen = true
      return
    }
    customAutoDeleteOpen = false
    await applyAutoDelete(value)
  }

  function formatCustomAutoDelete(totalSeconds: number): string {
    const d = Math.floor(totalSeconds / 86400)
    const h = Math.floor((totalSeconds % 86400) / 3600)
    const m = Math.floor((totalSeconds % 3600) / 60)
    const s = totalSeconds % 60
    return [d && `${d} д`, h && `${h} ч`, m && `${m} мин`, s && `${s} с`].filter(Boolean).join(' ') || '0 с'
  }

  async function applyCustomAutoDelete() {
    const total = customDays * 86400 + customHours * 3600 + customMinutes * 60 + customSeconds
    if (total <= 0) return
    customAutoDeleteOpen = false
    await applyAutoDelete(total)
  }

  // ---- per-chat background (Q: a picker modal with previews, not an
  // instant-apply <select> -- also adds upload-your-own-image, which
  // didn't exist before at all) ----
  const currentChatBackground = $derived(
    chatAppearance.effectiveBackground(
      chatStore.activeChatId ?? -1,
      chatStore.chats.find((c) => c.id === chatStore.activeChatId)?.background,
    ),
  )
  const currentCustomImage = $derived(
    chatAppearance.effectiveCustomImage(
      chatStore.activeChatId ?? -1,
      chatStore.chats.find((c) => c.id === chatStore.activeChatId)?.background,
    ),
  )
  let backgroundOnlyForMe = $state(true)
  let backgroundModalOpen = $state(false)

  async function applyChatBackground(value: ChatBackground) {
    if (!chatStore.activeChatId) return
    if (backgroundOnlyForMe) {
      chatAppearance.setChatBackgroundLocal(chatStore.activeChatId, value === 'none' ? undefined : value)
    } else {
      try {
        await chatStore.setChatBackground(chatStore.activeChatId, value === 'none' ? '' : value)
      } catch (err) {
        sendError = err instanceof Error ? err.message : 'Не удалось изменить фон чата'
      }
    }
    backgroundModalOpen = false
  }

  // Custom images are always device-local (see chatAppearance.svelte.ts) --
  // no "for everyone" option for them, so this bypasses backgroundOnlyForMe.
  async function onCustomBackgroundFile(file: File) {
    if (!chatStore.activeChatId) return
    const dataUrl = await resizeImageToDataUrl(file, 1600)
    chatAppearance.setChatBackgroundLocal(chatStore.activeChatId, 'custom')
    chatAppearance.setChatCustomImage(chatStore.activeChatId, dataUrl)
    backgroundModalOpen = false
  }

  // ---- export chat (Q) -- plain-text transcript of whatever's currently
  // loaded (this app doesn't paginate history client-side yet, so like
  // search/pins, this only covers what's already in memory, not full
  // history for chats with more than that). ----
  function exportChat() {
    chatMenuOpen = false
    if (!contact) return
    const lines = messages.map((m) => {
      const who = m.system ? '' : `${m.from === contact.username ? contactDisplayName(contact) : authStore.user?.displayName || authStore.user?.username}: `
      return `[${new Date(m.createdAt).toLocaleString()}] ${who}${replyPreviewText(m)}`
    })
    const blob = new Blob([lines.join('\n')], { type: 'text/plain;charset=utf-8' })
    const name = `chat-${contact.username}-${new Date().toISOString().slice(0, 10)}.txt`
    if (isAndroidApp) {
      void saveAndroidDocument(blob, name).catch(() => { sendError = 'Не удалось сохранить чат' })
      return
    }
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = name
    a.click()
    URL.revokeObjectURL(url)
  }

  let text = $state('')
  const draftKey = $derived.by(() => {
    const account = authStore.user?.username
    if (!account) return undefined
    const thread = saved ? ['saved']
      : groupChatId != null ? (topicIdInRoute ? ['group', groupChatId, 'topic', topicIdInRoute] : ['group', groupChatId])
      : conferenceRoomCode ? ['conference', conferenceRoomCode]
      : username ? [chatType, username]
      : undefined
    return thread && `p2pcalls:draft:${JSON.stringify([account, ...thread])}`
  })
  let loadedDraftKey = $state<string | undefined>()

  function readDraft(key: string | undefined): string {
    if (!key) return ''
    try {
      return localStorage.getItem(key) ?? ''
    } catch {
      return ''
    }
  }

  function writeDraft(key: string, value: string) {
    try {
      if (value) localStorage.setItem(key, value)
      else localStorage.removeItem(key)
    } catch {
      // Storage can be disabled or full; chat still works for the session.
    }
  }

  $effect(() => {
    const key = draftKey
    untrack(() => {
      if (key === loadedDraftKey) return
      loadedDraftKey = key
      editingMessageId = undefined
      replyingTo = undefined
      replyQuote = undefined
      offlineSecretOffer = undefined
      pendingLiveLocation = undefined
      closeMediaPicker()
      videoCameraChooser = false
      forwardModalOpen = false
      contourEditorOpen = false
      if (recording && (recording.chatId !== chatStore.activeChatId || recording.topicId !== topicIdInRoute)) cancelRecording()
      openViews = {}
      clearTray()
      text = readDraft(key)
    })
  })

  $effect(() => {
    const key = draftKey
    if (key && loadedDraftKey === key && editingMessageId == null) writeDraft(key, text)
  })

  let sendError = $state('')
  let sending = $state(false)
  let listEl: HTMLDivElement | undefined = $state()

  type ReadingPosition = { id: number; offset: number }
  let readingScope: string | undefined
  let renderedLast: number | undefined
  let atLatest = true
  let showLatest = $state(false)
  let newMessages = $state(0)
  let unreadStart = $state<number>()
  let enteringUnread: number | undefined
  let scrollRevision = 0

  function rememberReadingPosition() {
    if (!listEl || !readingScope || openingOlderResult) return
    const box = listEl.getBoundingClientRect()
    atLatest = listEl.scrollHeight - listEl.scrollTop - listEl.clientHeight < 70
    showLatest = !atLatest
    if (atLatest) newMessages = 0
    const row = !atLatest && Array.from(listEl.querySelectorAll<HTMLElement>('[id^="msg-"]'))
      .find(node => node.getBoundingClientRect().bottom > box.top)
    try {
      if (row) localStorage.setItem(readingScope, JSON.stringify({
        id: Number(row.id.slice(4)), offset: row.getBoundingClientRect().top - box.top,
      } satisfies ReadingPosition))
      else localStorage.removeItem(readingScope)
    } catch { /* Reading works with storage disabled. */ }
  }

  function savedReadingPosition(key: string): ReadingPosition | undefined {
    try { return JSON.parse(localStorage.getItem(key) ?? 'null') ?? undefined }
    catch { return undefined }
  }

  function goToLatest() {
    unreadStart = undefined
    newMessages = 0
    if (openingOlderResult || olderReadingWindow) { returnToLatest(); return }
    listEl?.scrollTo({ top: listEl.scrollHeight, behavior: 'instant' })
    rememberReadingPosition()
  }

  $effect(() => {
    const key = draftKey?.replace(':draft:', ':reading:')
    const element = listEl
    const chatId = chatStore.activeChatId
    const currentMessages = messages
    const loading = historyLoading
    untrack(() => {
      if (!element || !key || chatId == null || loading) return
      const last = currentMessages.at(-1)?.id
      const fresh = readingScope !== key
      if (!fresh && renderedLast === last) return
      const previous = renderedLast
      const position = fresh ? savedReadingPosition(key) : undefined
      if (fresh) {
        readingScope = key
        const unread = enteringUnread ?? 0
        enteringUnread = undefined
        const incoming = currentMessages.filter(item => item.from !== authStore.user?.username)
        unreadStart = unread > 0 ? incoming.at(-Math.min(unread, incoming.length))?.id : undefined
        if (!incoming.length) unreadStart = undefined
        newMessages = 0
        showLatest = false
        atLatest = true
      }
      renderedLast = last
      if (openingOlderResult) return
      if (!fresh && !atLatest && currentMessages.at(-1)?.from !== authStore.user?.username) {
        if (previous != null) newMessages += currentMessages.filter(m => m.id > previous && m.from !== authStore.user?.username).length
        return
      }
      const revision = ++scrollRevision
      void tick().then(() => {
        if (revision !== scrollRevision || listEl !== element || readingScope !== key || openingOlderResult) return
        const anchor = position && element.querySelector<HTMLElement>('#msg-' + position.id)
        const divider = fresh && element.querySelector<HTMLElement>('.unread-divider')
        if (anchor) element.scrollTop += anchor.getBoundingClientRect().top - element.getBoundingClientRect().top - position.offset
        else if (divider) element.scrollTop += divider.getBoundingClientRect().top - element.getBoundingClientRect().top - 12
        else element.scrollTop = element.scrollHeight
        rememberReadingPosition()
      })
    })
  })

  // A tray item is either a freshly-picked local file (not uploaded yet) or
  // -- only reachable via startEdit on a message that already has media --
  // an already-uploaded attachment being kept, reordered, or dropped from
  // the message it belongs to. Both render the same way in the tray.
  interface TrayItem {
    id: string
    file?: File
    existing?: FileEnvelope
    previewUrl?: string
    name: string
    mimeType: string
  }
  let pendingFiles = $state<TrayItem[]>([])

  function revokePending(p: TrayItem) {
    if (p.previewUrl) URL.revokeObjectURL(p.previewUrl)
  }

  function clearTray() {
    for (const p of pendingFiles) revokePending(p)
    pendingFiles = []
  }

  // ---- editing an own message (text, and/or its media) ----
  let editingMessageId = $state<number | undefined>(undefined)

  // Voice messages and video-circles are recorded, single-take media -- there's
  // no "editing" concept for them (unlike a photo/file caption). A live
  // location is updated by its own GPS session.
  function isEditableMessage(m: DecryptedMessage): boolean {
    if (m.files?.some((f) => f.kind === 'voice' || f.kind === 'video-circle')) return false
    if (m.viewOnce || m.location?.live || m.interaction?.forwarded) return false
    return true
  }

  function startEdit(m: DecryptedMessage) {
    // Structured messages reopen their original forms with their current values.
    if (m.location) {
      const chatId = chatStore.activeChatId
      if (m.location.live || chatId == null) return
      openMessageMenuId = undefined
      locationEditing = { chatId, messageId: m.id, location: m.location }
      locationModalOpen = true
      return
    }
    if (m.poll) {
      openMessageMenuId = undefined
      openPollEditModal(m)
      return
    }
    if (m.checklist) {
      openMessageMenuId = undefined
      openChecklistEditModal(m)
      return
    }
    openMessageMenuId = undefined
    replyingTo = undefined
    replyQuote = undefined
    editingMessageId = m.id
    text = m.files ? (m.caption ?? '') : m.text
    clearTray()
    if (m.files && chatStore.activeChatId) {
      const chatId = chatStore.activeChatId
      pendingFiles = m.files.map((f) => ({
        id: crypto.randomUUID(),
        existing: f,
        name: f.filename,
        mimeType: f.mimeType,
      }))
      // Thumbnails load in the background -- editing shouldn't wait on
      // downloading/decrypting every attachment first.
      for (const item of pendingFiles) {
        if (!item.existing) continue
        if (!item.mimeType.startsWith('image/') && !item.mimeType.startsWith('video/')) continue
        chatStore
          .downloadFile(chatId, item.existing)
          .then((blob) => {
            const url = URL.createObjectURL(blob)
            pendingFiles = pendingFiles.map((p) => (p.id === item.id ? { ...p, previewUrl: url } : p))
          })
          .catch(() => {
            // No preview, still editable -- the generic file card still shows.
          })
      }
    }
    void tick().then(() => {
      composerEl?.focus()
      autoGrow()
    })
  }

  function cancelEdit() {
    editingMessageId = undefined
    text = readDraft(draftKey)
    clearTray()
  }

  // ---- reply-to-message ----
  let replyingTo = $state<DecryptedMessage | undefined>(undefined)
  let replyQuote = $state<string>()
  let selectedQuote = $state<{ id: number; text: string; top: number; left: number }>()

  function updateQuoteSelection() {
    const selection = window.getSelection()
    if (!selection || selection.isCollapsed || !selection.rangeCount || !listEl) {
      selectedQuote = undefined
      return
    }
    const range = selection.getRangeAt(0)
    const element = range.commonAncestorContainer instanceof Element ? range.commonAncestorContainer : range.commonAncestorContainer.parentElement
    const text = selection.toString().trim()
    const content = element?.closest('.message-text')
    const row = content?.closest<HTMLElement>('[data-message-id]')
    const message = row && listEl.contains(row) ? findMessage(Number(row.dataset.messageId)) : undefined
    if (!text || text.length > 512 || !message || message.sensitive || message.spoiler || message.viewOnce ||
      message.otpExpiresAt || Array.from(content?.querySelectorAll('.spoiler') ?? []).some(node => range.intersectsNode(node))) {
      selectedQuote = undefined
      return
    }
    const bounds = range.getBoundingClientRect()
    selectedQuote = { id: message.id, text, top: Math.max(12, bounds.top - 46),
      left: Math.max(12, Math.min(innerWidth - 152, bounds.left)) }
  }

  function quoteSelection() {
    if (!selectedQuote) return
    const original = findMessage(selectedQuote.id)
    if (!original) return
    startReply(original, selectedQuote.text)
    window.getSelection()?.removeAllRanges()
    selectedQuote = undefined
  }

  function startReply(m: DecryptedMessage, quote?: string) {
    replyQuote = quote
    openMessageMenuId = undefined
    replyingTo = m
    void tick().then(() => composerEl?.focus())
  }

  function cancelReply() {
    replyingTo = undefined
    replyQuote = undefined
  }

  // ArrowUp (caret at the very start of the composer): begin editing the
  // last own message, or -- if already editing -- step to the next older
  // one. Ctrl/Cmd+ArrowUp: same idea but for the reply target, and it walks
  // the whole message list (not just own messages).
  function editPreviousOwnMessage() {
    const self = authStore.user?.username
    if (!self) return
    const own = messages.filter((m) => m.from === self && isEditableMessage(m))
    if (own.length === 0) return
    if (editingMessageId == null) {
      startEdit(own[own.length - 1])
      return
    }
    const idx = own.findIndex((m) => m.id === editingMessageId)
    if (idx > 0) startEdit(own[idx - 1])
  }

  // 8: ArrowDown mirrors ArrowUp -- steps back down through the same
  // own-message list toward the newest one, and exits edit mode entirely
  // (back to composing a new message) once past the newest -- same
  // "walk up, walk back down to leave" pattern as Telegram's edit-by-arrow.
  function editNextOwnMessage() {
    if (editingMessageId == null) return
    const self = authStore.user?.username
    if (!self) return
    const own = messages.filter((m) => m.from === self && isEditableMessage(m))
    const idx = own.findIndex((m) => m.id === editingMessageId)
    if (idx === -1) return
    if (idx < own.length - 1) startEdit(own[idx + 1])
    else cancelEdit()
  }

  function replyToPreviousMessage() {
    if (messages.length === 0) return
    if (!replyingTo) {
      startReply(messages[messages.length - 1])
      return
    }
    const idx = messages.findIndex((m) => m.id === replyingTo!.id)
    if (idx > 0) startReply(messages[idx - 1])
  }

  function findMessage(id: number | undefined): DecryptedMessage | undefined {
    if (id == null) return undefined
    return messages.find((m) => m.id === id)
  }

  function replyPreviewText(m: DecryptedMessage): string {
    if (m.viewOnce) return 'Сообщение с ограниченным просмотром'
    if (m.sensitive && !vaultStore.unlocked) return '🔒 Скрытое сообщение'
    if (m.files) {
      if (!m.caption && m.files.length === 1 && m.files[0].kind === 'voice') return '🎤 Голосовое сообщение'
      if (!m.caption && m.files.length === 1 && m.files[0].kind === 'video-circle') return '⭕ Видеосообщение'
      return m.caption || 'Медиа'
    }
    return m.text
  }

  function sendDrawingFrom(message: DecryptedMessage): ((drawing: File) => Promise<void>) | undefined {
    const chatId = chatStore.activeChatId
    const topicId = chatStore.activeTopicId
    if (chatId == null || !canPostChannel || message.viewOnce || message.sensitive) return
    return async (drawing) => {
      if (chatStore.activeChatId !== chatId || chatStore.activeTopicId !== topicId) {
        throw new Error('Откройте исходный диалог, чтобы отправить рисунок')
      }
      if (chatType === 'direct_secret' && username && !secretPeerOnline(username)) {
        throw new Error('Собеседник не в сети. Оставьте редактор открытым и повторите отправку при подключении.')
      }
      await chatStore.sendFiles(chatId, [drawing], undefined, false, undefined, message.spoiler)
    }
  }

  // UI-fix: reply quotes for a photo/video just said "Медиа" with no visual
  // -- return the single image/video attachment so the quote can show a
  // small thumbnail. Voice and video-circle keep their text-only labels
  // above (they already read fine without a preview).
  function replyThumbnailFile(m: DecryptedMessage): FileEnvelope | undefined {
    if (m.viewOnce || (m.sensitive && !vaultStore.unlocked) || !m.files || m.files.length !== 1) return undefined
    const f = m.files[0]
    if (f.kind === 'voice' || f.kind === 'video-circle') return undefined
    if (f.mimeType.startsWith('image/') || f.mimeType.startsWith('video/')) return f
    return undefined
  }

  // ---- in-chat message search ----
  let threadSearchOpen = $state(false)
  let threadSearchQuery = $state('')
  let threadSearchIndex = $state(0)
  let threadSearchServerResults = $state<DecryptedMessage[]>([])
  let threadSearchPending = $state(false)
  let threadSearchError = $state(false)

  $effect(() => {
    const query = threadSearchQuery.trim()
    const chatId = chatStore.activeChatId
    const secret = chatType === 'direct_secret'
    const topic = topicIdInRoute
    threadSearchServerResults = []
    threadSearchPending = false
    threadSearchError = false
    if (!query || chatId == null) return
    const controller = new AbortController()
    threadSearchPending = true
    const update = (results: DecryptedMessage[]) => {
      if (!controller.signal.aborted) threadSearchServerResults = results
    }

    const timer = setTimeout(() => {
      const source = secret
        ? chatStore.searchSecretMessages(query, controller.signal, hits =>
          update(hits.map(hit => ({ ...hit, from: '', to: '' }))), chatId)
        : chatStore.searchMessages(chatId, query, controller.signal).then(results => {
          if (topic === topicIdInRoute) update(results)
        })
      void source.catch(() => {
        if (!controller.signal.aborted) threadSearchError = true
      }).finally(() => {
        if (!controller.signal.aborted) threadSearchPending = false
      })
    }, 200)
    return () => { clearTimeout(timer); controller.abort() }
  })

  const threadSearchMatches = $derived(threadSearchServerResults.filter(message =>
    chatStore.activeChatId != null && !messageVisibility.isHidden(chatStore.activeChatId, message.id, message.createdAt)))

  let threadSearchInputEl: HTMLInputElement | undefined = $state()

  function openThreadSearch() {
    pinnedListOpen = false
    threadSearchOpen = true
    threadSearchQuery = ''
    threadSearchIndex = 0
    threadSearchServerResults = []
    void tick().then(() => threadSearchInputEl?.focus())
  }

  function closeThreadSearch() {
    threadSearchOpen = false
  }

  function jumpToSearchMatch(dir: 1 | -1) {
    const n = threadSearchMatches.length
    if (n === 0) return
    threadSearchIndex = (threadSearchIndex + dir + n) % n
    void showSearchMessage(threadSearchMatches[threadSearchIndex].id)
  }

  async function showSearchMessage(id: number) {
    const chatId = chatStore.activeChatId
    if (chatId == null) return
    if (!document.getElementById(`msg-${id}`)) {
      chatStore.pendingSearchJump = { chatId, messageId: id }
      await loadOpenedChat(chatId).catch(() => { sendError = 'Не удалось открыть сообщение' })
    } else {
      scrollToMessage(id)
    }
  }

  function jumpToSearchResult(m: DecryptedMessage) {
    const idx = threadSearchMatches.findIndex((x) => x.id === m.id)
    if (idx >= 0) threadSearchIndex = idx
    threadSearchOpen = false
    void showSearchMessage(m.id)
  }

  // U: highlight the actual matched word/phrase inside the current search
  // hit, not just the message row. Operates on already-markdown-rendered
  // HTML but only touches text nodes (via a detached DOM walk), so it can
  // never corrupt tag structure/attributes even if the query happens to
  // match something inside a tag's source text.
  function highlightSearchTerm(html: string, query: string): string {
    const q = query.trim()
    if (!q) return html
    const container = document.createElement('div')
    container.innerHTML = html
    const walker = document.createTreeWalker(container, NodeFilter.SHOW_TEXT)
    const nodes: Text[] = []
    let n: Node | null
    while ((n = walker.nextNode())) nodes.push(n as Text)
    const qLower = q.toLowerCase()
    for (const textNode of nodes) {
      const text = textNode.textContent ?? ''
      const idx = text.toLowerCase().indexOf(qLower)
      if (idx === -1) continue
      const frag = document.createDocumentFragment()
      if (idx > 0) frag.appendChild(document.createTextNode(text.slice(0, idx)))
      const mark = document.createElement('mark')
      mark.className = 'search-term-highlight'
      mark.textContent = text.slice(idx, idx + q.length)
      frag.appendChild(mark)
      if (idx + q.length < text.length) frag.appendChild(document.createTextNode(text.slice(idx + q.length)))
      textNode.replaceWith(frag)
    }
    return container.innerHTML
  }

  function isActiveSearchHit(m: DecryptedMessage): boolean {
    return threadSearchOpen && threadSearchMatches[threadSearchIndex]?.id === m.id
  }

  // ---- spoiler text (D.1): click reveals, switching chats re-hides ----
  // Per-message, not per-span -- clicking any spoiler in a message reveals
  // all of that message's spoilers, which covers the common "one spoiler
  // per message" case without tracking individual span indices.
  let revealedSpoilerMessageIds = $state<Set<number>>(new Set())

  $effect(() => {
    void username // re-run (and clear) whenever the open chat changes
    revealedSpoilerMessageIds = new Set()
  })

  function onMessageTextClick(e: MouseEvent, m: DecryptedMessage) {
    if (!(e.target as HTMLElement).closest('.spoiler')) return
    if (revealedSpoilerMessageIds.has(m.id)) return
    revealedSpoilerMessageIds = new Set([...revealedSpoilerMessageIds, m.id])
  }

  // AK: media spoiler reveal -- same shared set as text spoiler above, just
  // triggered by tapping the blurred media itself rather than a `.spoiler`
  // span inside rendered markdown.
  function revealSpoilerMedia(m: DecryptedMessage) {
    if (revealedSpoilerMessageIds.has(m.id)) return
    revealedSpoilerMessageIds = new Set([...revealedSpoilerMessageIds, m.id])
  }

  // The server grants each open. Tab-local state controls when to hide the
  // granted view again without spending another view in the background.
  let openViews = $state<Record<number, number>>({})
  let openingViews = $state<Set<number>>(new Set())
  let viewOnceNow = $state(Date.now())

  $effect(() => {
    const id = setInterval(() => (viewOnceNow = Date.now()), 1000)
    return () => clearInterval(id)
  })

  function isViewOpen(m: DecryptedMessage): boolean {
    return (openViews[m.id] ?? 0) > viewOnceNow
  }

  function isLockedViewOnce(m: DecryptedMessage): boolean {
    return !!m.viewOnce && m.from !== authStore.user?.username && !isViewOpen(m)
  }

  function viewUnavailable(m: DecryptedMessage): boolean {
    const v = m.viewOnce
    if (!v) return false
    return !!v.unavailable || (v.firstViewedAt != null && v.seconds != null &&
      (v.firstViewedAt + v.seconds) * 1000 <= viewOnceNow)
  }

  // Mirrors the bubble content branches below: emoji-only sizing/borderless
  // treatment only makes sense for a plain-text message or a plain caption
  // on an otherwise-simple attachment, never for polls/checklists/locations/
  // call-links/locked view-once, which have their own bubble chrome.
  function bubbleEmojiCount(m: DecryptedMessage): number {
    if (m.poll || m.checklist || m.location || isLockedViewOnce(m)) return 0
    if (m.files) return m.caption ? emojiOnlyCount(m.caption) : 0
    if (m.text.startsWith(callLinkPrefix)) return 0
    return emojiOnlyCount(m.text)
  }

  // item 3: a video-circle should send bare, no surrounding chat-bubble
  // frame -- same idea as the emoji-only bubble above, just gated on file
  // kind instead of text content. Only a lone circle with no caption; a
  // caption (or other attachments alongside it) still needs a normal bubble
  // to hold that text/those files.
  function isBareVideoCircle(m: DecryptedMessage): boolean {
    return !isLockedViewOnce(m) && !!m.files && m.files.length === 1 && m.files[0].kind === 'video-circle' && !m.caption
  }

  async function openViewOnce(m: DecryptedMessage) {
    const chatId = chatStore.activeChatId
    if (chatId == null || openingViews.has(m.id) || viewUnavailable(m)) return
    openingViews = new Set([...openingViews, m.id])
    try {
      const result = await chatStore.viewMessage(chatId, m.id)
      if (!result.granted || chatStore.activeChatId !== chatId) return
      const v = result.viewOnce
      const timeLimit = v?.seconds != null && v.firstViewedAt != null
        ? (v.firstViewedAt + v.seconds) * 1000
        : Infinity
      openViews[m.id] = Math.min(timeLimit, result.openUntil == null ? Infinity : result.openUntil * 1000)
    } catch (err) {
      sendError = err instanceof Error ? err.message : 'Не удалось открыть сообщение'
    } finally {
      openingViews = new Set([...openingViews].filter((id) => id !== m.id))
    }
  }

  function formatLiveLocationRemaining(expiresAt: number): string {
    const totalSec = Math.max(0, Math.round((expiresAt - viewOnceNow) / 1000))
    const days = Math.floor(totalSec / 86400)
    const hours = Math.floor((totalSec % 86400) / 3600)
    const minutes = Math.floor((totalSec % 3600) / 60)
    if (days > 0) return `${days} д ${hours} ч`
    if (hours > 0) return `${hours} ч ${minutes} мин`
    if (minutes > 0) return `${minutes} мин`
    return `${totalSec} с`
  }

  function viewOnceHint(m: DecryptedMessage): string {
    const v = m.viewOnce
    if (!v) return ''
    if (viewUnavailable(m) && !isViewOpen(m)) return 'Просмотр недоступен'
    const parts: string[] = []
    if (v.maxViews != null) parts.push(`${Math.max(0, v.maxViews - v.views)} из ${v.maxViews} просмотров`)
    if (v.seconds != null) parts.push(`${v.seconds} с после открытия`)
    return parts.join(' · ') || 'Смотреть один раз'
  }

  // Ticking "Nс" while a duration-limited view-once message is open, so the
  // viewer sees it's about to vanish -- purely a local display countdown,
  // the actual deletion is the server's sweep (see StartAutoDeleteSweeper).
  function viewOnceCountdown(m: DecryptedMessage): string | undefined {
    const v = m.viewOnce
    if (!v || v.seconds == null || v.firstViewedAt == null) return undefined
    const remaining = v.firstViewedAt * 1000 + v.seconds * 1000 - viewOnceNow
    if (remaining <= 0) return 'Истекло'
    return `${Math.ceil(remaining / 1000)} с`
  }

  $effect(() => {
    if (threadSearchMatches.length > 0) {
      threadSearchIndex = Math.min(threadSearchIndex, threadSearchMatches.length - 1)
      scrollToMessage(threadSearchMatches[threadSearchIndex].id)
    }
  })

  // ---- sensitive-content vault ----
  let sendSensitive = $state(false)
  let vaultUnlockOpen = $state(false)

  // ---- view-once media, sending side (D.3) ----
  let sendViewOnce = $state(false)
  let viewOnceMaxViews = $state(1)
  let viewOnceSeconds = $state(0)
  let viewOnceConfigOpen = $state(false)

  function currentViewBudget() {
    if (!sendViewOnce || !(viewOnceMaxViews > 0 || viewOnceSeconds > 0)) return undefined
    return { maxViews: viewOnceMaxViews > 0 ? viewOnceMaxViews : undefined, seconds: viewOnceSeconds > 0 ? viewOnceSeconds : undefined }
  }

  // ---- media spoiler, sending side (AK, extends D.1's text spoiler) ----
  let sendSpoilerMedia = $state(false)

  function requestVaultUnlock() {
    vaultUnlockOpen = true
  }

  // 1: "скрыть за паролем"/"смотреть один раз" used to be always-visible
  // toolbar icons next to the composer -- now they only surface via a
  // hold (mobile) / right-click (desktop) menu on the Send button itself,
  // same idea as Telegram's hold-to-schedule on its send button.
  let sendMenuOpen = $state(false)
  let sendMenuRoot: HTMLDivElement | undefined = $state()
  const SEND_HOLD_MS = 400
  let sendHoldTimer: ReturnType<typeof setTimeout> | undefined
  let sendHoldTriggered = false

  function onSendPointerDown(e: PointerEvent) {
    if (e.pointerType === 'mouse') return // desktop uses right-click instead
    sendHoldTriggered = false
    ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
    sendHoldTimer = setTimeout(() => {
      sendHoldTimer = undefined
      sendHoldTriggered = true
      sendMenuOpen = true
    }, SEND_HOLD_MS)
  }

  function onSendPointerUp() {
    if (sendHoldTimer) {
      clearTimeout(sendHoldTimer)
      sendHoldTimer = undefined
    }
    // sendHoldTriggered (if set) is left for onSendClick to consume --
    // the click event that follows this same interaction is what actually
    // needs to be swallowed to stop the type="submit" button from sending.
  }

  function onSendPointerCancel() {
    if (sendHoldTimer) {
      clearTimeout(sendHoldTimer)
      sendHoldTimer = undefined
    }
  }

  function onSendContextMenu(e: MouseEvent) {
    e.preventDefault()
    sendMenuOpen = true
  }

  function onSendClick(e: MouseEvent) {
    if (sendHoldTriggered) {
      e.preventDefault()
      sendHoldTriggered = false
    }
  }

  // ---- multi-select for bulk delete/forward ----
  let selectMode = $state(false)
  let selectedIds = $state<Set<number>>(new Set())

  function enterSelectMode(id: number) {
    openMessageMenuId = undefined
    selectMode = true
    selectedIds = new Set([id])
  }

  function toggleSelect(id: number) {
    const next = new Set(selectedIds)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    selectedIds = next
  }

  function exitSelectMode() {
    selectMode = false
    selectedIds = new Set()
  }

  function bulkDelete() {
    const ownSelected = messages.filter((m) => selectedIds.has(m.id) && m.from === authStore.user?.username)
    if (ownSelected.length === 0) return
    askConfirm('delete-messages', {
      ids: ownSelected.map((m) => m.id),
      title: `Удалить ${ownSelected.length} сообщени${ownSelected.length === 1 ? 'е' : 'я'}?`,
      body: 'Сообщения будут удалены у обеих сторон без возможности восстановления.',
    })
  }

  function bulkForward() {
    const selected = messages.filter((m) => selectedIds.has(m.id))
    if (selected.length === 0) return
    openForwardModalMulti(selected)
  }

  // ---- reactions ----
  const QUICK_REACTIONS = ['👍', '❤️', '😂', '😮', '😢', '🔥']

  function pickReaction(m: DecryptedMessage, emoji: string) {
    openMessageMenuId = undefined
    if (chatStore.activeChatId != null) void chatStore.toggleReaction(chatStore.activeChatId, m.id, emoji)
  }

  function pickPollOption(m: DecryptedMessage, optionIndex: number) {
    if (chatStore.activeChatId != null) void chatStore.votePoll(chatStore.activeChatId, m.id, optionIndex).catch(err => {
      sendError = err instanceof Error ? err.message : 'Не удалось проголосовать'
    })
  }

  function pickChecklistItem(m: DecryptedMessage, itemIndex: number) {
    if (chatStore.activeChatId == null) return
    void chatStore.toggleChecklistItem(chatStore.activeChatId, m.id, itemIndex).catch((err) => {
      sendError = err instanceof Error ? err.message : 'Не удалось изменить отметку'
    })
  }

  function selfReactedWith(m: DecryptedMessage, emoji: string): boolean {
    const self = authStore.user?.username
    return (m.reactions ?? []).some((r) => r.emoji === emoji && r.usernames.includes(self ?? ''))
  }

  function onMessageDblClick(m: DecryptedMessage) {
    if (chatPrefs.doubleClickAction === 'reply') startReply(m)
    else if (chatStore.activeChatId != null) void chatStore.toggleReaction(chatStore.activeChatId, m.id, chatPrefs.quickReactionEmoji)
  }

  // ---- swipe-to-reply (touch/mouse drag) ----
  let swipeStartX = 0
  let swipeStartY = 0
  let swipeMessage: DecryptedMessage | undefined
  let swipeOffset = $state(0)
  let swipeActiveId = $state<number | undefined>(undefined)
  const SWIPE_THRESHOLD = 56

  function onSwipeStart(e: PointerEvent, m: DecryptedMessage) {
    // Touch only -- on desktop this gesture area overlaps text selection
    // (mouse-drag to select), so swipe-to-reply only activates for touch
    // pointers to avoid fighting that.
    if (e.pointerType !== 'touch') return
    swipeStartX = e.clientX
    swipeStartY = e.clientY
    swipeMessage = m
    swipeActiveId = m.id
  }

  function onSwipeMove(e: PointerEvent) {
    if (!swipeMessage || swipeActiveId !== swipeMessage.id) return
    const dx = e.clientX - swipeStartX
    const dy = e.clientY - swipeStartY
    if (Math.abs(dy) > Math.abs(dx)) return
    swipeOffset = Math.max(0, Math.min(dx, SWIPE_THRESHOLD * 1.4))
  }

  function onSwipeEnd() {
    if (swipeMessage && swipeOffset >= SWIPE_THRESHOLD) startReply(swipeMessage)
    swipeOffset = 0
    swipeActiveId = undefined
    swipeMessage = undefined
  }

  function deleteOwnMessage(m: DecryptedMessage) {
    openMessageMenuId = undefined
    askConfirm('delete-message', {
      id: m.id,
      title: 'Удалить сообщение?',
      body: 'Сообщение будет удалено у обеих сторон без возможности восстановления.',
    })
  }

  // ---- per-message hover menu (edit/delete/forward), anchored outside the bubble ----
  let openMessageMenuId = $state<number | undefined>(undefined)

  // UI-audit: .message-menu always opened upward (bottom: calc(100% +
  // 0.3rem)) with no check for whether there's actually room above --
  // for any message near the top of the scrolled list, the menu (quick
  // reactions, "Ответить", etc.) rendered underneath the fixed
  // .app-header and those items became genuinely unclickable, not just
  // visually clipped. Same class of bug as the profile "⋮" menu fixed
  // earlier today, missed here since it's a different component. A
  // Svelte action rather than a reactive style: the check only needs to
  // run once, right when the menu actually mounts and its real
  // getBoundingClientRect() is known -- CSS alone can't know how close a
  // specific message is to the top of the viewport.
  function autoFlipMenu(node: HTMLElement) {
    const rect = node.getBoundingClientRect()
    if (rect.top < 60) node.classList.add('open-down')
    return {}
  }

  function toggleMessageMenu(e: MouseEvent, id: number) {
    e.stopPropagation()
    openMessageMenuId = openMessageMenuId === id ? undefined : id
  }

  // AM: right-click on a message opens the same menu the "..." button does,
  // instead of the browser's native context menu -- selMode/swipe already
  // have their own click semantics on this row, so this only kicks in when
  // neither is active (right-click while selecting/swiping stays native,
  // there's nothing useful to override there).
  function onMessageContextMenu(e: MouseEvent | KeyboardEvent, id: number) {
    if (selectMode) return
    updateQuoteSelection()
    if (selectedQuote?.id === id) { e.preventDefault(); return }
    e.preventDefault()
    openMessageMenuId = id
  }

  async function copyMessageText(m: DecryptedMessage) {
    if (m.viewOnce) return
    const text = m.caption || m.text
    if (!text) return
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      // Clipboard API unavailable/denied -- nothing more to do, the menu
      // action just silently no-ops rather than throwing.
    }
    openMessageMenuId = undefined
  }

  // ---- pinned messages ----
  function isPinned(m: DecryptedMessage): boolean {
    const chatId = chatStore.activeChatId
    if (chatId == null) return false
    return (chatStore.pinnedByChat[chatId] ?? []).some((p) => p.id === m.id)
  }

  let pinConfirmTarget = $state<DecryptedMessage | undefined>(undefined)
  let pinForEveryone = $state(false)
  let pinSubmitting = $state(false)

  async function togglePin(m: DecryptedMessage) {
    openMessageMenuId = undefined
    const chatId = chatStore.activeChatId
    if (chatId == null) return
    const pin = chatStore.pinnedByChat[chatId]?.find((message) => message.id === m.id)
    if (!pin) {
      pinConfirmTarget = m
      pinForEveryone = false
      return
    }
    try {
      await chatStore.unpinMessage(chatId, m.id, pin.personalPin === true)
    } catch {
      sendError = 'Не удалось открепить сообщение'
    }
  }

  async function confirmPin() {
    const chatId = chatStore.activeChatId
    const m = pinConfirmTarget
    if (chatId == null || !m || pinSubmitting) return

    const everyone = pinForEveryone && !saved
    pinSubmitting = true
    try {
      await chatStore.pinMessage(chatId, m.id, !everyone)
      pinConfirmTarget = undefined
      if (everyone) {
        const who = authStore.user?.displayName || authStore.user?.username || ''
        const snippet = m.sensitive ? '🔒 Скрытое сообщение' : pinnedSummary(m)
        const display = snippet.length > 60 ? `${snippet.slice(0, 60)}…` : snippet
        await chatStore.sendSystemMessage(chatId, `${who} закрепил(а) сообщение: «${display}»`)
          .catch(() => { sendError = 'Сообщение закреплено, но запись о закрепе не отправилась' })
      }
    } catch {
      sendError = 'Не удалось закрепить сообщение'
    } finally {
      pinSubmitting = false
    }
  }

  let pinnedIndex = $state(0)
  let pinnedListOpen = $state(false)
  // Briefly highlighted in the timeline after jumping to it via the pinned
  // bar/list or a search match (T/U: visual confirmation of where you landed).
  let highlightedMessageId = $state<number | undefined>(undefined)
  let highlightTimer: ReturnType<typeof setTimeout> | undefined

  function scrollToMessage(id: number) {
    const el = document.getElementById(`msg-${id}`)
    el?.scrollIntoView({ behavior: 'smooth', block: 'center' })
    highlightedMessageId = id
    clearTimeout(highlightTimer)
    highlightTimer = setTimeout(() => (highlightedMessageId = undefined), 2000)
  }

  function cyclePinned() {
    const chatId = chatStore.activeChatId
    if (chatId == null) return
    const pinned = chatStore.pinnedByChat[chatId] ?? []
    if (pinned.length === 0) return
    const index = pinnedIndex % pinned.length
    scrollToMessage(pinned[index].id)
    pinnedIndex = (index + 1) % pinned.length
  }

  function pinnedVideoCircle(message?: DecryptedMessage): FileEnvelope | undefined {
    if (!message || message.viewOnce || message.spoiler || (message.sensitive && !vaultStore.unlocked)) return undefined
    const file = message.files?.length === 1 ? message.files[0] : undefined
    return file?.kind === 'video-circle' ? file : undefined
  }

  // Same "Опрос/Чеклист/Геопозиция — <details>" summary used by the pinned
  // bar and the pinned-messages list, instead of falling through to m.text
  // (which for these types is the raw envelope JSON, not display text).
  function pinnedSummary(m?: DecryptedMessage): string {
    if (!m) return ''
    if (m.viewOnce) return 'Сообщение с ограниченным просмотром'
    // J23: found while auditing the sidebar raw-JSON preview leak -- m.text
    // for a sensitive message is already unwrapped plaintext (parseEnvelope
    // strips the {"type":"sensitive",...} envelope), so without this guard
    // the pinned bar/list, thread search results and the pin-confirm dialog
    // all showed the real content regardless of the vault lock (the message
    // bubble itself masks it via m.sensitive && !vaultStore.unlocked).
    if (m.sensitive && !vaultStore.unlocked) return '🔒 Скрытое сообщение'
    if (m.poll) return `Опрос — ${m.poll.question}`
    if (m.checklist) return `Чеклист — ${m.checklist.title}`
    if (m.location) return '📍 Геопозиция'
    if (m.files) {
      if (m.files.length === 1 && m.files[0].kind === 'sticker') return 'Стикер'
      if (!m.caption && m.files.length === 1 && m.files[0].kind === 'voice') return '🎤 Голосовое сообщение'
      if (!m.caption && m.files.length === 1 && m.files[0].kind === 'video-circle') return 'Видеосообщение'
      return m.caption || 'Медиа'
    }
    return m.text
  }

  function jumpToPinned(m: DecryptedMessage) {
    const chatId = chatStore.activeChatId
    if (chatId == null) return
    const pinned = chatStore.pinnedByChat[chatId] ?? []
    const idx = pinned.findIndex((p) => p.id === m.id)
    if (idx >= 0) pinnedIndex = idx
    pinnedListOpen = false
    scrollToMessage(m.id)
  }

  // ---- forward message modal ----
  let forwardModalOpen = $state(false)
  let forwardingMessages: DecryptedMessage[] = $state([])
  let forwardShowName = $state(true)
  let forwarding = $state(false)
  let forwardError = $state('')
  let forwardedPairs = new Set<string>()
  // G/Y: always a checkbox multi-select list (Telegram-style round
  // checkmarks -- reuses .message-select-checkbox, same as message
  // multi-select) rather than "tap forwards immediately, toggle a mode for
  // multi-select" from the original G pass -- simpler and matches how the
  // mobile/desktop pickers were separately described.
  let forwardSelectedChatIds = $state<Set<number>>(new Set())
  // Y: forwarding media with the caption stripped -- sends just the
  // file(s), no text. Only meaningful (and only shown) when at least one of
  // the forwarded messages actually has a caption to strip.
  let forwardStripCaption = $state(false)

  function senderDisplayName(m: DecryptedMessage): string {
    if (m.from === authStore.user?.username) return authStore.user.displayName
    if (contact && m.from === contact.username) return contact.displayName
    return m.from
  }

  // "Переслано от" attribution -- display name plus the actual @username,
  // so it's preserved on forward instead of only ever showing the name.
  function senderAttribution(m: DecryptedMessage): string {
    const name = senderDisplayName(m)
    return name === m.from ? `@${m.from}` : `${name} (@${m.from})`
  }

  function openForwardModal(m: DecryptedMessage) {
    openForwardModalMulti([m])
  }

  function openForwardModalMulti(list: DecryptedMessage[]) {
    openMessageMenuId = undefined
    if (forwarding) return
    forwardingMessages = list
    forwardShowName = privacyPrefs.showNameOnForward
    forwardError = ''
    forwardedPairs = new Set()
    forwardSelectedChatIds = new Set()
    forwardStripCaption = false
    forwardModalOpen = true
    // "Избранное" only exists in chatStore.chats once it's been fetched at
    // least once -- ensure it's there so it shows up as a forward target
    // even if this account has never opened Favorites before.
    void chatStore.openSavedChat()
  }

  function toggleForwardChatSelected(chatId: number) {
    if (forwarding) return
    const next = new Set(forwardSelectedChatIds)
    if (next.has(chatId)) next.delete(chatId)
    else next.add(chatId)
    forwardSelectedChatIds = next
  }

  async function forwardTo(chatIds: number[], deferredChatIds = new Set<number>()) {
    const sourceChatId = chatStore.activeChatId
    if (sourceChatId == null || forwardingMessages.length === 0 || chatIds.length === 0 || forwarding) return
    const topicId = chatStore.activeTopicId
    const messages = forwardingMessages
    const showName = forwardShowName
    const stripCaption = forwardStripCaption
    const delivered = forwardedPairs
    forwarding = true
    forwardError = ''
    try {
      for (const chatId of chatIds) {
        for (const message of messages) {
          const pair = `${chatId}:${message.id}`
          if (delivered.has(pair)) continue
          const from = showName ? senderAttribution(message) : null
          await chatStore.forwardMessage(sourceChatId, chatId, message, from, stripCaption,
            deferredChatIds.has(chatId), chatId === sourceChatId ? topicId : undefined)
          delivered.add(pair)
        }
      }
      if (chatStore.activeChatId === sourceChatId && chatStore.activeTopicId === topicId) {
        forwardModalOpen = false
        exitSelectMode()
      }
    } catch (err) {
      forwardError = err instanceof Error ? err.message : 'Не удалось переслать сообщение'
    } finally {
      forwarding = false
    }
  }

  function confirmForwardMulti(e: Event) {
    e.preventDefault()
    const sourceChatId = chatStore.activeChatId
    if (sourceChatId == null || forwarding) return
    const chatIds = [...forwardSelectedChatIds]
    const offlineTargets = new Map<number, string>()
    for (const chat of chatStore.chats) {
      if (!forwardSelectedChatIds.has(chat.id) || chat.type !== 'direct_secret' || !chat.peer) continue
      if (forwardingMessages.every((message) => forwardedPairs.has(`${chat.id}:${message.id}`))) continue
      if (!secretPeerOnline(chat.peer.username)) offlineTargets.set(chat.id, chat.peer.username)
    }
    if (offlineTargets.size) {
      offlineSecretOffer = {
        chatId: sourceChatId,
        recipients: [...new Set(offlineTargets.values())],
        enqueue: () => void forwardTo(chatIds, new Set(offlineTargets.keys())),
        kind: 'forward',
      }
      return
    }
    void forwardTo(chatIds)
  }

  function forwardTargetLabel(c: (typeof chatStore.chats)[number]): string {
    if (c.type === 'group' || c.type === 'channel' || c.type === 'service') return c.title
    return c.peer?.displayName ?? c.title ?? c.conferenceRoomCode
  }

  function canChangeSharedHistory(chat: ChatSummary) {
    return !['group', 'channel', 'conference'].includes(chat.type) || chat.role === 'owner' || chat.role === 'admin'
  }

  function sidebarChatTitle(chat: ChatSummary) {
    if (chat.type === 'saved') return 'Избранное'
    if (chat.peer) return contactDisplayName(chat.peer)
    if (chat.type === 'conference') return chat.title || `Конференция ${chat.conferenceRoomCode}`
    return chat.title
  }

  function chatHref(chat: ChatSummary): string {
    if (chat.peer) return `#/chat/${chat.peer.username}${chat.type === 'direct_secret' ? '/secret' : ''}`
    if (chat.type === 'saved') return '#/chat/saved'
    if (chat.type === 'conference' && chat.conferenceRoomCode) return `#/chat/c/${chat.conferenceRoomCode}`
    return `#/chat/g/${chat.id}`
  }

  function pinnedChatIcon(c: (typeof chatStore.chats)[number]): IconName {
    if (c.type === 'service') return 'bell'
    if (c.type === 'channel') return 'megaphone'
    if (c.type === 'group') return 'users'
    if (c.type === 'conference') return 'chat'
    if (c.type === 'saved') return 'bookmark'
    return 'person'
  }

  let chatContext = $state<{ id: number; x: number; y: number }>()
  let chatContextEl: HTMLDivElement | undefined = $state()
  let chatContextAnchor: HTMLElement | undefined
  let muteChatId = $state<number>()
  let muteDuration = $state<number | null>(60 * 60_000)
  const contextChat = $derived(chatStore.chats.find((chat) => chat.id === chatContext?.id))

  function closeChatContext(restoreFocus = false) {
    chatContext = undefined
    if (restoreFocus) chatContextAnchor?.focus()
    chatContextAnchor = undefined
  }

  function showChatContext(row: HTMLElement, x: number, y: number) {
    const id = Number(row.dataset.contextChat)
    if (!chatStore.chats.some(chat => chat.id === id)) return
    chatContextAnchor = row
    chatContext = { id, x, y }
    void tick().then(() => {
      const menu = chatContextEl
      if (!menu || chatContextAnchor !== row || !chatContext) return
      chatContext.x = Math.max(8, Math.min(x, window.innerWidth - menu.offsetWidth - 8))
      chatContext.y = Math.max(8, Math.min(y, window.innerHeight - menu.offsetHeight - 8))
      menu.querySelector('button')?.focus({ preventScroll: true })
    })
  }

  function openChatContext(e: MouseEvent | KeyboardEvent, x: number, y: number) {
    if (!(e.target instanceof Element)) return false
    const row = e.target.closest<HTMLElement>('[data-context-chat]')
    if (!row?.dataset.contextChat) return false
    e.preventDefault()
    if (!suppressChatClick) {
      cancelChatLongPress()
      showChatContext(row, x, y)
    }
    return true
  }

  function onChatListContextMenu(e: MouseEvent) {
    openChatContext(e, e.clientX, e.clientY)
  }

  async function runChatContextAction(chat: ChatSummary, action: 'open' | 'archive' | 'pin' | 'mute' | 'read' | 'folder' | 'clear' | 'delete' | 'select') {
    closeChatContext(action === 'pin' || action === 'read')
    try {
      if (action === 'open') {
        const route = sidebarHref(chatHref(chat))
        if (isAndroidApp) {
          if (!await androidRequest<boolean>('openChatInBrowser', { route })) throw new Error('Не удалось открыть чат в браузере')
        } else {
          window.open(route, '_blank', 'popup,noopener,noreferrer')
        }
      } else if (action === 'pin') {
        await chatStore.setChatPins([chat.id], sidebarPinOrder(chat) == null, pinFolder)
      } else if (action === 'archive') {
        const archived = !chat.archived
        await chatStore.setArchived(chat.id, archived)
        if (chatStore.activeChatId === chat.id && archiveOpen !== archived) navigateChat('#/chat')
        toastStore.show({ title: archived ? 'Чат в архиве' : 'Чат возвращён из архива', action: 'Отменить',
          onClick: () => void chatStore.setArchived(chat.id, !archived).catch(() => toastStore.show({ title: 'Не удалось отменить действие' })) })
      } else if (action === 'read') {
        if (chat.markedUnread || chat.unreadCount > 0) await chatStore.markChatRead(chat)
        else await chatStore.setMarkedUnread(chat.id, true)
      } else if (action === 'mute') {
        if (mutedChats.isMuted(chat.id)) await mutedChats.unmute(chat.id)
        else {
          muteDuration = 60 * 60_000
          muteChatId = chat.id
        }
      } else if (action === 'folder') {
        openFolderManager([chat.id])
      } else if (action === 'select') {
        toggleSelectedChat(chat.id)
      } else if (action === 'clear') {
        askConfirm('clear-chat', {
          id: chat.id,
          title: 'Очистить историю?',
          body: `Будет очищена история чата «${sidebarChatTitle(chat)}».`,
        })
      } else {
        askConfirm('delete-chat', {
          id: chat.id,
          title: 'Удалить чат?',
          body: `Чат «${sidebarChatTitle(chat)}» и вся переписка будут удалены у всех участников. Это действие нельзя отменить.`,
        })
      }
    } catch (err) {
      toastStore.show({ title: err instanceof Error ? err.message : 'Не удалось выполнить действие' })
    }
  }

  let selectedChatIds = $state<Set<number>>(new Set())
  let batchChatBusy = $state(false)
  const selectedPinnedChats = $derived(pinnedChats.filter((chat) => selectedChatIds.has(chat.id)))
  let longPress: { pointerId: number; x: number; y: number; timer: ReturnType<typeof setTimeout> } | undefined
  let suppressChatClick = false
  let archiveGesture: { pointerId: number; x: number; y: number; chatId: number } | undefined
  let swipedChat = $state<{ id: number; offset: number }>()
  let peekChat = $state<ChatSummary>()
  let peekMessages = $state<DecryptedMessage[]>()
  let peekError = $state(false)

  async function showChatPreview(chat: ChatSummary) {
    peekChat = chat
    peekMessages = undefined
    peekError = false
    try {
      const items = await chatStore.previewChat(chat)
      if (peekChat?.id === chat.id) peekMessages = items.filter(item => !messageVisibility.isHidden(chat.id, item.id, item.createdAt))
    } catch { if (peekChat?.id === chat.id) peekError = true }
  }

  function toggleSelectedChat(id: number) {
    const ids = new Set(selectedChatIds)
    if (ids.has(id)) ids.delete(id)
    else ids.add(id)
    selectedChatIds = ids
  }

  function activateChatRow(e: MouseEvent | KeyboardEvent, path: string) {
    if (e instanceof KeyboardEvent && e.key !== 'Enter' && e.key !== ' ') return
    const row = e.currentTarget as HTMLElement
    const id = Number(row.dataset.contextChat)
    if (suppressChatClick && e instanceof MouseEvent) {
      suppressChatClick = false
      e.preventDefault()
      e.stopPropagation()
      return
    }
    if (id > 0 && (e.ctrlKey || e.metaKey || selectedChatIds.size > 0)) {
      e.preventDefault()
      toggleSelectedChat(id)
    } else {
      if (e instanceof KeyboardEvent) e.preventDefault()
      navigateChat(path)
    }
  }

  function onChatPointerDown(e: PointerEvent) {
    suppressChatClick = false
    if (e.pointerType !== 'touch' || !e.isPrimary || !(e.target instanceof Element)) return
    const row = e.target.closest<HTMLElement>('[data-context-chat]')
    if (!row || e.target.closest('button')) return
    const id = Number(row.dataset.contextChat)
    if (!(id > 0)) return
    cancelChatLongPress()
    if (!selectedChatIds.size && chatsById.get(id)?.type !== 'saved' && !e.target.closest('[data-chat-avatar]')) archiveGesture = { pointerId: e.pointerId, x: e.clientX, y: e.clientY, chatId: id }
    const timer = setTimeout(() => {
      archiveGesture = undefined
      const chat = chatsById.get(id)
      if (chat && (e.target as Element).closest('[data-chat-avatar]')) void showChatPreview(chat)
      else showChatContext(row, e.clientX, e.clientY)
      suppressChatClick = true
      longPress = undefined
    }, 500)
    longPress = { pointerId: e.pointerId, x: e.clientX, y: e.clientY, timer }
  }

  function onChatPointerMove(e: PointerEvent) {
    const gesture = archiveGesture
    if (gesture?.pointerId === e.pointerId) {
      const dx = e.clientX - gesture.x
      const dy = e.clientY - gesture.y
      if (Math.abs(dy) > 14 && Math.abs(dy) > Math.abs(dx)) archiveGesture = undefined
      else if (dx < -12) swipedChat = { id: gesture.chatId, offset: Math.max(dx, -100) }
      else swipedChat = undefined
    }
    if (longPress?.pointerId === e.pointerId && Math.hypot(e.clientX - longPress.x, e.clientY - longPress.y) > 10) {
      cancelChatLongPress()
    }
  }

  function cancelChatLongPress() {
    if (longPress) clearTimeout(longPress.timer)
    longPress = undefined
  }

  function finishChatGesture(e: PointerEvent) {
    const gesture = archiveGesture
    const swipe = swipedChat
    cancelChatLongPress()
    archiveGesture = undefined
    swipedChat = undefined
    if (e.type !== 'pointerup' || gesture?.pointerId !== e.pointerId || !swipe || swipe.offset > -74) return
    const chat = chatsById.get(swipe.id)
    if (!chat) return
    suppressChatClick = true
    void runChatContextAction(chat, 'archive')
  }

  onDestroy(cancelChatLongPress)

  async function batchPinChats(pin: boolean) {
    batchChatBusy = true
    try {
      await chatStore.setChatPins([...selectedChatIds], pin, pinFolder)
      selectedChatIds = new Set()
    } catch (err) {
      sendError = err instanceof Error ? err.message : 'Не удалось изменить закрепы'
    } finally {
      batchChatBusy = false
    }
  }

  async function moveSelectedPinnedChat(direction: -1 | 1) {
    if (selectedPinnedChats.length !== 1) return
    const ids = pinnedChats.map((chat) => chat.id)
    const index = ids.indexOf(selectedPinnedChats[0].id)
    const next = index + direction
    if (next < 0 || next >= ids.length) return
    const [id] = ids.splice(index, 1)
    ids.splice(next, 0, id)
    try {
      await chatStore.reorderPinnedChats(ids, pinFolder)
    } catch {
      await chatStore.loadChats()
      sendError = 'Не удалось изменить порядок закрепов'
    }
  }

  let dragPinnedId: number | undefined = $state(undefined)
  let dragOverPinnedId: number | undefined = $state(undefined)

  function onPinnedDragStart(e: DragEvent, id: number) {
    dragPinnedId = id
    if (e.dataTransfer) {
      e.dataTransfer.effectAllowed = 'move'
      e.dataTransfer.setData('text/plain', String(id))
    }
  }

  function onPinnedDragOver(e: DragEvent, id: number) {
    if (dragPinnedId == null) return
    e.preventDefault()
    dragOverPinnedId = dragPinnedId === id ? undefined : id
  }

  function onPinnedDrop(e: DragEvent, id: number) {
    if (dragPinnedId == null) return
    e.preventDefault()
    void dropPinned(id)
  }

  async function dropPinned(target?: number) {
    const from = dragPinnedId
    onPinnedDragEnd()
    if (target === from || target == null || from == null) return
    const ids = pinnedChats.map((chat) => chat.id)
    const fromIndex = ids.indexOf(from)
    const toIndex = ids.indexOf(target)
    if (fromIndex < 0 || toIndex < 0) return
    ids.splice(fromIndex, 1)
    ids.splice(toIndex, 0, from)
    try {
      await chatStore.reorderPinnedChats(ids, pinFolder)
    } catch {
      sendError = 'Не удалось изменить порядок закрепов'
    }
  }

  function startTouchPinDrag(event: PointerEvent, id: number) {
    if (event.pointerType !== 'touch' || !event.isPrimary) return
    event.stopPropagation()
    cancelChatLongPress()
    const handle = event.currentTarget as HTMLElement
    handle.setPointerCapture(event.pointerId)
    dragPinnedId = id
  }

  function touchPinTarget(event: PointerEvent) {
    const row = document.elementFromPoint(event.clientX, event.clientY)?.closest<HTMLElement>('[data-sidebar-pinned]')
    return row ? Number(row.dataset.contextChat) : undefined
  }

  function onPinnedDragEnd() {
    dragPinnedId = undefined
    dragOverPinnedId = undefined
  }

  let offlineSecretOffer = $state<{
    chatId: number
    recipients: string[]
    enqueue: () => void
    kind?: 'forward' | 'live'
  }>()
  const queuedSecretMessages = $derived(chatType === 'direct_secret' && chatStore.activeChatId != null
    ? chatStore.queuedSecretMessages(chatStore.activeChatId) : [])

  function secretPeerOnline(recipient: string) {
    return chatStore.wsStatus === 'connected' && presenceStore.isOnline(recipient)
  }

  function offerSecretQueue(chatId: number, enqueue: () => void, kind?: 'live') {
    if (chatType !== 'direct_secret' || !username || secretPeerOnline(username)) return false
    offlineSecretOffer = { chatId, recipients: [username], enqueue, kind }
    return true
  }

  function chooseOfflineSecret(deferred: boolean) {
    const offer = offlineSecretOffer
    offlineSecretOffer = undefined
    if (!offer || offer.chatId !== chatStore.activeChatId) return
    if (deferred) {
      offer.enqueue()
    } else {
      try {
        for (const recipient of offer.recipients) chatStore.remindWhenOnline(recipient)
      } catch {
        sendError = 'Не удалось сохранить напоминание на устройстве'
      }
    }
  }

  async function send(deferred = false) {
    const chatId = chatStore.activeChatId
    if (sending || chatId == null) return
    const key = draftKey
    const unsentText = text
    const value = unsentText.trim()

    if (editingMessageId != null) {
      if (!value && pendingFiles.length === 0) return
      sending = true
      sendError = ''
      try {
        if (pendingFiles.length > 0) {
          await chatStore.editMessageWithFiles(
            chatId,
            editingMessageId,
            pendingFiles.map((p) => (p.existing ? { existing: p.existing } : { file: p.file })),
            value || undefined,
          )
        } else {
          await chatStore.editMessage(chatId, editingMessageId, value)
        }
        if (draftKey === key) cancelEdit()
      } catch (err) {
        sendError = err instanceof Error ? err.message : 'Не удалось изменить сообщение'
      } finally {
        sending = false
      }
      return
    }

    if (!value && pendingFiles.length === 0) return
    if (!deferred && offerSecretQueue(chatId, () => void send(true))) return
    sending = true
    sendError = ''
    try {
      const viewOnce = currentViewBudget()
      if (pendingFiles.length > 0) {
        await chatStore.sendFiles(
          chatId,
          pendingFiles.map((p) => p.file!),
          value || undefined,
          sendSensitive,
          viewOnce,
          sendSpoilerMedia,
          deferred,
          replyingTo && { id: replyingTo.id, quote: replyQuote },
        )
      } else {
        const payload = replyQuote && replyingTo ? JSON.stringify({ type: 'quoted-reply', text: value, replyQuote, sensitive: sendSensitive })
          : sendSensitive ? JSON.stringify({ type: 'sensitive', text: value }) : value
        await chatStore.sendToChat(chatId, payload, replyingTo?.id, viewOnce, deferred)
      }
      if (key && readDraft(key) === unsentText) writeDraft(key, '')
      if (draftKey !== key) return
      if (text === unsentText) text = ''
      clearTray()
      replyingTo = undefined
      replyQuote = undefined
      sendSensitive = false
      sendViewOnce = false
      viewOnceConfigOpen = false
      sendSpoilerMedia = false
    } catch (err) {
      sendError = err instanceof Error ? err.message : 'Не удалось отправить сообщение'
    } finally {
      sending = false
    }
  }

  function onSubmit(e: Event) {
    e.preventDefault()
    void send()
  }

  let stickersOpen = $state(false)
  function closeStickers() {
    stickersOpen = false
    if (sharedStickerPack) navigateChat('#/chat')
  }

  async function sendSticker(pack: StickerPack, sticker: StickerItem, deferred = false): Promise<boolean> {
    const chatId = chatStore.activeChatId
    if (chatId == null || sending) return false
    if (!deferred && offerSecretQueue(chatId, () => {
      void sendSticker(pack, sticker, true).then((sent) => { if (sent) closeStickers() }).catch((err) => {
        closeStickers()
        sendError = err instanceof Error ? err.message : 'Не удалось отправить стикер'
      })
    })) return false
    sending = true
    try {
      await chatStore.sendSticker(chatId, pack, sticker, currentViewBudget(), deferred)
      if (chatStore.activeChatId === chatId) {
        sendViewOnce = false
        viewOnceConfigOpen = false
      }
      return true
    } finally {
      sending = false
    }
  }

  let attachMenuOpen = $state(false)
  let attachMenuRoot: HTMLDivElement | undefined = $state()
  let mediaInputEl: HTMLInputElement | undefined = $state()
  let fileInputEl: HTMLInputElement | undefined = $state()

  function onWindowClick(e: MouseEvent) {
    if (listActionsRoot && !listActionsRoot.contains(e.target as Node)) listActionsOpen = false
    if (chatContext && !chatContextEl?.contains(e.target as Node)) closeChatContext()
    if (attachMenuRoot && !attachMenuRoot.contains(e.target as Node)) attachMenuOpen = false
    if (videoCameraChooser && !videoCameraMenuRoot?.contains(e.target as Node)) videoCameraChooser = false
    if (chatMenuRoot && !chatMenuRoot.contains(e.target as Node)) chatMenuOpen = false
    if (membersRoot && !membersRoot.contains(e.target as Node)) membersOpen = false
    if (sendMenuRoot && !sendMenuRoot.contains(e.target as Node)) sendMenuOpen = false
    if (mediaPickerMode === 'hover' && emojiPickerRoot && !emojiPickerRoot.contains(e.target as Node)) closeMediaPicker()
    openMessageMenuId = undefined
    selectionToolbar = undefined
  }

  // UI-audit: none of this component's own inline modals (poll/checklist/
  // link/forward/create-group) closed on Escape, only via the backdrop
  // click or an explicit Cancel button -- one shared handler rather than
  // duplicating the same keydown listener five times. Guards mirror each
  // modal's own Cancel button (don't close forward/create-group mid-submit).
  function onWindowKeydown(e: KeyboardEvent) {
    const target = e.target
    if (target instanceof HTMLElement && (e.key === 'ContextMenu' || (e.shiftKey && e.key === 'F10'))) {
      const bounds = target.getBoundingClientRect()
      if (openChatContext(e, bounds.left, bounds.bottom)) return
      if (target.matches('[data-message-id]')) onMessageContextMenu(e, Number(target.dataset.messageId))
      return
    }
    if (target instanceof HTMLElement && listEl && (target === listEl || target.matches('[data-message-id]') && listEl.contains(target))) {
      if (!e.altKey && !e.shiftKey && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) {
        const rows = Array.from(listEl.querySelectorAll<HTMLElement>('[data-message-id]'))
        if (!rows.length) return
        const index = rows.indexOf(target)
        const down = e.key === 'ArrowDown'
        let next = index + (down ? 1 : -1)
        if (e.ctrlKey || e.metaKey) next = down ? rows.length - 1 : 0
        else if (index < 0) next = down ? 0 : rows.length - 1
        next = Math.max(0, Math.min(rows.length - 1, next))
        e.preventDefault()
        rows[next].focus()
        rows[next].scrollIntoView({ block: 'nearest' })
        return
      }
    }
    if (e.key !== 'Escape') return
    if (peekChat) { peekChat = undefined; return }
    if (handleRecordingBack(e)) return
    if (mediaPickerMode) { closeMediaPicker(); return }
    if (attachMenuOpen) { attachMenuOpen = false; return }
    if (listActionsOpen) {
      listActionsOpen = false
      listActionsButton?.focus()
      return
    }
    if (offlineSecretOffer) {
      offlineSecretOffer = undefined
      return
    }
    if (chatContext) {
      closeChatContext(true)
      return
    }
    if (muteChatId != null) {
      muteChatId = undefined
      return
    }
    if (folderManagerOpen && !folderEditorOpen) {
      closeFolderManager()
      return
    }
    if (selectedChatIds.size && !folderEditorOpen && !confirmAction) {
      selectedChatIds = new Set()
      return
    }
    if (openMessageMenuId != null) {
      openMessageMenuId = undefined
      return
    }
    if (pollModalOpen) pollModalOpen = false
    else if (checklistModalOpen) checklistModalOpen = false
    else if (checklistAppendId != null && !checklistAppendBusy) checklistAppendId = undefined
    else if (linkModalOpen) linkModalOpen = false
    else if (forwardModalOpen && !forwarding) forwardModalOpen = false
    else if (createGroupOpen && !creatingGroup) createGroupOpen = false
  }

  // Picking files only stages them -- nothing uploads yet. That's what
  // makes reordering meaningful: everything queued goes out together, in
  // tray order, as one album message when the user hits send (or, while
  // editing, replaces the message's media in that order).
  function onFilesPicked(e: Event) {
    const input = e.target as HTMLInputElement
    const files = input.files ? [...input.files] : []
    input.value = ''
    const added = files.map((file) => ({
      id: crypto.randomUUID(),
      file,
      name: file.name,
      mimeType: file.type || 'application/octet-stream',
      previewUrl: file.type.startsWith('image/') || file.type.startsWith('video/') ? URL.createObjectURL(file) : undefined,
    }))
    pendingFiles = [...pendingFiles, ...added]
  }

  function removePending(id: string) {
    const item = pendingFiles.find((p) => p.id === id)
    if (item) revokePending(item)
    pendingFiles = pendingFiles.filter((p) => p.id !== id)
  }

  // AC: same tray a picked file lands in, just from CameraCaptureModal
  // instead of <input type=file> -- one file at a time (you take one photo/
  // clip, review it in the tray like anything else, then send).
  let cameraModalOpen = $state(false)
  let mediaEditorTargetId = $state<string | undefined>(undefined)
  const mediaEditorTargetFile = $derived(pendingFiles.find((p) => p.id === mediaEditorTargetId)?.file)

  function saveMediaEdit(edited: File) {
    const id = mediaEditorTargetId
    if (!id) return
    pendingFiles = pendingFiles.map((p) => {
      if (p.id !== id) return p
      if (p.previewUrl) URL.revokeObjectURL(p.previewUrl)
      return { ...p, file: edited, existing: undefined, name: edited.name, mimeType: edited.type, previewUrl: URL.createObjectURL(edited) }
    })
    mediaEditorTargetId = undefined
  }

  function addCapturedFile(file: File) {
    pendingFiles = [
      ...pendingFiles,
      {
        id: crypto.randomUUID(),
        file,
        name: file.name,
        mimeType: file.type || 'application/octet-stream',
        previewUrl: URL.createObjectURL(file),
      },
    ]
  }

  // ---- voice messages / round "video circle" messages (H2) ----
  interface Recording {
    chatId: number
    topicId?: number
    kind: 'voice' | 'video-circle'
    session: RecordingSession
    paused: boolean
    elapsed: number
    contour?: ContourPoint[]
    camera?: VideoNoteCamera
  }
  type RecordingDraft = {
    kind: Recording['kind']
    blob: Blob
    durationSec: number
    viewBudget: ReturnType<typeof currentViewBudget>
    spoiler: boolean
    contour?: ContourPoint[]
  }
  let contourEditorOpen = $state(false)
  let recording = $state<Recording | undefined>(undefined)
  const recordingDrafts = $state<Record<string, RecordingDraft>>({})
  const recordingDraftKey = $derived(chatStore.activeChatId == null ? undefined : draftRecordingKey(chatStore.activeChatId, topicIdInRoute))
  const recordingDraft = $derived(recordingDraftKey ? recordingDrafts[recordingDraftKey] : undefined)
  let recordingDraftUrl = $state<string>()
  let draftVideo = $state<HTMLVideoElement>()
  let draftPaused = $state(true)
  $effect(() => {
    const draft = recordingDraft
    if (!draft || draft.kind !== 'video-circle') {
      recordingDraftUrl = undefined
      return
    }
    const url = URL.createObjectURL(draft.blob)
    recordingDraftUrl = url
    draftPaused = true
    return () => URL.revokeObjectURL(url)
  })

  function toggleDraftPlayback() {
    if (!draftVideo) return
    if (draftVideo.paused) void draftVideo.play().catch(() => (recordError = 'Не удалось воспроизвести видеосообщение'))
    else draftVideo.pause()
  }

  function draftRecordingKey(chatId: number, topicId?: number) {
    return `${chatId}:${topicId ?? 0}`
  }
  let recordError = $state('')
  const mobileVideoCamera = window.matchMedia('(pointer: coarse)').matches
  let videoCameraChooser = $state(false)
  let videoCameraMenuRoot = $state<HTMLDivElement>()
  let videoPreviewMirror = $state<boolean>()
  let videoCameraBusy = $state(false)
  let videoCameraChoices = $state<MediaDeviceInfo[]>([])

  async function openVideoCameraChooser() {
    videoCameraChooser = !videoCameraChooser
    if (!videoCameraChooser) return
    try {
      videoCameraChoices = (await navigator.mediaDevices.enumerateDevices()).filter(device => device.kind === 'videoinput' && device.deviceId)
    } catch {
      recordError = 'Не удалось получить список камер'
    }
  }

  async function changeVideoCamera(choice: VideoNoteCamera) {
    const clip = recording
    videoCameraChooser = false
    if (!clip) {
      rememberVideoNoteCamera(choice)
      return
    }
    if (!clip.session.switchCamera || videoCameraBusy) return
    videoCameraBusy = true
    recordError = ''
    try {
      if (!await clip.session.switchCamera(choice) || clip !== recording) return
      clip.camera = { ...choice, facing: clip.session.camera?.().facing }
      rememberVideoNoteCamera(choice)
    } catch {
      if (clip === recording) {
        clip.camera = clip.session.camera?.()
        recordError = 'Не удалось переключить камеру'
      }
    } finally {
      videoCameraBusy = false
    }
  }
  // 2: one button now, not two -- a tap toggles which kind a hold records,
  // a hold (past RECORD_HOLD_MS) starts recording that kind, same as
  // Telegram's single mic/camera composer button.
  let recordMode = $state<'voice' | 'video-circle'>('voice')
  const tapToRecord = $derived(chatPrefs.recordGesture === 'tap')
  let recordStarting = $state(false)
  let recordPointer: number | undefined

  function switchRecordMode() {
    recordMode = recordMode === 'voice' ? 'video-circle' : 'voice'
  }

  function onRecordClick(event: MouseEvent) {
    if (!tapToRecord && event.detail !== 0) return
    if (recording || recordStarting || sending || recordingDraft) return
    recordLocked = true
    void beginRecording(recordMode)
  }
  const RECORD_HOLD_MS = 280
  let recordHoldTimer: ReturnType<typeof setTimeout> | undefined
  let recordHoldTriggered = $state(false)

  // Slide-up-to-lock, so a long voice/video message doesn't need the
  // finger/button held the whole time -- drag up past RECORD_LOCK_PX while
  // recording and it keeps going after release, same as Telegram's hold
  // gesture. recordDragUpPx drives the lock-hint bubble's position/opacity
  // while dragging (0 = at the button, growing negative as it lifts).
  const RECORD_LOCK_PX = 80
  let recordLocked = $state(false)
  let recordDragUpPx = $state(0)
  // Baseline for the lock-distance measurement. Deliberately NOT set once
  // at pointerdown -- the RECORD_HOLD_MS wait before recording actually
  // starts is enough time for a completely stationary hold to drift more
  // than RECORD_LOCK_PX on a real touchscreen (finger settling, event
  // noise), which was instantly locking every hold, indistinguishable from
  // just holding normally (recording never stopped on release). Instead
  // recordLastY tracks the pointer continuously, and the timer callback
  // takes its baseline from wherever the pointer actually is the moment
  // recording starts -- only movement *after* that counts toward the lock.
  let recordPointerStartY = 0
  let recordLastY = 0

  // AO: the record button lives in a `{:else if ...}{:else}` chain that
  // swaps it out for the record bar the instant `recording` becomes
  // truthy (~RECORD_HOLD_MS into the hold) -- Svelte destroys the button
  // element at that point. A pointer capture set on that element doesn't
  // survive its own removal (the spec has the browser silently release it,
  // no pointercancel guaranteed), so the eventual real release could land
  // on nothing at all: neither onpointerup nor onpointercancel ever fired
  // on the (now-gone) button, and the recording just kept running forever
  // with no way to stop it short of the record bar's own buttons -- this
  // was the actual "release still keeps recording" bug, not the lock
  // gesture. Listening on `window` instead sidesteps the whole problem --
  // these listeners don't care whether the button that started the
  // gesture still exists.
  function onRecordPointerDown(e: PointerEvent) {
    if (tapToRecord || e.button !== 0 || recordPointer != null || recording || recordStarting || sending) return
    recordPointer = e.pointerId
    e.preventDefault()
    recordHoldTriggered = false
    recordLocked = false
    recordDragUpPx = 0
    recordLastY = e.clientY
    window.addEventListener('pointermove', onRecordWindowPointerMove)
    window.addEventListener('pointerup', onRecordWindowPointerUp)
    window.addEventListener('pointercancel', onRecordWindowPointerCancel)
    recordHoldTimer = setTimeout(() => {
      recordHoldTimer = undefined
      recordHoldTriggered = true
      recordPointerStartY = recordLastY
      void beginRecording(recordMode)
    }, RECORD_HOLD_MS)
  }

  function endRecordGesture() {
    recordPointer = undefined
    window.removeEventListener('pointermove', onRecordWindowPointerMove)
    window.removeEventListener('pointerup', onRecordWindowPointerUp)
    window.removeEventListener('pointercancel', onRecordWindowPointerCancel)
  }

  function onRecordWindowPointerMove(e: PointerEvent) {
    if (recordPointer !== e.pointerId) return
    recordLastY = e.clientY
    if (!recordHoldTriggered || recordLocked) return
    const up = Math.max(0, recordPointerStartY - e.clientY)
    recordDragUpPx = up
    if (up >= RECORD_LOCK_PX) {
      recordLocked = true
      recordDragUpPx = 0
    }
  }

  function onRecordWindowPointerUp(event: PointerEvent) {
    if (recordPointer !== event.pointerId) return
    endRecordGesture()
    if (recordHoldTimer) {
      clearTimeout(recordHoldTimer)
      recordHoldTimer = undefined
    }
    if (recordLocked) {
      // Locked -- releasing doesn't stop anything, the record bar's own
      // send/cancel buttons take over from here.
      recordHoldTriggered = false
      return
    }
    if (recordHoldTriggered) {
      recordHoldTriggered = false
      recordFinishRequested = true
      void finishRecording()
    } else {
      switchRecordMode()
    }
  }

  function onRecordWindowPointerCancel(event: PointerEvent) {
    if (recordPointer !== event.pointerId) return
    endRecordGesture()
    if (recordHoldTimer) {
      clearTimeout(recordHoldTimer)
      recordHoldTimer = undefined
    }
    if (recordLocked) return
    if (recordHoldTriggered) {
      recordHoldTriggered = false
      cancelRecording()
    }
  }
  let recordingVideoEl: HTMLVideoElement | undefined = $state()
  let recordTimer: ReturnType<typeof setInterval> | undefined

  // item 5: live level bars while recording a voice message -- there was
  // only the elapsed timer before, no visual feedback that the mic is
  // actually picking anything up. AnalyserNode off the same getUserMedia
  // stream MediaRecorder is already using; a failure here (no Web Audio,
  // odd browser) just means no bars, the recording itself is unaffected.
  const VISUALIZER_BARS = 24
  let visualizerLevels = $state<number[]>(Array(VISUALIZER_BARS).fill(4))
  let visualizerCtx: AudioContext | undefined
  let visualizerRaf: number | undefined

  function startVisualizer(stream: MediaStream) {
    try {
      const AudioCtx = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
      if (!AudioCtx) return
      visualizerCtx = new AudioCtx()
      const source = visualizerCtx.createMediaStreamSource(stream)
      const analyser = visualizerCtx.createAnalyser()
      analyser.fftSize = 64
      source.connect(analyser)
      const data = new Uint8Array(analyser.frequencyBinCount)
      const step = Math.max(1, Math.floor(data.length / VISUALIZER_BARS))
      const tick = () => {
        analyser.getByteFrequencyData(data)
        visualizerLevels = Array.from({ length: VISUALIZER_BARS }, (_, i) => Math.max(4, Math.min(100, (data[i * step] / 255) * 100)))
        visualizerRaf = requestAnimationFrame(tick)
      }
      tick()
    } catch {
      // No visual feedback, recording still proceeds fine.
    }
  }

  function stopVisualizer() {
    if (visualizerRaf != null) cancelAnimationFrame(visualizerRaf)
    visualizerRaf = undefined
    if (visualizerCtx) {
      void visualizerCtx.close()
      visualizerCtx = undefined
    }
    visualizerLevels = Array(VISUALIZER_BARS).fill(4)
  }

  $effect(() => {
    const element = recordingVideoEl
    const clip = recording
    if (!element || clip?.kind !== 'video-circle') return
    // Reattach the camera source after a switch. The canvas stream is used for
    // recording, while the WebView can display the camera directly.
    const stream = clip.camera ? clip.session.previewStream?.() : undefined
    element.srcObject = stream ?? clip.session.stream
    if (!untrack(() => clip.paused)) void element.play().catch(() => {})
    return () => { element.srcObject = null }
  })

  // 3/4: startRecording() awaits getUserMedia, which can take a while (the
  // permission prompt) or resolve after the user already hit cancel. That
  // used to leave the camera/mic stream running with the light still on --
  // cancelRecording() no-opped because `recording` wasn't set yet, so there
  // was nothing for it to call .cancel() on. recordStartCancelled flags
  // exactly that race so the stream gets stopped the moment it does arrive.
  //
  // The same race exists on the *release* side and was the real cause of
  // "release still keeps recording going": onRecordPointerUp fires
  // finishRecording() as soon as recordHoldTriggered is true, but
  // recordHoldTriggered flips true the instant the hold timer fires --
  // well before the awaited getUserMedia (plus, for voice, the RNNoise
  // AudioWorklet setup) actually resolves and `recording` gets assigned.
  // A quick hold-then-release landed finishRecording() while `recording`
  // was still undefined, so it no-opped, and then beginRecording finished
  // moments later and left the recording running with nothing left to stop
  // it except the record bar's own buttons. recordFinishRequested mirrors
  // recordStartCancelled for this path.
  let recordStartCancelled = $state(false)
  let recordFinishRequested = false

  function recordWithContour(contour: ContourPoint[]) {
    contourEditorOpen = false
    recordLocked = true
    void beginRecording('video-circle', contour)
  }

  async function beginRecording(kind: 'voice' | 'video-circle', contour?: ContourPoint[]) {
    const chatId = chatStore.activeChatId
    const topicId = topicIdInRoute
    if (chatId == null || recording || recordStarting || sending || recordingDraft) return
    recordStarting = true
    recordError = ''
    recordStartCancelled = false
    recordFinishRequested = false
    try {
      videoCameraChooser = false
      const camera = kind === 'video-circle' ? videoNoteCamera(mobileVideoCamera) : undefined
      const session = await startRecording(kind === 'voice' ? 'audio' : 'video', camera)
      if (recordStartCancelled || chatStore.activeChatId !== chatId || topicIdInRoute !== topicId) {
        recordStartCancelled = false
        session.cancel()
        return
      }
      recording = { chatId, topicId, kind, session, paused: false, elapsed: 0, contour, camera: session.camera?.() }
      if (kind === 'voice') startVisualizer(session.stream)
      else if (!session.stream.getAudioTracks().length) recordError = 'Микрофон недоступен. Видео записывается без звука.'
      recordTimer = setInterval(() => {
        if (recording) recording.elapsed = recording.session.elapsed()
      }, 200)
      if (recordFinishRequested) {
        recordFinishRequested = false
        void finishRecording()
      }
    } catch {
      recordLocked = false
      recordError = kind === 'voice' ? 'Нет доступа к микрофону' : 'Нет доступа к камере'
    } finally {
      recordStarting = false
    }
  }

  function toggleRecordPause() {
    if (!recording) return
    const { paused, session, kind } = recording
    if (!(paused ? session.resume() : session.pause())) return
    recordLocked = true
    recording.paused = !paused
    recording.elapsed = session.elapsed()
    if (kind === 'voice') {
      if (paused) startVisualizer(session.stream)
      else stopVisualizer()
    } else if (recordingVideoEl) {
      if (paused) void recordingVideoEl.play().catch(() => {})
      else recordingVideoEl.pause()
    }
  }

  function stopRecordTimer() {
    if (recordTimer) clearInterval(recordTimer)
    recordTimer = undefined
  }

  async function finishRecording(sendImmediately = true) {
    if (!recording) return
    const { chatId, topicId, kind, session, contour } = recording
    const viewBudget = currentViewBudget()
    const spoiler = kind === 'video-circle' && sendSpoilerMedia
    stopRecordTimer()
    stopVisualizer()
    recording = undefined
    videoCameraChooser = false
    sendMenuOpen = false
    recordLocked = false
    recordFinishRequested = false
    sending = true
    try {
      const { blob, durationSec } = await session.stop()
      if (durationSec < 0.6) return
      recordingDrafts[draftRecordingKey(chatId, topicId)] = { kind, blob, durationSec, viewBudget, spoiler, contour }
    } catch (err) {
      sendError = err instanceof Error ? err.message : 'Не удалось сохранить запись'
    } finally {
      sending = false
    }
    if (kind === 'voice' && sendImmediately && chatStore.activeChatId === chatId && topicIdInRoute === topicId) void sendRecordingDraft()
  }

  function discardRecordingDraft() {
    if (recordingDraftKey) delete recordingDrafts[recordingDraftKey]
  }

  async function sendRecordingDraft(deferred = false) {
    const chatId = chatStore.activeChatId
    const key = recordingDraftKey
    const draft = recordingDraft
    if (chatId == null || !key || !draft || sending) return
    if (!deferred && offerSecretQueue(chatId, () => void sendRecordingDraft(true))) return
    sending = true
    sendError = ''
    try {
      await chatStore.sendMediaMessage(chatId, draft.blob, draft.kind, draft.durationSec, draft.viewBudget, draft.spoiler, deferred, draft.contour)
      delete recordingDrafts[key]
      if (recordingDraftKey === key) {
        sendViewOnce = false
        viewOnceConfigOpen = false
        sendSpoilerMedia = false
      }
    } catch (err) {
      sendError = err instanceof Error ? err.message : 'Не удалось отправить сообщение'
    } finally {
      sending = false
    }
  }

  function handleRecordingBack(event: Event) {
    if (videoCameraChooser || ((recording || recordStarting) && sendMenuOpen)) {
      videoCameraChooser = false
      sendMenuOpen = false
    } else if (contourEditorOpen) {
      contourEditorOpen = false
    } else if (recording || (recordStarting && !recordStartCancelled)) {
      cancelRecording()
    } else {
      return false
    }
    event.preventDefault()
    return true
  }

  function cancelRecording() {
    recordStartCancelled = recordStarting
    recordFinishRequested = false
    clearTimeout(recordHoldTimer)
    recordHoldTimer = undefined
    endRecordGesture()
    recordHoldTriggered = false
    recordDragUpPx = 0
    recordLocked = false
    videoCameraChooser = false
    sendMenuOpen = false
    stopRecordTimer()
    stopVisualizer()
    const clip = recording
    recording = undefined
    clip?.session.cancel()
  }

  function formatRecordTime(sec: number): string {
    const s = Math.floor(sec)
    return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
  }

  $effect(() => {
    const chatId = chatStore.activeChatId
    const topicId = topicIdInRoute
    if (recording && (recording.chatId !== chatId || recording.topicId !== topicId)) cancelRecording()
  })

  onMount(() => {
    if (!isAndroidApp) return
    window.addEventListener('frunicate-android-back', handleRecordingBack)
    return () => window.removeEventListener('frunicate-android-back', handleRecordingBack)
  })
  onDestroy(cancelRecording)

  // ---- polls / checklists / location (H2) ----
  let pollModalOpen = $state(false)
  let pollQuestion = $state('')
  let pollOptions = $state<string[]>(['', ''])
  let pollMultiple = $state(false)
  let pollAnonymous = $state(false)
  let pollAllowOthers = $state(true)
  let pollAllowForward = $state(false)
  let pollSaving = $state(false)
  let pollError = $state('')
  // Set by startEdit() when editing an existing poll message -- submitPoll
  // then PATCHes that message instead of sending a new one. Editing a poll
  // reuses the same creation modal (Telegram-parity backlog item) rather
  // than falling through to the plain-text composer with raw envelope JSON.
  let pollEditingId = $state<number | undefined>(undefined)

  function openPollModal() {
    pollQuestion = ''
    pollOptions = ['', '']
    pollMultiple = false
    pollAnonymous = false
    pollAllowOthers = true
    pollAllowForward = false
    pollError = ''
    pollEditingId = undefined
    pollModalOpen = true
  }

  function openPollEditModal(m: DecryptedMessage) {
    if (!m.poll) return
    pollQuestion = m.poll.question
    pollOptions = [...m.poll.options]
    pollMultiple = m.poll.multiple
    pollAnonymous = m.poll.anonymous ?? false
    pollAllowOthers = m.interaction?.allowOthers ?? true
    pollAllowForward = m.interaction?.allowForward ?? false
    pollError = ''
    pollEditingId = m.id
    pollModalOpen = true
  }

  function addPollOption() {
    if (pollOptions.length < 10) pollOptions = [...pollOptions, '']
  }

  function removePollOption(i: number) {
    if (pollOptions.length > 2) pollOptions = pollOptions.filter((_, idx) => idx !== i)
  }

  function stableKeys(previous: string[], indexes: number[] | undefined, next: string[]) {
    const byLabel = new Map<string, number[]>()
    previous.forEach((label, index) => {
      const matches = byLabel.get(label) ?? []
      matches.push(indexes?.[index] ?? index)
      byLabel.set(label, matches)
    })
    const used = new Set(indexes ?? previous.map((_, index) => index))
    return next.map(label => {
      const saved = byLabel.get(label)?.shift()
      if (saved != null) return saved
      let key: number
      do { key = crypto.getRandomValues(new Uint32Array(1))[0] & 0x7fffffff } while (used.has(key))
      used.add(key)
      return key
    })
  }

  async function submitPoll(e: Event, deferred = false) {
    e.preventDefault()
    const chatId = chatStore.activeChatId
    if (chatId == null || pollSaving) return
    const question = pollQuestion.trim()
    const options = pollOptions.map((o) => o.trim()).filter(Boolean)
    if (!question || options.length < 2) {
      pollError = 'Укажите вопрос и минимум два варианта ответа'
      return
    }
    const editingId = pollEditingId
    if (editingId == null && !deferred && offerSecretQueue(chatId, () => void submitPoll(e, true))) return
    const previous = messages.find(message => message.id === editingId)
    const policy: InteractionPolicy = {
      kind: 'poll', allowOthers: pollAllowOthers, allowForward: pollAllowOthers && pollAllowForward,
      anonymous: pollAnonymous, multiple: pollMultiple,
      keys: stableKeys(previous?.poll?.options ?? [], previous?.interaction?.keys, options),
    }
    pollSaving = true
    try {
      if (editingId != null) {
        await chatStore.editMessage(chatId, editingId, JSON.stringify({ type: 'poll', question, options, ...policy }), policy)
        pollEditingId = undefined
      } else {
        await chatStore.sendPoll(chatId, question, options, policy, deferred)
      }
      pollModalOpen = false
    } catch (err) {
      pollError = err instanceof Error ? err.message : 'Не удалось отправить опрос'
    } finally {
      pollSaving = false
    }
  }

  let checklistModalOpen = $state(false)
  let checklistTitle = $state('')
  let checklistAnnounceChanges = $state(false)
  let checklistAllowOthers = $state(true)
  let checklistAllowForward = $state(false)
  let checklistAllowAdd = $state(false)
  let checklistClaimedAdds: number[] = []
  let checklistAppendId = $state<number>()
  let checklistAppendText = $state('')
  let checklistAppendBusy = $state(false)

  function openChecklistAppend(m: DecryptedMessage) {
    checklistAppendId = m.id
    checklistAppendText = ''
    checklistError = ''
  }

  async function appendChecklistItem(event: SubmitEvent) {
    event.preventDefault()
    const chatId = chatStore.activeChatId
    const id = checklistAppendId
    const value = checklistAppendText.trim()
    if (chatId == null || id == null || !value || checklistAppendBusy) return
    checklistAppendBusy = true
    checklistError = ''
    try {
      await chatStore.appendChecklistItem(chatId, id, value)
      checklistAppendId = undefined
    } catch (err) {
      checklistError = err instanceof Error ? err.message : 'Не удалось добавить пункт'
    } finally {
      checklistAppendBusy = false
    }
  }
  let checklistSubmitting = $state(false)
  let checklistItems = $state<string[]>(['', ''])
  let checklistError = $state('')
  // Same idea as pollEditingId -- see comment there.
  let checklistEditingId = $state<number | undefined>(undefined)

  function openChecklistModal() {
    checklistTitle = ''
    checklistAnnounceChanges = false
    checklistAllowOthers = true
    checklistAllowForward = false
    checklistAllowAdd = false
    checklistClaimedAdds = []
    checklistItems = ['', '']
    checklistError = ''
    checklistEditingId = undefined
    checklistModalOpen = true
  }

  function openChecklistEditModal(m: DecryptedMessage) {
    if (!m.checklist) return
    checklistTitle = m.checklist.title
    checklistAnnounceChanges = m.checklist.announceChanges
    checklistAllowOthers = m.interaction?.allowOthers ?? true
    checklistAllowForward = m.interaction?.allowForward ?? false
    checklistAllowAdd = m.interaction?.allowAdd ?? false
    checklistClaimedAdds = [...(m.checklist.additionKeys ?? [])]
    checklistItems = [...m.checklist.items]
    checklistError = ''
    checklistEditingId = m.id
    checklistModalOpen = true
  }

  function addChecklistItem() {
    if (checklistItems.length < 30) checklistItems = [...checklistItems, '']
  }

  function removeChecklistItem(i: number) {
    if (checklistItems.length > 1) checklistItems = checklistItems.filter((_, idx) => idx !== i)
  }

  async function submitChecklist(e: Event, deferred = false) {
    e.preventDefault()
    const chatId = chatStore.activeChatId
    if (chatId == null || checklistSubmitting) return
    const title = checklistTitle.trim()
    const items = checklistItems.map((item) => item.trim()).filter(Boolean)
    if (!title || items.length === 0) {
      checklistError = 'Укажите название и хотя бы один пункт'
      return
    }

    const editingId = checklistEditingId
    if (editingId == null && !deferred && offerSecretQueue(chatId, () => void submitChecklist(e, true))) return
    const announceChanges = checklistAnnounceChanges
    const previousMessage = messages.find(message => message.id === editingId)
    const policy: InteractionPolicy = {
      kind: 'checklist', allowOthers: checklistAllowOthers, allowForward: checklistAllowOthers && checklistAllowForward,
      allowAdd: checklistAllowAdd, claimedAdds: checklistClaimedAdds,
      keys: stableKeys(previousMessage?.checklist?.items ?? [], previousMessage?.interaction?.keys, items),
    }
    let announcement = ''
    checklistSubmitting = true
    try {
      if (editingId != null) {
        const previous = previousMessage?.checklist
        if (!previous) throw new Error('Чек-лист не найден')
        const removed = [...previous.items]
        const added = items.filter((item) => {
          const index = removed.indexOf(item)
          if (index < 0) return true
          removed.splice(index, 1)
          return false
        })
        const changes: string[] = []
        if (previous.title !== title) changes.push(`название «${previous.title}» → «${title}»`)
        if (added.length) changes.push(`добавлено: ${added.join(', ')}`)
        if (removed.length) changes.push(`убрано: ${removed.join(', ')}`)
        if (!added.length && !removed.length && items.some((item, i) => item !== previous.items[i])) {
          changes.push('изменён порядок пунктов')
        }
        if (changes.length) announcement = `Изменён чек-лист «${title}»: ${changes.join('. ')}`

        await chatStore.editMessage(chatId, editingId, JSON.stringify({
          type: 'checklist', title, items, announceChanges, ...policy,
        }), policy)
        checklistEditingId = undefined
      } else {
        await chatStore.sendChecklist(chatId, title, items, announceChanges, policy, deferred)
        announcement = `Создан чек-лист «${title}»`
      }
      checklistModalOpen = false
    } catch (err) {
      checklistError = err instanceof Error ? err.message : 'Не удалось сохранить чек-лист'
      return
    } finally {
      checklistSubmitting = false
    }

    if (announceChanges && announcement) {
      try {
        await chatStore.sendSystemMessage(chatId, announcement, deferred)
      } catch {
        sendError = 'Чек-лист сохранён, но запись об изменении отправить не удалось'
      }
    }
  }

  // X: full location flow (map modal, one-shot vs live-share) -- see
  // LocationShareModal.svelte for the picker itself, this is just what it
  // hands off to.
  let locationModalOpen = $state(false)
  let locationEditing = $state<{ chatId: number; messageId: number; location: NonNullable<DecryptedMessage['location']> }>()

  function closeLocationModal() {
    locationModalOpen = false
    locationEditing = undefined
  }

  // In-app location viewer (replaces the old click-through to
  // openstreetmap.org). Tracked by (chatId, messageId) rather than holding
  // the message object itself, since editMessage()/the websocket edit path
  // replace the array element wholesale on every live-location tick -- a
  // held object reference would go stale, this lookup stays live.
  let viewingLocation = $state<{ chatId: number; messageId: number } | undefined>(undefined)
  let viewingLocationMsg = $derived.by(() => {
    if (!viewingLocation) return undefined
    return (chatStore.messagesByChat[viewingLocation.chatId] ?? []).find((mm) => mm.id === viewingLocation!.messageId)
  })

  function locationOwnerAvatar(username: string) {
    if (authStore.user?.username === username) return authStore.user.avatar
    if (contact?.username === username) return contactAvatarUrl(contact)
    return groupMembers.find(member => member.username === username)?.avatar
      ?? chatStore.contacts.find(member => member.username === username)?.avatar
  }

  function openLocationView(messageId: number) {
    if (!chatStore.activeChatId) return
    viewingLocation = { chatId: chatStore.activeChatId, messageId }
  }

  async function sendLocationOnce(lat: number, lng: number, deferred = false) {
    const chatId = chatStore.activeChatId
    if (chatId == null) throw new Error('Чат не найден')
    if (locationEditing) {
      if (chatId !== locationEditing.chatId) throw new Error('Откройте чат с геопозицией')
      await chatStore.editMessage(chatId, locationEditing.messageId, JSON.stringify({
        type: 'location', lat, lng, label: locationEditing.location.label,
      }))
    } else {
      if (!deferred && offerSecretQueue(chatId, () => {
        void sendLocationOnce(lat, lng, true).then(closeLocationModal).catch((err) => {
          sendError = err instanceof Error ? err.message : 'Не удалось отправить геопозицию'
        })
      })) return false
      await chatStore.sendLocation(chatId, lat, lng, undefined, deferred)
    }
    return true
  }

  type PendingLiveLocation = { chatId: number; recipient: string; options: LiveGeoOptions }
  let pendingLiveLocation = $state<PendingLiveLocation>()
  let liveLocationStarting = $state(false)

  async function stopLiveLocationShare(chatId: number, messageId: number) {
    try {
      await liveGeo.stop(chatId, messageId)
    } catch {
      sendError = 'Не удалось остановить передачу геопозиции'
    }
  }

  async function beginLiveLocation(chatId: number, lat: number, lng: number, options: LiveGeoOptions) {
    const point = { lat, lng }
    const share = await chatStore.startLiveLocation(chatId, point, options)
    liveGeo.started(share, point)
  }

  async function startLiveLocationShare(lat: number, lng: number, options: LiveGeoOptions) {
    const chatId = chatStore.activeChatId
    if (chatId == null || !navigator.geolocation) throw new Error('Геолокация недоступна')
    const duration = options.durationMs
    if (duration != null && (!Number.isSafeInteger(Date.now() + duration) || duration <= 0)) throw new Error('Укажите срок трансляции')
    if (liveLocationStarting || pendingLiveLocation) {
      throw new Error('Сначала завершите текущую трансляцию')
    }
    const recipient = chatType === 'direct_secret' ? username : undefined
    if (recipient && offerSecretQueue(chatId, () => {
      pendingLiveLocation = { chatId, recipient, options }
      closeLocationModal()
    }, 'live')) return false

    liveLocationStarting = true
    try {
      await beginLiveLocation(chatId, lat, lng, options)
      return true
    } finally {
      liveLocationStarting = false
    }
  }

  async function startPendingLiveLocation(pending: PendingLiveLocation) {
    liveLocationStarting = true
    let sendingLocation = false
    try {
      const fix = await new Promise<GeolocationPosition>((resolve, reject) => {
        navigator.geolocation.getCurrentPosition(resolve, reject, {
          enableHighAccuracy: true, maximumAge: 0, timeout: 10000,
        })
      })
      if (pendingLiveLocation !== pending || chatStore.activeChatId !== pending.chatId
          || !secretPeerOnline(pending.recipient)) return
      pendingLiveLocation = undefined
      sendingLocation = true
      await beginLiveLocation(
        pending.chatId, fix.coords.latitude, fix.coords.longitude, pending.options,
      )
    } catch (err) {
      if (!sendingLocation && pendingLiveLocation !== pending) return
      pendingLiveLocation = undefined
      sendError = err instanceof Error ? err.message : 'Не удалось получить свежую геопозицию'
    } finally {
      liveLocationStarting = false
    }
  }

  $effect(() => {
    const pending = pendingLiveLocation
    if (pending && !liveLocationStarting && pending.chatId === chatStore.activeChatId && secretPeerOnline(pending.recipient)) {
      untrack(() => void startPendingLiveLocation(pending))
    }
  })

  // AA: "suggest an avatar" -- accepting downloads+decrypts the file (same
  // path as any other attachment), resizes it the same way a direct upload
  // would be, and *adds* it to this account's own avatars (never replaces
  // the current one automatically -- the whole point of "suggest", not
  // "set").
  let acceptingAvatarSuggestionId = $state<number | undefined>(undefined)

  async function acceptAvatarSuggestion(m: DecryptedMessage) {
    if (!m.avatarSuggestion || !chatStore.activeChatId || !authStore.user) return
    acceptingAvatarSuggestionId = m.id
    try {
      const blob = await chatStore.downloadFile(chatStore.activeChatId, m.avatarSuggestion)
      const dataUrl = await resizeImageToDataUrl(new File([blob], m.avatarSuggestion.filename), 512)
      await authStore.updateAvatars([...authStore.user.avatars, dataUrl])
    } catch (err) {
      sendError = err instanceof Error ? err.message : 'Не удалось установить аватарку'
    } finally {
      acceptingAvatarSuggestionId = undefined
    }
  }

  function pollTotalVotes(message: DecryptedMessage): number {
    return message.poll?.voterCount ?? new Set((message.poll?.votes ?? []).flatMap(vote => vote.usernames)).size
  }

  function pollResult(message: DecryptedMessage, option: number) {
    return message.poll?.votes.find(vote => vote.optionIndex === option)
  }

  // ---- drag-to-reorder the tray (pointer events -- works for mouse and touch alike) ----
  let dragId: string | undefined = $state(undefined)
  let dragOverId: string | undefined = $state(undefined)

  function onTrayDragStart(e: DragEvent, id: string) {
    dragId = id
    if (e.dataTransfer) {
      e.dataTransfer.effectAllowed = 'move'
      e.dataTransfer.setData('text/plain', id)
    }
  }

  function onTrayDragOver(e: DragEvent, id: string) {
    e.preventDefault()
    if (dragId && dragId !== id) dragOverId = id
  }

  function onTrayDrop(e: DragEvent, id: string) {
    e.preventDefault()
    dragOverId = undefined
    if (!dragId || dragId === id) return
    const from = pendingFiles.findIndex((p) => p.id === dragId)
    const to = pendingFiles.findIndex((p) => p.id === id)
    if (from === -1 || to === -1) return
    const copy = [...pendingFiles]
    const [moved] = copy.splice(from, 1)
    copy.splice(to, 0, moved)
    pendingFiles = copy
    dragId = undefined
  }

  function onTrayDragEnd() {
    dragId = undefined
    dragOverId = undefined
  }

  onDestroy(() => {
    for (const p of pendingFiles) revokePending(p)
  })

  function callPeer() {
    if (username) void directCallStore.start(username)
  }

  async function inviteToConference() {
    if (!username || !chatStore.activeChatId) return
    const code = randomRoomCode()
    markRoomCreated(code)
    setRoomMeta(code, { kind: 'conference', returnTo: chatRoute })
    try {
      await chatStore.sendToChat(chatStore.activeChatId, `${location.origin}/#/r/${code}`)
    } catch {
      sendError = 'Не удалось отправить приглашение'
    }
    router.navigate(`#/r/${code}`)
  }

  const callLinkPrefix = `${location.origin}/#/r/`

  function formatTime(iso: string): string {
    return new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  }

  function formatDateLabel(iso: string): string {
    const d = new Date(iso)
    const today = new Date()
    const yesterday = new Date(today)
    yesterday.setDate(yesterday.getDate() - 1)
    if (d.toDateString() === today.toDateString()) return 'Сегодня'
    if (d.toDateString() === yesterday.toDateString()) return 'Вчера'
    return d.toLocaleDateString([], { day: 'numeric', month: 'long', year: d.getFullYear() !== today.getFullYear() ? 'numeric' : undefined })
  }

  // Consecutive messages from the same sender within a few minutes render
  // as one visual group -- avatar/tail only on the group, not per bubble.
  const GROUP_WINDOW_MS = 5 * 60 * 1000
  interface MessageGroup {
    own: boolean
    messages: DecryptedMessage[]
  }
  type TimelineItem =
    | { kind: 'date'; label: string }
    | { kind: 'unread' }
    | { kind: 'group'; group: MessageGroup }
    | { kind: 'system'; message: DecryptedMessage }

  const timeline = $derived.by((): TimelineItem[] => {
    if (!contact) return []
    const items: TimelineItem[] = []
    let lastDay = ''
    let currentGroup: MessageGroup | undefined
    for (const m of messages) {
      const own = m.from === authStore.user?.username
      const day = new Date(m.createdAt).toDateString()
      if (day !== lastDay) {
        items.push({ kind: 'date', label: formatDateLabel(m.createdAt) })
        lastDay = day
        currentGroup = undefined
      }
      if (m.id === unreadStart) {
        items.push({ kind: 'unread' })
        currentGroup = undefined
      }
      if (m.system) {
        items.push({ kind: 'system', message: m })
        currentGroup = undefined
        continue
      }
      const last = currentGroup?.messages[currentGroup.messages.length - 1]
      const withinWindow = last && new Date(m.createdAt).getTime() - new Date(last.createdAt).getTime() < GROUP_WINDOW_MS
      if (currentGroup && currentGroup.own === own && withinWindow) {
        currentGroup.messages.push(m)
      } else {
        currentGroup = { own, messages: [m] }
        items.push({ kind: 'group', group: currentGroup })
      }
    }
    return items
  })

  // ---- composer: multiline + selection-based markdown formatting ----
  let composerEl: HTMLTextAreaElement | undefined = $state()

  function onComposerKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      if (emojiMatches.length > 0) {
        emojiMatches = []
        emojiTriggerStart = undefined
      } else if (editingMessageId != null) {
        cancelEdit()
      }
      return
    }
    if (e.key === 'ArrowUp' && emojiMatches.length === 0) {
      if (e.ctrlKey || e.metaKey) {
        e.preventDefault()
        replyToPreviousMessage()
        return
      }
      if (!e.shiftKey && !e.altKey && composerEl && composerEl.selectionStart === 0 && composerEl.selectionEnd === 0) {
        e.preventDefault()
        editPreviousOwnMessage()
        return
      }
      return
    }
    if (
      e.key === 'ArrowDown' &&
      editingMessageId != null &&
      !e.ctrlKey &&
      !e.metaKey &&
      !e.shiftKey &&
      !e.altKey &&
      composerEl &&
      composerEl.selectionStart === composerEl.value.length &&
      composerEl.selectionEnd === composerEl.value.length
    ) {
      e.preventDefault()
      editNextOwnMessage()
      return
    }
    if (e.key !== 'Enter') return
    if (emojiMatches.length > 0) {
      e.preventDefault()
      pickEmojiSuggestion(emojiMatches[0])
      return
    }
    const sendNow =
      chatPrefs.sendKey === 'ctrl-enter'
        ? e.ctrlKey || e.metaKey
        : chatPrefs.sendKey === 'shift-enter'
          ? e.shiftKey
          : chatPrefs.sendKey === 'enter-ctrl-newline'
            ? !(e.ctrlKey || e.metaKey)
            : !e.shiftKey
    if (sendNow) {
      e.preventDefault()
      void send()
    }
  }

  function autoGrow() {
    if (!composerEl) return
    composerEl.style.height = 'auto'
    composerEl.style.height = `${Math.min(composerEl.scrollHeight, 160)}px`
  }

  // ---- emoji suggestions: typing ":word" (RU or EN) offers matching emoji ----
  let emojiMatches = $state<EmojiEntry[]>([])
  let emojiTriggerStart: number | undefined

  function updateEmojiSuggestions() {
    if (!composerEl) return
    const cursor = composerEl.selectionStart
    const before = text.slice(0, cursor)
    // Matches on the word being typed right now, no ":" trigger needed --
    // clarified after the colon-based version shipped: suggestions should
    // just track the last word continuously, and picking one replaces that
    // word with the emoji (pickEmojiSuggestion below already does this,
    // since it always overwrites from emojiTriggerStart to the cursor).
    const match = before.match(/([a-zа-яё]{2,20})$/i)
    if (!match) {
      emojiMatches = []
      emojiTriggerStart = undefined
      return
    }
    emojiTriggerStart = cursor - match[0].length
    emojiMatches = searchEmoji(match[0])
  }

  function pickEmojiSuggestion(entry: EmojiEntry) {
    if (!composerEl || emojiTriggerStart == null) return
    const cursor = composerEl.selectionStart
    const start = emojiTriggerStart
    text = text.slice(0, start) + entry.emoji + ' ' + text.slice(cursor)
    const newCursor = start + entry.emoji.length + 1
    emojiMatches = []
    emojiTriggerStart = undefined
    void tick().then(() => {
      composerEl?.focus()
      composerEl?.setSelectionRange(newCursor, newCursor)
      autoGrow()
    })
  }

  function onComposerInput() {
    autoGrow()
    updateEmojiSuggestions()
  }

  function wrapSelection(before: string, after: string = before) {
    if (!composerEl) return
    const { selectionStart, selectionEnd, value } = composerEl
    const selected = value.slice(selectionStart, selectionEnd)
    text = value.slice(0, selectionStart) + before + selected + after + value.slice(selectionEnd)
    selectionToolbar = undefined
    void tick().then(() => {
      if (!composerEl) return
      composerEl.focus()
      const cursor = selectionEnd + before.length
      composerEl.setSelectionRange(selectionStart + before.length, cursor)
      autoGrow()
    })
  }

  // ---- full emoji picker (P) -- separate from the composer's `:keyword`
  // autocomplete (emojiMatches/emojiSuggestions.ts, a small hand-picked
  // dictionary) -- this is the full categorized/searchable picker. ----
  let mediaPickerMode = $state<'hover' | 'pinned'>()
  let mediaPickerTimer: ReturnType<typeof setTimeout> | undefined
  let emojiPickerRoot: HTMLDivElement | undefined = $state()
  const savedGifCaptionPrefix = 'Wikimedia Commons · '

  function hoverMediaPicker(event: PointerEvent) {
    if (event.pointerType !== 'mouse' || mediaPickerMode === 'pinned') return
    clearTimeout(mediaPickerTimer)
    if (!mediaPickerMode) mediaPickerTimer = setTimeout(() => { mediaPickerMode = 'hover' }, 140)
  }

  function leaveMediaPicker() {
    clearTimeout(mediaPickerTimer)
    if (mediaPickerMode === 'hover') mediaPickerTimer = setTimeout(closeMediaPicker, 180)
  }

  function closeMediaPicker() {
    clearTimeout(mediaPickerTimer)
    mediaPickerMode = undefined
  }

  function toggleMediaPicker() {
    clearTimeout(mediaPickerTimer)
    if (mediaPickerMode === 'pinned') closeMediaPicker()
    else {
      mediaPickerMode = 'pinned'
      if (mobileVideoCamera) composerEl?.blur()
    }
  }

  function manageableStickers() {
    closeMediaPicker()
    stickersOpen = true
  }

  async function sendPickerGif(file: File, credit?: string, deferred = false) {
    const chatId = chatStore.activeChatId
    if (chatId == null || sending) return
    if (!deferred && offerSecretQueue(chatId, () => {
      void sendPickerGif(file, credit, true).catch(err => { sendError = err.message })
    })) return
    sending = true
    try {
      await chatStore.sendFiles(chatId, [file], credit ? savedGifCaptionPrefix + credit : undefined,
        false, currentViewBudget(), sendSpoilerMedia, deferred)
      if (chatStore.activeChatId === chatId) {
        sendViewOnce = false
        viewOnceConfigOpen = false
        sendSpoilerMedia = false
      }
    } finally {
      sending = false
    }
  }

  function saveableGifs(message: DecryptedMessage) {
    return !message.viewOnce && !message.sensitive && (!message.spoiler || revealedSpoilerMessageIds.has(message.id))
      ? message.files?.filter(file => file.mimeType.toLowerCase() === 'image/gif') ?? []
      : []
  }

  async function saveMessageGif(message: DecryptedMessage, file: FileEnvelope) {
    const chatId = chatStore.activeChatId
    openMessageMenuId = undefined
    if (chatId == null) return
    try {
      const blob = await chatStore.downloadFile(chatId, file)
      const credit = message.caption?.startsWith(savedGifCaptionPrefix) ? message.caption.slice(savedGifCaptionPrefix.length) : undefined
      await api.gifs.save(blob, file.filename.replace(/\.gif$/i, '').slice(0, 200), credit)
      toastStore.show({ title: 'GIF сохранён', body: 'Коллекция доступна на вкладке GIF.' })
    } catch (err) {
      sendError = err instanceof Error ? err.message : 'Не удалось сохранить GIF'
    }
  }

  onDestroy(closeMediaPicker)

  function insertEmoji(emoji: string) {
    if (!composerEl) return
    const { selectionStart, selectionEnd, value } = composerEl
    text = value.slice(0, selectionStart) + emoji + value.slice(selectionEnd)
    // P/item 11: stay open after a pick so multiple emoji can be inserted in
    // a row -- only the explicit close button / click-outside (onClose) or
    // sending the message dismisses the popover now.
    void tick().then(() => {
      if (!composerEl) return
      composerEl.focus()
      const cursor = selectionStart + emoji.length
      composerEl.setSelectionRange(cursor, cursor)
      autoGrow()
    })
  }

  // ---- link insertion modal ----
  let linkModalOpen = $state(false)
  let linkModalText = $state('')
  let linkModalUrl = $state('')
  let linkModalRange: { start: number; end: number } | undefined

  function openLinkModal() {
    if (!composerEl) return
    const { selectionStart, selectionEnd, value } = composerEl
    linkModalRange = { start: selectionStart, end: selectionEnd }
    linkModalText = value.slice(selectionStart, selectionEnd)
    linkModalUrl = ''
    selectionToolbar = undefined
    linkModalOpen = true
  }

  function confirmLinkModal(e: Event) {
    e.preventDefault()
    if (!composerEl || !linkModalRange) return
    const url = linkModalUrl.trim()
    if (!/^https?:\/\//i.test(url)) return
    const label = linkModalText.trim() || url
    const { start, end } = linkModalRange
    const value = composerEl.value
    const insertion = `[${label}](${url})`
    text = value.slice(0, start) + insertion + value.slice(end)
    linkModalOpen = false
    void tick().then(() => {
      if (!composerEl) return
      composerEl.focus()
      const cursor = start + insertion.length
      composerEl.setSelectionRange(cursor, cursor)
      autoGrow()
    })
  }

  // Telegram-style: selecting text in the composer shows a small floating
  // formatting popup on its own (mouseup/keyup/touchend), the same way
  // Telegram's does -- not gated behind right-click, which doesn't fire
  // reliably (or at all) for a touch text-selection. Right-click on a
  // selection also shows it, in place of the browser's native menu.
  let selectionToolbar = $state<{ top: number; left: number } | undefined>(undefined)

  // Precise pointer coordinates when the update came from a mouse/touch
  // event (mouseup, touchend) place the popup right at the selection's end;
  // a keyboard-driven selection (Shift+Arrow) has no such coordinate, so it
  // falls back to floating above the textarea's own position instead.
  function updateSelectionToolbar(e?: MouseEvent | TouchEvent | KeyboardEvent) {
    if (!composerEl || composerEl.selectionStart === composerEl.selectionEnd) {
      selectionToolbar = undefined
      return
    }
    if (e && 'clientX' in e) {
      selectionToolbar = { top: e.clientY, left: e.clientX }
      return
    }
    if (e && 'changedTouches' in e && e.changedTouches.length > 0) {
      const touch = e.changedTouches[0]
      selectionToolbar = { top: touch.clientY, left: touch.clientX }
      return
    }
    const rect = composerEl.getBoundingClientRect()
    selectionToolbar = { top: rect.top, left: rect.left + rect.width / 2 }
  }

  function onComposerContextMenu(e: MouseEvent) {
    if (!composerEl || composerEl.selectionStart === composerEl.selectionEnd) return
    e.preventDefault()
    selectionToolbar = { top: e.clientY, left: e.clientX }
  }

  // Blurring closes the popup, but a click on one of its own buttons blurs
  // the textarea too (focus moves to the button) -- the short delay lets
  // that click's own handler (wrapSelection/insertLink) run first instead
  // of the popup vanishing out from under the cursor.
  function onComposerBlur() {
    window.setTimeout(() => {
      selectionToolbar = undefined
    }, 150)
  }
</script>

<div
  class="chat-shell"
  class:embedded={!!activeConference}
  class:thread-open={(!!username || saved || groupChatId != null || !!conferenceRoomCode) && !pinnedListOpen && !threadSearchOpen}
  bind:this={chatShellEl}
>
  {#snippet mobileAppMenu()}
    {#if !activeConference}<div class="mobile-app-menu"><AppMenuButton /></div>{/if}
  {/snippet}
  <div class="folder-rail" style="--rail-width: {railWidth}px">
    <div class="rail-menu"><AppMenuButton /></div>
    {#if !archiveOpen}
    {#each folders as f (f.id)}
      <button
        type="button"
        class="folder-rail-btn"
        class:active={activeFolder === f.id}
        onclick={() => selectFolder(f.id)}
        title={f.label}
        aria-label={f.label}
      >
        <Icon name={f.icon} size={20} />
        {#if railWidth >= RAIL_LABEL_THRESHOLD}<span class="folder-rail-label">{f.label}</span>{/if}
      </button>
    {/each}
    {#each customFolders.folders as f (f.id)}
      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div
        class="folder-rail-btn folder-rail-custom"
        class:active={activeFolder === f.id}
        role="button"
        tabindex="0"
        onclick={() => selectFolder(f.id)}
        title={f.name}
      >
        {#if f.icon.type === 'preset'}
          <Icon name={f.icon.value} size={20} />
        {:else if f.icon.type === 'emoji'}
          <span class="folder-rail-emoji">{f.icon.value}</span>
        {:else}
          <img class="folder-rail-image" src={f.icon.value} alt="" />
        {/if}
        {#if railWidth >= RAIL_LABEL_THRESHOLD}<span class="folder-rail-label">{f.name}</span>{/if}
        {#if activeFolder === f.id}
          <button
            type="button"
            class="icon-btn ghost folder-rail-edit"
            onclick={(e) => {
              e.stopPropagation()
              openEditFolder(f)
            }}
            aria-label="Изменить папку"
            title="Изменить папку"
          >
            <Icon name="pencil" size={12} />
          </button>
        {/if}
      </div>
    {/each}
    <button type="button" class="folder-rail-btn folder-rail-manage" onclick={() => openFolderManager()} title="Редактировать папки" aria-label="Редактировать папки">
      <Icon name="pencil" size={20} />
      {#if railWidth >= RAIL_LABEL_THRESHOLD}<span class="folder-rail-label">Папки</span>{/if}
    </button>
    {/if}
  </div>
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="resize-handle rail-resize-handle" onpointerdown={onRailResizeStart} role="separator" aria-orientation="vertical" aria-label="Изменить ширину панели папок"></div>
  <div class="chat-sidebar" class:chat-list-pane={!pinnedListOpen && !threadSearchOpen} style="--sidebar-width: {sidebarWidth}px">
    {#if pinnedListOpen}
      {@const pinned = chatStore.pinnedByChat[chatStore.activeChatId ?? -1] ?? []}
      <div class="row sidebar-panel-header">
        {@render mobileAppMenu()}
        <button type="button" class="icon-btn ghost" onclick={() => (pinnedListOpen = false)} aria-label="Назад">
          <Icon name="arrow-left" size={18} />
        </button>
        <h1>Закреплённые сообщения</h1>
      </div>
      <div class="pinned-list">
        {#each pinned as p (p.id)}
          {@const circle = pinnedVideoCircle(p)}
          <button type="button" class="pinned-list-item" onclick={() => jumpToPinned(p)}>
            {#if circle}
              <VideoThumbnail chatId={chatStore.activeChatId ?? -1} file={circle} />
            {:else}
              <Icon name="bookmark" size={14} />
            {/if}
            <span>{pinnedSummary(p)}</span>
          </button>
        {/each}
      </div>
    {:else if threadSearchOpen}
      <div class="row sidebar-panel-header">
        {@render mobileAppMenu()}
        <button type="button" class="icon-btn ghost" onclick={closeThreadSearch} aria-label="Назад">
          <Icon name="arrow-left" size={18} />
        </button>
        <h1>Поиск по чату</h1>
      </div>
      <input
        type="text"
        class="search-box"
        bind:this={threadSearchInputEl}
        bind:value={threadSearchQuery}
        placeholder="Поиск по чату…"
      />
      <div class="pinned-list">
        {#each threadSearchMatches as m (m.id)}
          <button type="button" class="pinned-list-item" onclick={() => jumpToSearchResult(m)}>
            <Icon name="search" size={14} />
            <span>{pinnedSummary(m)}</span>
          </button>
        {/each}
        {#if threadSearchPending}<p class="hint">Ищем сообщения…</p>
        {:else if threadSearchError}<p class="error">Не удалось найти сообщения</p>
        {:else if threadSearchQuery.trim() && threadSearchMatches.length === 0}<p class="hint">Ничего не найдено</p>{/if}
      </div>
    {:else}
    <div class="chat-list-toolbar">
      <div class="row chat-list-tools">
        {@render mobileAppMenu()}
        {#if !activeConference}<AppHeader compact />{/if}
        <form class="add-contact" onsubmit={(event) => archiveOpen ? event.preventDefault() : addContact(event)}>
          <label class="chat-list-search">
            <Icon name="search" size={18} />
            <input type="search" bind:value={contactSearch} aria-label="Поиск чатов, контактов и сообщений" placeholder="Поиск" autocomplete="off" />
          </label>
        </form>
        {#if !archiveOpen}
        <div class="dropdown list-actions" bind:this={listActionsRoot}>
          <button type="button" class="icon-btn ghost" aria-label="Действия со списком чатов"
            aria-expanded={listActionsOpen} bind:this={listActionsButton} onclick={() => (listActionsOpen = !listActionsOpen)}>
            <Icon name="plus" size={20} />
          </button>
          {#if listActionsOpen}
            <div class="dropdown-menu">
              <button type="button" onclick={() => openCreateGroup('group')}><Icon name="users" size={17} /> Создать группу</button>
              <button type="button" onclick={() => openCreateGroup('channel')}><Icon name="megaphone" size={17} /> Создать канал</button>
              <button type="button" onclick={() => { listActionsOpen = false; openFolderManager() }}>
                <Icon name="settings" size={17} /> Редактировать папки
              </button>
            </div>
          {/if}
        </div>
        {/if}
      </div>
      {#if filtersOpen}
        <div class="search-filters" aria-label="Фильтры сообщений">
          <label>Чат <select aria-label="Чат" bind:value={filterChat}>
            <option value={undefined}>Все чаты</option>
            {#each chatStore.chats as chat (chat.id)}<option value={chat.id}>{searchHitLabel(chat)}</option>{/each}
          </select></label>
          <label>Отправитель <input type="text" aria-label="Отправитель" bind:value={filterSender} placeholder="@имя" maxlength="64" /></label>
          <label>С <input type="date" aria-label="Дата начала" bind:value={filterStart} /></label>
          <label>По <input type="date" aria-label="Дата окончания" bind:value={filterEnd} /></label>
          <label>Тип <select aria-label="Тип сообщения" bind:value={filterKind}>
            <option value="">Любой</option>
            <option value="media">Фото и видео</option>
            <option value="photo">Фото</option>
            <option value="video">Видео</option>
            <option value="audio">Аудио</option>
            <option value="document">Файлы</option>
            <option value="sticker">Стикеры</option>
            <option value="link">Ссылки</option>
          </select></label>
          <button type="button" class="ghost" onclick={resetSearchFilters}>Сбросить</button>
          <button type="button" class="ghost" onclick={() => (filtersOpen = false)}>Скрыть</button>
        </div>
      {/if}
      {#if archiveOpen}
        <div class="row sidebar-panel-header archive-header">
          <button type="button" class="icon-btn ghost" onclick={closeArchive} aria-label="Из архива к чатам"><Icon name="arrow-left" size={18} /></button>
          <h1>Архив</h1>
        </div>
      {:else}
      <div class="folder-tabs">
        {#each folders as f (f.id)}
          <button type="button" class="folder-tab" class:active={activeFolder === f.id} onclick={() => selectFolder(f.id)}>
            {f.label}
          </button>
        {/each}
        {#each customFolders.folders as f (f.id)}
          <button
            type="button"
            class="folder-tab"
            class:active={activeFolder === f.id}
            onclick={() => (activeFolder === f.id ? openEditFolder(f) : selectFolder(f.id))}
          >
            {f.icon.type === 'emoji' ? f.icon.value + ' ' : ''}{f.name}
          </button>
        {/each}
        <button type="button" class="folder-tab folder-tab-manage" onclick={() => openFolderManager()} aria-label="Редактировать папки" title="Редактировать папки">
          <Icon name="pencil" size={16} />
        </button>
      </div>
      {/if}
    </div>
    <div class="chat-list-body" bind:this={searchList}>
    {#if offline}<p class="hint chat-offline-status" role="status">Нет сети · Сохранённые чаты</p>{/if}
    {#if !archiveOpen && addSearchResults.length > 0}
      <div class="add-search-results">
        {#each addSearchResults as u (u.username)}
          <button type="button" class="add-search-result" onclick={() => openChatWith(u.username)}>
            <Avatar username={u.username} displayName={u.displayName} src={u.avatar || undefined} />
            <span class="add-search-result-info">
              <span class="add-search-result-name">{u.displayName}</span>
              <span class="add-search-result-username">@{u.username}</span>
            </span>
          </button>
        {/each}
      </div>
    {/if}

    {#if selectedChatIds.size}
      <div class="chat-selection-toolbar" aria-label="Выбранные чаты">
        <span class="hint">Выбрано {selectedChatIds.size}</span>
        <button type="button" onclick={() => openFolderManager([...selectedChatIds])}>В папку</button>
        {#if selectedPinnedChats.length < selectedChatIds.size}
          <button type="button" disabled={batchChatBusy} onclick={() => batchPinChats(true)}>Закрепить</button>
        {/if}
        {#if selectedPinnedChats.length}
          <button type="button" disabled={batchChatBusy} onclick={() => batchPinChats(false)}>Открепить</button>
        {/if}
        {#if selectedPinnedChats.length === 1}
          <button type="button" aria-label="Переместить закреп выше" onclick={() => moveSelectedPinnedChat(-1)}>↑</button>
          <button type="button" aria-label="Переместить закреп ниже" onclick={() => moveSelectedPinnedChat(1)}>↓</button>
        {/if}
        <button type="button" onclick={() => (selectedChatIds = new Set())}>Готово</button>
      </div>
    {/if}
    {#if sidebarChats.length === 0 && !showSavedPlaceholder && addSearchResults.length === 0 && messageSearchHits.length === 0 && !messageSearchPending && !addSearchPending && !messageSearchError && !addSearchError}
      <p class="hint">
        {#if contactSearch.trim()}
          Ничего не найдено.
        {:else if archiveOpen}
          В архиве пока нет чатов.
        {:else if activeFolder === 'conference'}
          Чаты конференций появятся после первого входа в конференцию.
        {:else}
          В этой папке пока нет чатов.
        {/if}
      </p>
    {/if}
    {#snippet chatAvatar(chat: (typeof chatStore.chats)[number] | undefined)}
      {#if chat?.peer}
        <Avatar username={chat.peer.username} displayName={contactDisplayName(chat.peer)} src={contactAvatarUrl(chat.peer) || undefined} />
      {:else}
        <span class="conference-icon" class:saved-icon={chat?.type === 'saved'} aria-hidden="true">
          <Icon name={chat ? pinnedChatIcon(chat) : 'chat'} size={18} />
        </span>
      {/if}
    {/snippet}

    {#if addSearchError}<p class="error">Не удалось найти пользователей.</p>{/if}
    {#if searchingMessages}
      <div class="global-search-results" aria-label="Поиск по сообщениям">
        {#if messageSearchPending}<p class="hint">Ищем сообщения…</p>{/if}
        {#if messageSearchError}<p class="error">Не удалось найти сообщения.</p>{/if}
        {#if !messageSearchPending && !messageSearchError && !messageSearchHits.length}<p class="hint">Сообщений по этим условиям нет.</p>{/if}
        {#each messageSearchHits as hit, index (hit.id)}
          {@const chat = chatsById.get(hit.chatId)}
          {#if !archiveOpen || chat?.archived}
          {#if filterKind === 'media' && !contactSearch.trim() && (index === 0 || formatDateLabel(hit.createdAt) !== formatDateLabel(messageSearchHits[index - 1].createdAt))}
            <div class="date-divider media-results-date"><span>{formatDateLabel(hit.createdAt)}</span></div>
          {/if}
          <button type="button" class="global-search-result" onclick={() => openGlobalSearchHit(hit)}>
            {@render chatAvatar(chat)}
            <span class="contact-info">
              <span class="contact-info-top">
                <strong class="contact-name">{searchHitLabel(chat)}</strong>
                <span class="contact-time">{formatPreviewTime(hit.createdAt)}</span>
              </span>
              <span class="contact-preview">{hit.from ? hit.from + ' · ' : ''}{hit.text || 'Вложение'}</span>
            </span>
          </button>
          {/if}
        {/each}
      </div>
    {/if}
    <div class="contact-list">
      {#if isAndroidApp && !chatStore.chatsLoaded && !offline}
        {#if chatListError}
          <button class="ghost" type="button" onclick={() => {
            chatListError = false
            void chatStore.loadChats().catch(() => { chatListError = true })
          }}>Повторить загрузку чатов</button>
        {:else}<ChatLoadingSkeleton />{/if}
      {/if}
      {#if offline && sidebarRows.length === 0}<p class="hint chat-offline-status">Здесь пока нет сохранённых чатов</p>{/if}
      {#each sidebarRows as { chat, latest, unread, markedUnread } (chat.id)}
        {@const isPinned = sidebarPinOrder(chat) != null}
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
        <div class="contact-row" class:drag-over={dragOverPinnedId === chat.id}
          style:transform={swipedChat?.id === chat.id ? `translateX(${swipedChat.offset}px)` : undefined}
          data-context-chat={chat.id} data-sidebar-pinned={isPinned ? '' : undefined}
          aria-pressed={selectedChatIds.size ? selectedChatIds.has(chat.id) : undefined}
          aria-current={chatStore.activeChatId === chat.id ? 'page' : undefined}
          role="button" tabindex="0" draggable={isPinned}
          onclick={(event) => activateChatRow(event, chatHref(chat))}
          onkeydown={(event) => activateChatRow(event, chatHref(chat))}
          ondragstart={(event) => { if (isPinned) onPinnedDragStart(event, chat.id) }}
          ondragover={(event) => { if (isPinned) onPinnedDragOver(event, chat.id) }}
          ondrop={(event) => { if (isPinned) onPinnedDrop(event, chat.id) }}
          ondragend={onPinnedDragEnd}>
          <span data-chat-avatar>{@render chatAvatar(chat)}</span>
          <div class="contact-info">
            <div class="contact-info-top">
              <span class="contact-name">{sidebarChatTitle(chat)}</span>
              {#if chat.type === 'direct_secret'}<Icon name="lock" size={13} />{/if}
              {#if chat.peer?.isBot}<span class="bot-badge">БОТ</span>{/if}
              {#if latest.lastMessage}<span class="contact-time">{formatPreviewTime(latest.lastMessage.createdAt)}</span>{/if}
            </div>
            {#if chatStore.lastMessagePreview[latest.id]}<span class="contact-preview">{chatStore.lastMessagePreview[latest.id]}</span>{/if}
          </div>
          {#if unread > 0}<span class="badge success">{unread}</span>
          {:else if markedUnread}<span class="chat-unread-dot" role="img" aria-label="Непрочитанный чат"></span>{/if}
          {#if isPinned}
            <span class="sidebar-pin-icon" role="img" aria-label="Закреплён" title="Закреплён"
              onpointerdown={(event) => startTouchPinDrag(event, chat.id)}
              onpointermove={(event) => { if (event.pointerType === 'touch' && dragPinnedId === chat.id) dragOverPinnedId = touchPinTarget(event) }}
              onpointerup={(event) => {
                if (event.pointerType === 'touch' && dragPinnedId === chat.id) {
                  const target = touchPinTarget(event)
                  suppressChatClick = target !== undefined && target !== chat.id
                  void dropPinned(target)
                }
              }}
              onpointercancel={onPinnedDragEnd}>
              <Icon name="pushpin" size={15} />
            </span>
          {/if}
        </div>
      {/each}
      {#if showSavedPlaceholder}
        <button type="button" class="contact-row" onclick={() => navigateChat('#/chat/saved')}>
          <span class="conference-icon saved-icon"><Icon name="bookmark" size={18} /></span>
          <span class="contact-name">Избранное</span>
        </button>
      {/if}
    </div>
    </div>
    {/if}
  </div>

  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="resize-handle" onpointerdown={onSidebarResizeStart} role="separator" aria-orientation="vertical" aria-label="Изменить ширину списка чатов"></div>

  <div class="chat-main">
    {#if !username && !saved && groupChatId == null && !conferenceRoomCode}
      <div class="chat-empty-state">
        <Icon name="chat" size={40} />
        <p class="hint">Выберите чат слева, чтобы начать переписку.</p>
      </div>
    {:else if !contact && groupChatId == null && !conferenceRoomCode}
      <div class="chat-empty-state">
        <div class="empty-app-menu">{@render mobileAppMenu()}</div>
        <button class="icon-btn ghost chat-main-back" onclick={() => navigateChat('#/chat')} aria-label="К списку">
          <Icon name="arrow-left" size={18} />
        </button>
        {#if isAndroidApp && historyLoading}<ChatLoadingSkeleton thread />
        {:else}<p class="hint">{offline ? 'Этот чат ещё не сохранён на устройстве' : 'Пользователь не найден.'}</p>{/if}
      </div>
    {:else if !contact}
      <div class="chat-empty-state">
        <div class="empty-app-menu">{@render mobileAppMenu()}</div>
        {#if isAndroidApp && historyLoading}<ChatLoadingSkeleton thread />
        {:else}<p class="hint">{offline ? 'Этот чат ещё не сохранён на устройстве' : 'Загрузка…'}</p>{/if}
      </div>
    {:else if activeChatRecord?.topicsEnabled && !selectedTopic}
      <div class="thread">
        <div class="row thread-header topic-header">
          {@render mobileAppMenu()}
          <button type="button" class="icon-btn ghost chat-thread-back" onclick={() => navigateChat('#/chat')} aria-label="К списку">
            <Icon name="arrow-left" size={18} />
          </button>
          <div class="thread-header-text">
            <strong>{activeChatRecord.title}</strong>
            <span class="hint">Темы</span>
          </div>
          {#if canManageTopics}
            <button type="button" class="primary" onclick={() => openTopicEditor()}>Новая тема</button>
          {/if}
        </div>
        <div class="topic-list">
          {#if topicIdInRoute}<p class="error">Тема недоступна</p>{/if}
          {#each groupTopics as topic (topic.id)}
            <div class="row topic-row">
              <button class="ghost topic-open" type="button" onclick={() => navigateChat(topicHref(activeChatRecord!.id, topic.id))}>
                <Icon name={topic.closed ? 'lock' : 'chat'} size={18} />
                <span class="topic-description">
                  <strong>{topic.title}</strong>
                  {#if topic.preview}<span class="contact-preview">{topic.preview}</span>{/if}
                </span>
                {#if topic.unreadCount}<span class="badge success">{topic.unreadCount}</span>{/if}
              </button>
              {#if canManageTopics}
                <button class="icon-btn ghost" type="button" onclick={() => openTopicEditor(topic)} aria-label={`Изменить тему ${topic.title}`}>
                  <Icon name="pencil" size={16} />
                </button>
              {/if}
            </div>
          {/each}
        </div>
      </div>
    {:else}
      <div class="thread">
        {#if selectMode}
          <div class="row thread-header select-toolbar">
          {@render mobileAppMenu()}
            <button class="icon-btn ghost" onclick={exitSelectMode} aria-label="Отменить выделение">
              <Icon name="x" size={18} />
            </button>
            <span class="select-count">Выбрано: {selectedIds.size}</span>
            <button class="icon-btn ghost" onclick={bulkForward} aria-label="Переслать выбранные" title="Переслать">
              <Icon name="send" size={16} />
            </button>
            <button class="icon-btn ghost danger" onclick={bulkDelete} aria-label="Удалить выбранные" title="Удалить">
              <Icon name="trash" size={16} />
            </button>
          </div>
        {:else}
        <div class="row thread-header">
          {@render mobileAppMenu()}
          <button class="icon-btn ghost chat-thread-back" onclick={() => navigateChat(selectedTopic && groupChatId ? topicHref(groupChatId) : '#/chat')} aria-label={selectedTopic ? 'К темам' : 'К списку'}>
            <Icon name="arrow-left" size={18} />
          </button>
      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div class="thread-header-identity" onclick={() => { if (!isGroupLike) profileModalOpen = true }}>
        {#if isGroupLike}
          <span class="conference-icon"><Icon name={isServiceChat ? 'bell' : isChannelChat ? 'megaphone' : 'users'} size={18} /></span>
        {:else if saved}
          <!-- J16: this fell through to the plain Avatar branch below,
               which has no idea "Избранное" is special -- it just ran the
               initials fallback on the display name "Избранное" and showed
               an olive circle with "И", while the sidebar row for the same
               chat (line ~2940) uses the bookmark .conference-icon. Same
               icon here now, so the header matches the row you clicked. -->
          <span class="conference-icon saved-icon"><Icon name="bookmark" size={18} /></span>
        {:else}
          <Avatar username={contact?.username ?? ''} displayName={contact ? contactDisplayName(contact) : ''} src={contact ? contactAvatarUrl(contact) || undefined : undefined} />
        {/if}
        <div class="thread-header-text">
          <span class="contact-name-row">
            <span class="contact-name">{selectedTopic?.title ?? (saved ? 'Избранное' : isGroupLike ? contact.displayName : contactDisplayName(contact))}</span>
            {#if !saved && !isGroupLike && contact.isBot}<span class="bot-badge">БОТ</span>{/if}
            {#if currentChatAutoDelete() > 0}
              <span
                class="auto-delete-flame"
                title={`Автоудаление: ${customAutoDeleteActive ? formatCustomAutoDelete(currentChatAutoDelete()) : autoDeleteOptions.find((o) => o.seconds === currentChatAutoDelete())?.label}`}
              >
                <Icon name="flame" size={15} />
              </span>
            {/if}
          </span>
          {#if chatType === 'direct_secret'}
            <span class="presence-status secret-status">
              <Icon name="lock" size={12} /> Секретный чат{showPeerPresence ? ' · в сети' : ''}
            </span>
          {:else if showPeerPresence}
            <span class="presence-status">в сети</span>
          {/if}
        </div>
      </div>
      {#if !saved && !isGroupLike}
      <button
        class="icon-btn ghost header-action-desktop {chatType === 'direct_secret' ? 'primary' : ''}"
        onclick={toggleChatType}
        aria-label={chatType === 'direct_secret' ? 'Обычный чат' : 'Секретный чат'}
        title={chatType === 'direct_secret'
          ? 'Секретный чат: сквозное шифрование'
          : 'Обычный чат: история доступна с любого устройства'}
      >
        <Icon name="shield" size={16} />
      </button>
      <button class="icon-btn primary" disabled={contactBlocked} onclick={callPeer} aria-label="Позвонить" title="Личный звонок">
        <Icon name="phone" size={16} />
      </button>
      <button class="icon-btn ghost header-action-desktop" disabled={contactBlocked} onclick={inviteToConference} aria-label="Пригласить в конференцию" title="Отправить ссылку на конференцию">
        <Icon name="users" size={16} />
      </button>
      {/if}
      {#if isGroupLike && !conferenceRoomCode && !isServiceChat}
        <div class="dropdown members-menu" bind:this={membersRoot}>
          <button class="icon-btn ghost" type="button" onclick={toggleMembers} aria-label={isChannelChat ? 'Подписчики' : 'Участники группы'}>
            <Icon name="users" size={16} />
          </button>
          {#if membersOpen}
            <div class="dropdown-menu up members-dropdown">
              {#if membersLoading}
                <p class="hint members-hint">Загрузка…</p>
              {:else}
                {#if isOwner}
                  {#if renamingGroup}
                    <form class="member-add" onsubmit={confirmRenameGroup}>
                      <input type="text" bind:value={renameGroupValue} placeholder={isChannelChat ? 'Название канала…' : 'Название группы…'} />
                      <button class="icon-btn ghost" type="submit" aria-label="Сохранить">
                        <Icon name="check" size={14} />
                      </button>
                    </form>
                  {:else}
                    <button type="button" class="rename-btn" onclick={startRenameGroup}>
                      <Icon name="pencil" size={14} />
                      Переименовать
                    </button>
                  {/if}
                {/if}
                {#each groupMembers as m (m.username)}
                  <div class="member-row">
                    <span class="member-name">
                      {m.displayName}{m.role === 'owner' ? ' (владелец)' : m.role === 'admin' ? ' (админ)' : ''}
                    </span>
                    {#if isChannelChat && isOwner && m.role !== 'owner'}
                      <button
                        type="button"
                        class="icon-btn ghost"
                        disabled={groupRoleBusy === m.username}
                        onclick={() => setGroupMemberRole(m.username, m.role === 'admin' ? 'member' : 'admin')}
                        aria-label={m.role === 'admin' ? 'Убрать права администратора' : 'Сделать администратором'}
                        title={m.role === 'admin' ? 'Убрать права администратора' : 'Сделать администратором'}
                      >
                        <Icon name="shield" size={12} />
                      </button>
                    {/if}
                    {#if m.username !== authStore.user?.username}
                      <button type="button" class="icon-btn ghost" onclick={() => removeGroupMember(m.username)} aria-label={isChannelChat ? 'Убрать подписчика' : 'Убрать из группы'}>
                        <Icon name="x" size={12} />
                      </button>
                    {/if}
                  </div>
                {/each}
                {#if isOwner || !isChannelChat}
                  <form class="member-add" onsubmit={addGroupMember}>
                    <input type="text" bind:value={addGroupMemberUsername} placeholder="Добавить по логину…" />
                    <button class="icon-btn ghost" type="submit" aria-label="Добавить">
                      <Icon name="plus" size={14} />
                    </button>
                  </form>
                {/if}
                {#if groupMemberError}<p class="error members-hint">{groupMemberError}</p>{/if}
                <button type="button" class="danger" onclick={leaveGroupChat}>
                  <Icon name="logout" size={14} />
                  {isChannelChat ? 'Отписаться' : 'Покинуть группу'}
                </button>
                {#if isOwner}
                  <button type="button" class="danger" onclick={deleteGroupChat}>
                    <Icon name="trash" size={14} />
                    {isChannelChat ? 'Удалить канал' : 'Удалить группу'}
                  </button>
                {/if}
              {/if}
            </div>
          {/if}
        </div>
      {/if}
      <button class="icon-btn ghost" onclick={openThreadSearch} aria-label="Поиск по чату" title="Поиск по чату">
        <Icon name="search" size={16} />
      </button>
      <div class="dropdown chat-menu" bind:this={chatMenuRoot}>
        <button class="icon-btn ghost" type="button" onclick={() => (chatMenuOpen = !chatMenuOpen)} aria-label="Настройки чата">
          <Icon name="more" size={16} />
        </button>
        {#if chatMenuOpen}
          <div class="dropdown-menu up chat-settings-menu">
            {#if !saved && !isGroupLike}
              <!-- J: on mobile these two duplicate the header's own
                   shield-toggle/conference-invite buttons (hidden there at
                   this width, see .header-action-desktop) so they're not
                   permanently-visible icons crowding a narrow header -- the
                   phone-call button stays in the header on every width. -->
              <button type="button" class="mobile-menu-only" onclick={() => { chatMenuOpen = false; toggleChatType() }}>
                <Icon name="shield" size={16} />
                {chatType === 'direct_secret' ? 'Обычный чат' : 'Секретный чат'}
              </button>
              <button
                type="button"
                class="mobile-menu-only"
                disabled={contactBlocked}
                onclick={() => { chatMenuOpen = false; void inviteToConference() }}
              >
                <Icon name="users" size={16} />
                Пригласить в конференцию
              </button>
            {/if}
            {#if canManageTopics && !activeChatRecord?.topicsEnabled}
              <button type="button" disabled={topicBusy} onclick={() => void updateTopics({ enable: true })}>
                <Icon name="chat" size={16} /> Включить темы
              </button>
            {/if}
            {#if activeChatRecord}
              {@const chat = activeChatRecord}
              <button type="button" onclick={() => { chatMenuOpen = false; void runChatContextAction(chat, 'pin') }}>
                <Icon name="pushpin" size={16} />
                {sidebarPinOrder(chat) != null ? 'Открепить чат' : 'Закрепить чат'}
              </button>
              {#if chat.type !== 'saved'}
                <button type="button" onclick={() => { chatMenuOpen = false; void runChatContextAction(chat, 'archive') }}>
                  <Icon name="archive" size={16} />
                  {chat.archived ? 'Вернуть из архива' : 'В архив'}
                </button>
              {/if}
            {/if}
            {#if activeChatRecord && canChangeSharedHistory(activeChatRecord)}
            <label class="auto-delete-row">
              <span>Автоудаление сообщений</span>
              <select value={customAutoDeleteActive ? AUTO_DELETE_CUSTOM : currentChatAutoDelete()} onchange={onAutoDeleteChange}>
                {#each autoDeleteOptions as opt (opt.seconds)}
                  <option value={opt.seconds}>{opt.label}</option>
                {/each}
                <option value={AUTO_DELETE_CUSTOM}>
                  {customAutoDeleteActive ? formatCustomAutoDelete(currentChatAutoDelete()) : 'Свой вариант…'}
                </option>
              </select>
            </label>
            {#if customAutoDeleteOpen}
              <div class="custom-auto-delete">
                <div class="row custom-auto-delete-fields">
                  <label>Дни <input type="number" min="0" bind:value={customDays} /></label>
                  <label>Часы <input type="number" min="0" max="23" bind:value={customHours} /></label>
                  <label>Мин <input type="number" min="0" max="59" bind:value={customMinutes} /></label>
                  <label>Сек <input type="number" min="0" max="59" bind:value={customSeconds} /></label>
                </div>
                <button type="button" class="primary" onclick={applyCustomAutoDelete}>Применить</button>
              </div>
            {/if}
            {/if}
            <button
              type="button"
              onclick={() => {
                chatMenuOpen = false
                backgroundModalOpen = true
              }}
            >
              <Icon name="image" size={16} />
              Изменить фон чата
            </button>
            {#if chatStore.activeChatId != null}
              <button type="button" onclick={() => openMediaCalendar(chatStore.activeChatId!)}><Icon name="grid" size={15} /> Календарь медиа</button>
              {/if}
              <button type="button" onclick={exportChat}>
              <Icon name="download" size={16} />
              Экспортировать чат
            </button>
            {#if activeChatRecord && canChangeSharedHistory(activeChatRecord)}
            <button
              type="button"
              onclick={() => {
                chatMenuOpen = false
                askConfirm('clear-chat', {
                  title: 'Очистить историю?',
                  body: 'Все сообщения и вложения в этом чате будут удалены у обеих сторон. Это действие нельзя отменить.',
                })
              }}
            >
              <Icon name="x" size={16} />
              Очистить историю
            </button>
            <button
              type="button"
              class="danger"
              onclick={() => {
                chatMenuOpen = false
                askConfirm('delete-chat', {
                  title: 'Удалить чат?',
                  body: 'Чат и вся переписка будут удалены у обеих сторон. Это действие нельзя отменить.',
                })
              }}
            >
              <Icon name="x" size={16} />
              Удалить чат
            </button>
            {/if}
            {#if contactBlocked}
              <button
                type="button"
                onclick={() => {
                  chatMenuOpen = false
                  void chatStore.unblockUser(contact.username)
                }}
              >
                <Icon name="check" size={16} />
                Разблокировать
              </button>
            {:else}
              <button
                type="button"
                class="danger"
                onclick={() => {
                  chatMenuOpen = false
                  void chatStore.blockUser(contact.username)
                }}
              >
                <Icon name="x" size={16} />
                Заблокировать
              </button>
            {/if}
          </div>
        {/if}
      </div>
    </div>
        {#if !saved && !isGroupLike && contact && !isContact && !addContactBannerDismissed.has(contact.username)}
          <div class="row add-contact-banner">
            <span>Добавить {contactDisplayName(contact)} в контакты?</span>
            <button type="button" class="ghost" onclick={() => contact && chatStore.addContact(contact.username)}>Добавить</button>
            <button
              type="button"
              class="icon-btn ghost"
              onclick={() => contact && (addContactBannerDismissed = new Set([...addContactBannerDismissed, contact.username]))}
              aria-label="Скрыть"
            >
              <Icon name="x" size={14} />
            </button>
          </div>
        {/if}
        {/if}

    {#if threadSearchOpen && threadSearchQuery.trim()}
      <div class="row thread-search-bar">
        <Icon name="search" size={14} />
        <span class="thread-search-count">
          {threadSearchMatches.length > 0 ? `${threadSearchIndex + 1}/${threadSearchMatches.length}` : '0'}
        </span>
        <button type="button" class="icon-btn ghost thread-search-prev" onclick={() => jumpToSearchMatch(-1)} disabled={threadSearchMatches.length === 0} aria-label="Предыдущее совпадение">
          <Icon name="chevron-down" size={14} />
        </button>
        <button type="button" class="icon-btn ghost" onclick={() => jumpToSearchMatch(1)} disabled={threadSearchMatches.length === 0} aria-label="Следующее совпадение">
          <Icon name="chevron-down" size={14} />
        </button>
        <button type="button" class="icon-btn ghost" onclick={closeThreadSearch} aria-label="Закрыть поиск">
          <Icon name="x" size={14} />
        </button>
      </div>
    {/if}

    {#if (chatStore.pinnedByChat[chatStore.activeChatId ?? -1] ?? []).length > 0}
      {@const pinned = chatStore.pinnedByChat[chatStore.activeChatId ?? -1] ?? []}
      {@const message = pinned[pinnedIndex % pinned.length]}
      {@const circle = pinnedVideoCircle(message)}
      <div class="pinned-bar">
        <button type="button" class="pinned-bar-jump" onclick={cyclePinned}>
          {#if circle}<VideoThumbnail chatId={chatStore.activeChatId ?? -1} file={circle} />{/if}
          <span class="pinned-bar-description">
            <span class="pinned-bar-title">Закреплённое сообщение</span>
            <span class="pinned-bar-text">{pinnedSummary(message)}</span>
          </span>
        </button>
        {#if pinned.length > 1}<span class="pinned-bar-count">{(pinnedIndex % pinned.length) + 1}/{pinned.length}</span>{/if}
        {#if pinned.length > 1}
          <button
            type="button"
            class="icon-btn ghost pinned-bar-list-btn"
            onclick={(e) => {
              e.stopPropagation()
              threadSearchOpen = false
              pinnedListOpen = true
            }}
            aria-label="Все закреплённые сообщения"
            title="Все закреплённые сообщения"
          >
            <Icon name="grid" size={13} />
          </button>
        {/if}
      </div>
    {/if}

    {#if resultReturnPosition !== undefined && openingOlderResult}
      <button type="button" class="ghost" onclick={goBackToSearch}>К результатам поиска</button>
    {/if}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex (Scrollable region is the entry point for arrow navigation.) -->
    <div
      class="messages chat-bg-{currentChatBackground}"
      style={currentChatBackground === 'custom' && currentCustomImage ? `background-image: url(${currentCustomImage})` : undefined}
      bind:this={listEl}
      onscroll={rememberReadingPosition}
      role="region"
      aria-label="Сообщения"
      tabindex="0"
    >
      {#if isAndroidApp && messages.length === 0}
        {#if historyLoading && !offline}<ChatLoadingSkeleton thread />
        {:else if offline}<p class="hint chat-offline-status">Нет сохранённых сообщений в этом чате</p>{/if}
      {/if}
      {#if chatType === 'direct_secret' && !contact?.publicKey}
        <p class="hint">
          У {contact.displayName} ещё нет ключа шифрования -- сообщения появятся, как только они хотя бы раз откроют
          приложение.
        </p>
      {/if}
      {#each timeline as item (item.kind === 'date' ? 'date-' + item.label : item.kind === 'unread' ? 'unread' : item.kind === 'system' ? item.message.id : item.group.messages[0].id)}
        {#if item.kind === 'date'}
          <div class="date-divider"><span>{item.label}</span></div>
        {:else if item.kind === 'unread'}
          <div class="unread-divider date-divider"><span>Непрочитанные сообщения</span></div>
        {:else if item.kind === 'system'}
          <div
            id={`msg-${item.message.id}`}
            class="system-message"
            class:service-notice={isServiceChat}
            class:jump-highlight={highlightedMessageId === item.message.id}
          >
            <span>
              {#if item.message.phoneCall}
                <Icon name="phone" size={13} />
                {phoneCallLabel(item.message.phoneCall, item.message.from === authStore.user?.username)}
              {:else if item.message.otpExpiresAt != null && item.message.otpExpiresAt <= otpClock}
                Срок действия кода входа истёк
              {:else}
                {item.message.text}
              {/if}
            </span>
          </div>
        {:else}
          <div class="message-group" class:own={item.group.own}>
            {#if !item.group.own}
              <Avatar username={contact?.username ?? ''} displayName={contact?.displayName ?? ''} src={contact?.avatar || undefined} />
            {/if}
            <div class="bubbles">
              {#each item.group.messages as m, mi (m.id)}
                <!-- svelte-ignore a11y_no_static_element_interactions -->
                <!-- svelte-ignore a11y_click_events_have_key_events -->
                <div
                  class="message-row"
                  tabindex="-1"
                  data-message-id={m.id}
                  class:own={item.group.own}
                  class:swiping={swipeActiveId === m.id}
                  class:selectable={selectMode}
                  style={swipeActiveId === m.id ? `transform: translateX(${swipeOffset}px)` : undefined}
                  onpointerdown={(e) => onSwipeStart(e, m)}
                  onpointermove={onSwipeMove}
                  onpointerup={onSwipeEnd}
                  onpointercancel={onSwipeEnd}
                  onclick={() => {
                    if (selectMode) toggleSelect(m.id)
                  }}
                  oncontextmenu={(e) => onMessageContextMenu(e, m.id)}
                >
                  {#if selectMode}
                    <input
                      type="checkbox"
                      class="message-select-checkbox"
                      checked={selectedIds.has(m.id)}
                      onclick={(e) => e.stopPropagation()}
                      onchange={() => toggleSelect(m.id)}
                    />
                  {/if}
                  {#if item.group.own}
                    <div class="message-hover-actions" class:open={openMessageMenuId === m.id}>
                      <button
                        type="button"
                        class="icon-btn ghost message-more"
                        onclick={(e) => toggleMessageMenu(e, m.id)}
                        aria-label="Действия с сообщением"
                      >
                        <Icon name="more" size={14} />
                      </button>
                      {#if openMessageMenuId === m.id}
                        <div class="dropdown-menu message-menu" use:autoFlipMenu>
                          <div class="quick-reactions">
                            {#each QUICK_REACTIONS as emoji (emoji)}
                              <button
                                type="button"
                                class="quick-reaction-btn"
                                class:active={selfReactedWith(m, emoji)}
                                onclick={() => pickReaction(m, emoji)}
                              >{emoji}</button>
                            {/each}
                          </div>
                          {#if !m.viewOnce && (m.text || m.caption)}
                            <button type="button" onclick={() => copyMessageText(m)}>
                              <Icon name="copy" size={15} />
                              Скопировать текст
                            </button>
                          {/if}
                          <button type="button" onclick={() => startReply(m)}>
                            <Icon name="send" size={15} />
                            Ответить
                          </button>
                          {#if isEditableMessage(m)}
                            <button type="button" onclick={() => startEdit(m)}>
                              <Icon name="pencil" size={15} />
                              Изменить
                            </button>
                          {/if}
                          {@render gifMessageActions(m)}
                          {#if !m.viewOnce}
                          <button type="button" onclick={() => openForwardModal(m)}>
                            <Icon name="send" size={15} />
                            Переслать
                          </button>
                          {/if}
                          <button type="button" onclick={() => togglePin(m)}>
                            <Icon name="bookmark" size={15} />
                            {isPinned(m) ? 'Открепить' : 'Закрепить'}
                          </button>
                          <button type="button" onclick={() => enterSelectMode(m.id)}>
                            <Icon name="check" size={15} />
                            Выделить
                          </button>
                          <button type="button" class="danger" onclick={() => deleteOwnMessage(m)}>
                            <Icon name="trash" size={15} />
                            Удалить
                          </button>
                        </div>
                      {/if}
                    </div>
                  {/if}
                  <!-- svelte-ignore a11y_no_static_element_interactions -->
                  <div
                    id={`msg-${m.id}`}
                    class="message"
                    class:tail={mi === item.group.messages.length - 1}
                    class:search-hit={threadSearchOpen && threadSearchMatches[threadSearchIndex]?.id === m.id}
                    class:jump-highlight={highlightedMessageId === m.id}
                    class:emoji-bubble-1={bubbleEmojiCount(m) === 1}
                    class:emoji-bubble-few={bubbleEmojiCount(m) >= 2 && bubbleEmojiCount(m) <= 3}
                    class:bare-bubble={isBareVideoCircle(m)}
                    ondblclick={() => onMessageDblClick(m)}
                  >
                    {#if m.forwardedFrom}
                      <span class="forwarded-label"><Icon name="send" size={11} />Переслано от {m.forwardedFrom}</span>
                    {/if}
                    {#if findMessage(m.replyToId)}
                      {@const original = findMessage(m.replyToId)}
                      <!-- svelte-ignore a11y_click_events_have_key_events -->
                      <!-- svelte-ignore a11y_no_static_element_interactions -->
                      <div class="reply-quote" onclick={() => void showSearchMessage(m.replyToId!)}>
                        {#if replyThumbnailFile(original!)}
                          <!-- Decorative only -- AttachmentBubble is a full
                          interactive component (lightbox, video controls),
                          but nesting a click target inside .reply-quote
                          would fight with the quote's own "jump to
                          original" click, so pointer-events: none makes it
                          inert and the wrapper forwards the click. -->
                          <div class="reply-quote-thumb">
                            <AttachmentBubble chatId={chatStore.activeChatId ?? -1} file={replyThumbnailFile(original!)!} />
                          </div>
                        {/if}
                        <span class="reply-quote-body">
                          <span class="reply-quote-from">{original!.from}</span>
                          <span class="reply-quote-text">{m.replyQuote || replyPreviewText(original!)}</span>
                        </span>
                      </div>
                    {:else if m.replyToId}
                      <button type="button" class="reply-quote reply-quote-missing" onclick={() => void showSearchMessage(m.replyToId!)}>
                        {m.replyQuote || 'Перейти к исходному сообщению'}
                      </button>
                    {/if}
                    {#if m.sensitive && !vaultStore.unlocked}
                      <!-- svelte-ignore a11y_click_events_have_key_events -->
                      <!-- svelte-ignore a11y_no_static_element_interactions -->
                      <div class="sensitive-mask" onclick={requestVaultUnlock}>
                        <Icon name="lock" size={14} />
                        <span>Скрытое сообщение -- нажмите, чтобы показать</span>
                      </div>
                    {:else if m.avatarSuggestion}
                      {@const suggestion = m.avatarSuggestion}
                      <div class="avatar-suggestion-card">
                        <AttachmentBubble chatId={chatStore.activeChatId ?? -1} file={suggestion} />
                        {#if m.from !== authStore.user?.username}
                          <button
                            type="button"
                            class="primary avatar-suggestion-accept"
                            disabled={acceptingAvatarSuggestionId === m.id}
                            onclick={() => void acceptAvatarSuggestion(m)}
                          >
                            <Icon name="check" size={14} />
                            {acceptingAvatarSuggestionId === m.id ? 'Установка…' : 'Установить как аватарку'}
                          </button>
                        {:else}
                          <span class="hint avatar-suggestion-sent-hint">Предложено как аватарка</span>
                        {/if}
                      </div>
                    {:else if isLockedViewOnce(m)}
                      <button type="button" class="view-once-lock" disabled={viewUnavailable(m) || openingViews.has(m.id)} onclick={() => openViewOnce(m)}>
                        <Icon name="flame" size={20} />
                        <span>{viewOnceHint(m)}</span>
                      </button>
                    {:else if m.files}
                      {@const mediaFiles = m.files.filter((f) => f.mimeType.startsWith('image/') || f.mimeType.startsWith('video/') || f.mimeType.startsWith('audio/'))}
                      {@const otherFiles = m.files.filter((f) => !mediaFiles.includes(f))}
                      {#if m.viewOnce}
                        <div class="view-once-badge" title={viewOnceHint(m)}>
                          <Icon name="flame" size={12} />
                          {viewOnceCountdown(m) ?? viewOnceHint(m)}
                          {#if isViewOpen(m)}
                            <button type="button" class="ghost" onclick={() => delete openViews[m.id]}>Закрыть просмотр</button>
                          {/if}
                        </div>
                      {/if}
                      {#if mediaFiles.length > 0}
                        {@const mediaRevealed = !m.spoiler || revealedSpoilerMessageIds.has(m.id)}
                        <div class="album-spoiler-wrap">
                          <div class="album-grid" class:single={mediaFiles.length === 1}
                            class:obscured-content={!mediaRevealed} inert={!mediaRevealed}>
                            {#each mediaFiles as f (f.attachmentId)}
                              <AttachmentBubble chatId={chatStore.activeChatId ?? -1} file={f} onSendDrawing={sendDrawingFrom(m)} />
                            {/each}
                          </div>
                          {#if !mediaRevealed}
                            <button type="button" class="spoiler-media-hint" onclick={() => revealSpoilerMedia(m)}>
                              <Icon name="eye-off" size={20} />
                              <span>Показать спойлер</span>
                            </button>
                          {/if}
                        </div>
                      {/if}
                      {#each otherFiles as f (f.attachmentId)}
                        <AttachmentBubble chatId={chatStore.activeChatId ?? -1} file={f} />
                      {/each}
                      {#if m.caption}
                        {@const emojiCount = emojiOnlyCount(m.caption)}
                        {@const captionRevealed = revealedSpoilerMessageIds.has(m.id)}
                        <span
                          class="message-text"
                          class:emoji-1={emojiCount === 1}
                          class:emoji-few={emojiCount >= 2 && emojiCount <= 3}
                          onclick={(e) => onMessageTextClick(e, m)}
                        >
                          {@html isActiveSearchHit(m)
                            ? highlightSearchTerm(renderMarkdown(m.caption, captionRevealed), threadSearchQuery)
                            : renderMarkdown(m.caption, captionRevealed)}
                        </span>
                      {/if}
                    {:else if m.poll}
                      {@const poll = m.poll}
                      {@const total = pollTotalVotes(m)}
                      <div class="poll-card">
                        <div class="poll-question">
                          <Icon name="poll" size={14} />
                          {poll.question}
                        </div>
                        {#each poll.options as opt, i (i)}
                          {@const result = pollResult(m, i)}
                          {@const count = result?.count ?? result?.usernames.length ?? 0}
                          {@const pct = total > 0 ? Math.round(count / total * 100) : 0}
                          <div class="interactive-option">
                            <button type="button" class="poll-option" class:voted={result?.self ?? result?.usernames.includes(authStore.user?.username ?? '')}
                              disabled={m.interaction?.canAct === false} onclick={() => pickPollOption(m, i)}>
                              <span class="poll-option-fill" style="width: {pct}%"></span>
                              <span class="poll-option-label">{opt}</span>
                              <span class="poll-option-pct">{pct}%</span>
                            </button>
                            {#if !poll.anonymous && result?.people?.length}
                              <PeopleAvatars people={result.people} label={`Кто голосовал за «${opt}»`} />
                            {/if}
                          </div>
                        {/each}
                        <span class="poll-meta">{poll.anonymous ? 'Анонимный опрос · ' : ''}{poll.multiple ? 'Несколько вариантов' : 'Один вариант'} · {total} {total === 1 ? 'голос' : 'голосов'}</span>
                      </div>
                    {:else if m.checklist}
                      {@const checklist = m.checklist}
                      <div class="poll-card">
                        <div class="poll-question">
                          <Icon name="checklist" size={14} />
                          {checklist.title}
                        </div>
                        {#each checklist.items as item, i (i)}
                          {@const state = checklist.state.find(entry => entry.itemIndex === i)}
                          <div class="interactive-option">
                            <button type="button" class="checklist-item" class:checked={!!state} aria-pressed={!!state}
                              disabled={m.interaction?.canAct === false} onclick={() => pickChecklistItem(m, i)}>
                              <span class="checklist-box">{#if state}<Icon name="check" size={12} />{/if}</span>
                              <span class="checklist-label">{item}</span>
                            </button>
                            {#if state}
                              <PeopleAvatars people={[state.person ?? { name: state.checkedBy, username: state.checkedBy }]} label={`Кто отметил «${item}»`} />
                            {/if}
                          </div>
                        {/each}
                        {#if m.interaction?.allowAdd && !m.interaction.forwarded && m.from !== authStore.user?.username && checklist.items.length < 30}
                          <button type="button" class="ghost checklist-add" onclick={() => openChecklistAppend(m)}>
                            <Icon name="plus" size={16} /> Добавить пункт
                          </button>
                        {/if}
                      </div>
                    {:else if m.location}
                      {@const loc = m.location}
                      {@const liveActive = loc.live && (loc.expiresAt == null ? loc.managed : loc.expiresAt > viewOnceNow)}
                      {@const canStopLive = loc.managed && liveGeo.active.some(share => share.messageId === m.id)}
                      <button
                        type="button"
                        class="location-card"
                        onclick={() => openLocationView(m.id)}
                      >
                        <div class="location-thumb">
                          <MapView lat={loc.lat} lng={loc.lng} zoom={14} />
                        </div>
                        <div class="location-info">
                          <span class="location-title">
                            {#if loc.live}
                              {liveActive ? (loc.expiresAt ? `Геопозиция · ещё ${formatLiveLocationRemaining(loc.expiresAt)}` : 'Геопозиция · без срока') : 'Трансляция геопозиции завершена'}
                            {:else}
                              {loc.label || 'Локация'}
                            {/if}
                          </span>
                          <span class="location-coords">{loc.lat.toFixed(5)}, {loc.lng.toFixed(5)}</span>
                        </div>
                      </button>
                      {#if canStopLive && item.group.own && chatStore.activeChatId != null}
                        <button type="button" class="ghost location-stop-live" onclick={() => void stopLiveLocationShare(chatStore.activeChatId!, m.id)}>
                          <Icon name="x" size={13} />
                          Остановить трансляцию
                        </button>
                      {/if}
                    {:else if m.text.startsWith(callLinkPrefix)}
                      <a class="call-link" href={`#/r/${m.text.slice(callLinkPrefix.length)}`}>
                        <Icon name="phone" size={14} />
                        Присоединиться к звонку
                      </a>
                    {:else}
                      {@const emojiCount = emojiOnlyCount(m.text)}
                      {@const textRevealed = revealedSpoilerMessageIds.has(m.id)}
                      {@const emojiAnimation = emojiCount === 1 ? animatedEmojiUrl(m.text.trim()) : undefined}
                      {#if m.viewOnce}
                        <div class="view-once-badge" title={viewOnceHint(m)}>
                          <Icon name="flame" size={12} />
                          {viewOnceCountdown(m) ?? viewOnceHint(m)}
                          {#if isViewOpen(m)}
                            <button type="button" class="ghost" onclick={() => delete openViews[m.id]}>Закрыть просмотр</button>
                          {/if}
                        </div>
                      {/if}
                      <span
                        class="message-text"
                        class:emoji-1={emojiCount === 1}
                        class:emoji-few={emojiCount >= 2 && emojiCount <= 3}
                        onclick={(e) => onMessageTextClick(e, m)}
                      >
                        {#if emojiAnimation}
                          <picture class="animated-chat-emoji">
                            <source srcset={emojiAnimation} media="(prefers-reduced-motion: no-preference)" />
                            <img src={emojiAnimation} alt={m.text} loading="lazy" width="58" height="58" />
                          </picture>
                          <span class="static-chat-emoji">{m.text}</span>
                        {:else}
                          {@html isActiveSearchHit(m)
                            ? highlightSearchTerm(renderMarkdown(m.text, textRevealed), threadSearchQuery)
                            : renderMarkdown(m.text, textRevealed)}
                        {/if}
                      </span>
                    {/if}
                    <span class="message-time">
                      {#if m.editedAt}<span class="edited-label">изменено</span>{/if}
                      {formatTime(m.createdAt)}
                    </span>
                  </div>
                  {#if m.reactions && m.reactions.length > 0}
                    <div class="reaction-pills" class:own={item.group.own}>
                      {#each m.reactions as r (r.emoji)}
                        <button
                          type="button"
                          class="reaction-pill"
                          class:active={selfReactedWith(m, r.emoji)}
                          title={r.usernames.join(', ')}
                          onclick={() => pickReaction(m, r.emoji)}
                        >
                          {r.emoji} {r.usernames.length}
                        </button>
                      {/each}
                    </div>
                  {/if}
                  {#if !item.group.own}
                    <div class="message-hover-actions" class:open={openMessageMenuId === m.id}>
                      <button
                        type="button"
                        class="icon-btn ghost message-more"
                        onclick={(e) => toggleMessageMenu(e, m.id)}
                        aria-label="Действия с сообщением"
                      >
                        <Icon name="more" size={14} />
                      </button>
                      {#if openMessageMenuId === m.id}
                        <div class="dropdown-menu message-menu" use:autoFlipMenu>
                          <div class="quick-reactions">
                            {#each QUICK_REACTIONS as emoji (emoji)}
                              <button
                                type="button"
                                class="quick-reaction-btn"
                                class:active={selfReactedWith(m, emoji)}
                                onclick={() => pickReaction(m, emoji)}
                              >{emoji}</button>
                            {/each}
                          </div>
                          {#if !m.viewOnce && (m.text || m.caption)}
                            <button type="button" onclick={() => copyMessageText(m)}>
                              <Icon name="copy" size={15} />
                              Скопировать текст
                            </button>
                          {/if}
                          <button type="button" onclick={() => startReply(m)}>
                            <Icon name="send" size={15} />
                            Ответить
                          </button>
                          {@render gifMessageActions(m)}
                          {#if !m.viewOnce}
                          <button type="button" onclick={() => openForwardModal(m)}>
                            <Icon name="send" size={15} />
                            Переслать
                          </button>
                          {/if}
                          <button type="button" onclick={() => togglePin(m)}>
                            <Icon name="bookmark" size={15} />
                            {isPinned(m) ? 'Открепить' : 'Закрепить'}
                          </button>
                          <button type="button" onclick={() => enterSelectMode(m.id)}>
                            <Icon name="check" size={15} />
                            Выделить
                          </button>
                          <button type="button" class="danger" onclick={() => {
                            openMessageMenuId = undefined
                            askConfirm('delete-message', {
                              id: m.id, localOnly: true,
                              title: 'Удалить сообщение у себя?',
                              body: 'Сообщение будет скрыто на этом устройстве.',
                            })
                          }}>
                            <Icon name="x" size={15} />
                            Удалить у себя
                          </button>
                        </div>
                      {/if}
                    </div>
                  {/if}
                </div>
              {/each}
            </div>
          </div>
        {/if}
      {/each}
    </div>

    {#if openingOlderResult || olderReadingWindow || showLatest}
      <div class="latest-overlay">
        <button type="button" class="latest-button" onclick={goToLatest} aria-label="К последним сообщениям">
          <Icon name="chevron-down" size={18} />
          {#if newMessages}<span class="badge success">{newMessages}</span>{/if}
        </button>
      </div>
    {/if}
    {#if pendingLiveLocation}
      <div class="row secret-outbox">
        <span>Трансляция начнётся, когда собеседник появится в сети</span>
        <button type="button" class="icon-btn ghost" aria-label="Отменить ожидание трансляции"
          onclick={() => (pendingLiveLocation = undefined)}><Icon name="x" size={15} /></button>
      </div>
    {/if}
    {#if queuedSecretMessages.length}
      <div class="secret-outbox">
        {#each queuedSecretMessages as item (item.nonce)}
          <div class="row">
            <span>{item.error ?? 'Отправится, когда собеседник появится в сети'} · {new Date(item.createdAt).toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' })}</span>
            <button type="button" class="icon-btn ghost" aria-label="Отменить отложенную отправку"
              disabled={chatStore.isQueuedMessageSending(item.nonce)}
              onclick={() => chatStore.cancelQueuedSecretMessage(item.nonce)}>
              <Icon name="x" size={15} />
            </button>
          </div>
        {/each}
      </div>
    {/if}
    {#if sendError}<p class="error composer-error">{sendError}</p>{/if}
    {#if replyingTo}
      <div class="edit-bar reply-bar">
        <Icon name="send" size={14} />
        <span class="reply-bar-text">Ответ {replyingTo.from}: {replyQuote || replyPreviewText(replyingTo)}</span>
        <button type="button" class="icon-btn ghost" onclick={cancelReply} aria-label="Отменить ответ">
          <Icon name="x" size={14} />
        </button>
      </div>
    {/if}
    {#if editingMessageId != null}
      <div class="edit-bar">
        <Icon name="pencil" size={14} />
        <span>Редактирование сообщения</span>
        <button type="button" class="icon-btn ghost" onclick={cancelEdit} aria-label="Отменить редактирование">
          <Icon name="x" size={14} />
        </button>
      </div>
    {/if}
    {#if pendingFiles.length > 0}
      <div class="attach-tray" class:sending>
        {#each pendingFiles as p (p.id)}
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div
            class="attach-tray-item"
            class:drag-over={dragOverId === p.id}
            class:dragging={dragId === p.id}
            draggable={!sending}
            ondragstart={(e) => onTrayDragStart(e, p.id)}
            ondragover={(e) => onTrayDragOver(e, p.id)}
            ondrop={(e) => onTrayDrop(e, p.id)}
            ondragend={onTrayDragEnd}
          >
            {#if p.previewUrl}
              {#if p.mimeType.startsWith('video/')}
                <!-- svelte-ignore a11y_media_has_caption -->
                <video src={p.previewUrl} muted></video>
              {:else}
                <img src={p.previewUrl} alt={p.name} />
              {/if}
            {:else}
              <div class="attach-tray-generic">
                <Icon name="file" size={18} />
                <span>{p.name}</span>
              </div>
            {/if}
            {#if !sending && p.file && (p.mimeType.startsWith('image/') || p.mimeType.startsWith('video/'))}
              <button type="button" class="icon-btn ghost attach-tray-edit" onclick={() => (mediaEditorTargetId = p.id)} aria-label="Редактировать">
                <Icon name="pencil" size={12} />
              </button>
            {/if}
            {#if !sending}
              <button type="button" class="icon-btn ghost attach-tray-remove" onclick={() => removePending(p.id)} aria-label="Убрать">
                <Icon name="x" size={12} />
              </button>
            {/if}
          </div>
        {/each}
        {#if sending}<span class="spinner small attach-tray-spinner"></span>{/if}
      </div>
    {/if}
    {#if recordingDraft}
      <div class="record-draft row">
        {#if recordingDraftUrl && recordingDraft.kind === 'video-circle'}
          <div class="record-draft-preview">
            <!-- svelte-ignore a11y_media_has_caption -->
            <video bind:this={draftVideo} bind:paused={draftPaused} src={recordingDraftUrl} playsinline preload="auto"
              class:custom-contour={!!recordingDraft.contour} style:clip-path={contourClipPath(recordingDraft.contour)}></video>
            <button type="button" class="icon-btn" onclick={toggleDraftPlayback}
              aria-label={draftPaused ? 'Посмотреть видеосообщение' : 'Приостановить предпросмотр'}>
              <Icon name={draftPaused ? 'play' : 'pause'} size={18} />
            </button>
          </div>
        {:else}
          <Icon name={recordingDraft.kind === 'voice' ? 'mic' : 'camera'} size={16} />
        {/if}
        <span>{recordingDraft.kind === 'voice' ? 'Черновик голосового' : 'Черновик видеосообщения'}</span>
        <button type="button" class="icon-btn ghost" disabled={sending} onclick={discardRecordingDraft} aria-label="Удалить черновик записи">
          <Icon name="trash" size={16} />
        </button>
        <button type="button" class="icon-btn primary" disabled={sending} onclick={() => sendRecordingDraft()} aria-label="Отправить черновик записи">
          <Icon name="send" size={16} />
        </button>
      </div>
    {/if}
    {#if offline && !recording && !recordingDraft}
      <p class="hint composer-readonly-hint" role="status">Нет сети · Доступна сохранённая переписка</p>
    {:else if selectedTopic?.closed}
      <p class="hint composer-readonly-hint">Тема закрыта</p>
    {:else if isServiceChat}
      <p class="hint composer-readonly-hint">Уведомления об аккаунте Frunicate</p>
    {:else if activeChatRecord?.type === 'conference' && activeChatRecord.conferenceRoomCode === activeConference && !activeConferenceCanWrite}
      <p class="hint composer-readonly-hint">Организатор ограничил отправку сообщений.</p>
    {:else if isChannelChat && !canPostChannel}
      <p class="hint composer-readonly-hint">Только администраторы канала могут здесь писать.</p>
    {:else}
    <form class="composer" class:video-note-recording={recording?.kind === 'video-circle'} class:above-mini-player={!!audioPlayerStore.track} onsubmit={onSubmit}>
      <input type="file" accept="image/*,video/*,audio/*" multiple hidden bind:this={mediaInputEl} onchange={onFilesPicked} />
      <input type="file" multiple hidden bind:this={fileInputEl} onchange={onFilesPicked} />
      <div class="composer-input">
        {#if !recording}
        <div class="dropdown emoji-picker-trigger" role="group" bind:this={emojiPickerRoot}
          onpointerenter={hoverMediaPicker} onpointerleave={leaveMediaPicker}>
          <button class="icon-btn ghost" type="button" onclick={toggleMediaPicker}
            aria-label="Выбрать эмодзи" aria-expanded={!!mediaPickerMode} title="Эмодзи, стикеры и GIF">
            <Icon name="smile" size={16} />
          </button>
          {#if mediaPickerMode === 'hover'}
            <div class="emoji-picker-popover">
              {@render mediaPicker()}
            </div>
          {/if}
        </div>
        {/if}
        {#if emojiMatches.length > 0}
          <div class="emoji-suggestions">
            {#each emojiMatches as entry (entry.emoji)}
              <button
                type="button"
                class="emoji-suggestion-btn"
                title={entry.keywords[0]}
                onclick={() => pickEmojiSuggestion(entry)}
              >{entry.emoji}</button>
            {/each}
          </div>
        {/if}
        {#if recordStarting && !recording && !recordStartCancelled}
          <div class="record-bar">
            <button type="button" class="icon-btn ghost danger" onclick={cancelRecording} aria-label="Отменить запись">
              <Icon name="x" size={16} />
            </button>
            <span class="hint" role="status">Подготовка записи…</span>
          </div>
        {:else if recording}
          <div class="record-bar">
            <button type="button" class="icon-btn ghost danger" onclick={cancelRecording} aria-label="Отменить запись">
              <Icon name="trash" size={16} />
            </button>
            <span class="record-dot" class:paused={recording.paused}></span>
            <span class="record-time">{formatRecordTime(recording.elapsed)}</span>
            <button type="button" class="icon-btn ghost" onclick={toggleRecordPause}
              aria-label={recording.paused ? 'Продолжить запись' : 'Приостановить запись'}>
              <Icon name={recording.paused ? 'play' : 'pause'} size={16} />
            </button>
            {#if recording.kind === 'video-circle' && recording.session.switchCamera}
              {#if mobileVideoCamera}
                <button type="button" class="icon-btn ghost" aria-label="Переключить камеру" title="Переключить камеру"
                  disabled={videoCameraBusy} onclick={() => changeVideoCamera({ facing: recording?.camera?.facing === 'environment' ? 'user' : 'environment' })}>
                  <Icon name="camera-switch" size={18} />
                </button>
              {:else}
                {@render videoCameraButton()}
              {/if}
            {/if}
            {#if recordLocked && recording.kind === 'voice'}<Icon name="lock" size={13} />{/if}
            {#if recording.kind === 'voice'}
              <div class="record-visualizer">
                {#each visualizerLevels as level, i (i)}
                  <span class="record-visualizer-bar" style="height: {level}%"></span>
                {/each}
              </div>
            {/if}
          </div>
        {:else}
          <textarea
            bind:this={composerEl}
            bind:value={text}
            rows="1"
            aria-label="Сообщение"
            placeholder={contactBlocked
              ? 'Пользователь заблокирован'
              : chatPrefs.sendKey === 'ctrl-enter'
                ? 'Сообщение… (Ctrl+Enter — отправить)'
                : chatPrefs.sendKey === 'shift-enter'
                  ? 'Сообщение… (Shift+Enter — отправить)'
                  : chatPrefs.sendKey === 'enter-ctrl-newline'
                    ? 'Сообщение… (Ctrl+Enter — новая строка)'
                    : 'Сообщение…'}
            disabled={(chatType === 'direct_secret' && !contact?.publicKey) || contactBlocked}
            onkeydown={onComposerKeydown}
            onkeyup={updateSelectionToolbar}
            oninput={onComposerInput}
            onmouseup={updateSelectionToolbar}
            ontouchend={updateSelectionToolbar}
            onblur={onComposerBlur}
            oncontextmenu={onComposerContextMenu}
          ></textarea>
        {/if}
        {#if !recording}
        {#if pendingFiles.length > 0 && editingMessageId == null}
          <button
            type="button"
            class="icon-btn {sendSpoilerMedia ? 'primary' : 'ghost'}"
            onclick={() => (sendSpoilerMedia = !sendSpoilerMedia)}
            aria-label="Отметить как спойлер"
            title="Спойлер -- размыто, пока не нажмут"
          >
            <Icon name="eye-off" size={16} />
          </button>
        {/if}
        <div class="dropdown attach-menu" bind:this={attachMenuRoot}>
          <button
            class="icon-btn ghost"
            type="button"
            disabled={(chatType === 'direct_secret' && !contact?.publicKey) || sending || contactBlocked}
            onclick={() => (attachMenuOpen = !attachMenuOpen)}
            aria-label="Прикрепить"
          >
            <Icon name="paperclip" size={20} />
          </button>
          {#if attachMenuOpen}
            <div class="dropdown-menu up attachment-panel">
              <button type="button" class="icon-btn ghost attachment-close" aria-label="Закрыть вложения" onclick={() => (attachMenuOpen = false)}>
                <Icon name="x" size={18} />
              </button>
              <div class="attachment-media">
                <button class="attachment-camera" type="button" onclick={() => { attachMenuOpen = false; cameraModalOpen = true }}>
                  <Icon name="camera" size={21} /> Камера
                </button>
                <button class="attachment-library" type="button" onclick={() => { attachMenuOpen = false; mediaInputEl?.click() }}>
                  <Icon name="image" size={21} /> Медиатека
                </button>
              </div>
              <div class="attachment-actions">
                <button type="button" onclick={() => { attachMenuOpen = false; fileInputEl?.click() }}>
                  <Icon name="file" size={17} /> Файл
                </button>
                <button type="button" onclick={() => { attachMenuOpen = false; openPollModal() }}>
                  <Icon name="poll" size={17} /> Опрос
                </button>
                <button type="button" onclick={() => { attachMenuOpen = false; openChecklistModal() }}>
                  <Icon name="checklist" size={17} /> Чек-лист
                </button>
                <button type="button" onclick={() => { attachMenuOpen = false; locationModalOpen = true }}>
                  <Icon name="map-pin" size={17} /> Локация
                </button>
                <button type="button" disabled={!!recordingDraft || sending} onclick={() => { attachMenuOpen = false; contourEditorOpen = true }}>
                  <Icon name="shape-circle" size={17} /> Видео по контуру
                </button>
              </div>
            </div>
          {/if}
        </div>
        {/if}
      </div>
      {#if recording}
        {#if recordLocked}
          <div class="dropdown" bind:this={sendMenuRoot}>
            <button type="button" class="icon-btn ghost" onclick={() => (sendMenuOpen = !sendMenuOpen)} aria-label="Настройки отправки записи">
              <Icon name="more" size={18} />
            </button>
            {#if sendMenuOpen}
              <div class="dropdown-menu up">
                {#if recording.kind === 'video-circle'}
                  <button type="button" class:active={sendSpoilerMedia} onclick={() => (sendSpoilerMedia = !sendSpoilerMedia)}>
                    <Icon name="eye-off" size={15} /> Спойлер
                  </button>
                {/if}
                {@render viewBudgetControls()}
              </div>
            {/if}
          </div>
        {/if}
        <button type="button" class="icon-btn primary" onclick={() => void finishRecording(!tapToRecord)}
          aria-label={tapToRecord || recording.kind === 'video-circle' ? 'Остановить запись' : 'Отправить запись'}>
          <Icon name={tapToRecord || recording.kind === 'video-circle' ? 'stop' : 'check'} size={16} />
        </button>
      {:else if !text.trim() && pendingFiles.length === 0 && !recordingDraft && editingMessageId == null && !(chatType === 'direct_secret' && !contact?.publicKey) && !contactBlocked}
        <div class="record-btn-wrap">
          {#if recordMode === 'video-circle' && !mobileVideoCamera}{@render videoCameraButton()}{/if}
          {#if tapToRecord}
            <button type="button" class="icon-btn ghost" disabled={recordStarting} onclick={switchRecordMode}
              aria-label={recordMode === 'voice' ? 'Переключить на видеосообщение' : 'Переключить на голосовое сообщение'}>
              <Icon name={recordMode === 'voice' ? 'camera' : 'mic'} size={16} />
            </button>
          {/if}
          {#if recordHoldTriggered && !recordLocked}
            <div class="record-lock-hint" style="opacity: {0.4 + Math.min(1, recordDragUpPx / RECORD_LOCK_PX) * 0.6}; transform: translateY({-Math.min(recordDragUpPx, RECORD_LOCK_PX) * 0.3}px)">
              <Icon name="lock" size={14} />
            </div>
          {/if}
          <button
            type="button"
            class="icon-btn ghost"
            class:recording-active={recordHoldTriggered}
            class:record-hold={!tapToRecord}
            oncontextmenu={(event) => event.preventDefault()}
            onpointerdown={onRecordPointerDown}
            onclick={onRecordClick}
            disabled={recordStarting}
            aria-label={recordMode === 'voice' ? 'Голосовое сообщение' : 'Видеосообщение'}
            title={tapToRecord ? 'Начать запись' : recordMode === 'voice' ? 'Удержать — записать голосовое (потянуть вверх — закрепить), нажать — переключить на видео' : 'Удержать — записать видео (потянуть вверх — закрепить), нажать — переключить на голосовое'}
          >
            <Icon name={recordMode === 'voice' ? 'mic' : 'camera'} size={16} />
          </button>
        </div>
      {:else}
        <div class="dropdown send-btn-wrap" bind:this={sendMenuRoot}>
          <button
            class="icon-btn primary"
            type="submit"
            disabled={(chatType === 'direct_secret' && !contact?.publicKey) || sending || contactBlocked}
            aria-label="Отправить"
            onpointerdown={onSendPointerDown}
            onpointerup={onSendPointerUp}
            onpointercancel={onSendPointerCancel}
            onpointerleave={onSendPointerCancel}
            oncontextmenu={onSendContextMenu}
            onclick={onSendClick}
          >
            <Icon name="send" size={16} />
          </button>
          {#if sendMenuOpen}
            <div class="send-options-popover">
              {#if vaultStore.hasPassword && pendingFiles.length === 0}
                <button
                  type="button"
                  class="send-option-row"
                  class:active={sendSensitive}
                  onclick={() => (sendSensitive = !sendSensitive)}
                >
                  <Icon name="lock" size={15} />
                  Скрыть за паролем
                </button>
              {/if}
              {@render viewBudgetControls()}
            </div>
          {/if}
        </div>
      {/if}
    </form>
    {/if}
    {#if recordError}<p class="error composer-error">{recordError}</p>{/if}
  </div>
    {/if}
  </div>
  {#if mediaPickerMode === 'pinned' && contact && !selectMode}
    <aside class="pinned-media-panel">
      {@render mediaPicker()}
    </aside>
  {/if}
</div>

{#snippet mediaPicker()}
  <ComposerMediaPicker onEmoji={insertEmoji} onSticker={sendSticker} onGif={sendPickerGif}
    onManageStickers={manageableStickers} onClose={closeMediaPicker} />
{/snippet}

{#snippet gifMessageActions(message: DecryptedMessage)}
  {#each saveableGifs(message) as file (file.attachmentId)}
    <button type="button" onclick={() => saveMessageGif(message, file)} title={file.filename}>
      <Icon name="bookmark" size={15} /> Сохранить GIF
    </button>
  {/each}
{/snippet}

{#snippet videoCameraButton()}
  <div class="dropdown video-camera-picker" bind:this={videoCameraMenuRoot}>
    <button type="button" class="icon-btn ghost" aria-label="Выбрать камеру" title="Выбрать камеру"
      aria-expanded={videoCameraChooser} disabled={videoCameraBusy || recordStarting} onclick={openVideoCameraChooser}>
      <Icon name="camera-switch" size={18} />
    </button>
    {#if videoCameraChooser}
      <div class="dropdown-menu up">
        <button type="button" class:active={!videoNoteCamera(false).deviceId} onclick={() => changeVideoCamera({})}>Камера по умолчанию</button>
        {#each videoCameraChoices as camera, i (camera.deviceId)}
          <button type="button" class:active={videoNoteCamera(false).deviceId === camera.deviceId}
            onclick={() => changeVideoCamera({ deviceId: camera.deviceId })}>{camera.label || `Камера ${i + 1}`}</button>
        {/each}
        <button type="button" aria-pressed={videoPreviewMirror !== false}
          onclick={() => (videoPreviewMirror = videoPreviewMirror === false)}>
          <Icon name="mirror" size={16} /> Зеркальный предпросмотр
        </button>
        {#if !recording && !videoCameraChoices.length}<p class="hint camera-permission-hint">Разрешите доступ к камере, чтобы увидеть устройства.</p>{/if}
      </div>
    {/if}
  </div>
{/snippet}

{#snippet viewBudgetControls()}
  <button type="button" class="send-option-row" class:active={sendViewOnce} onclick={() => {
    sendViewOnce = !sendViewOnce
    viewOnceConfigOpen = sendViewOnce
  }}>
    <Icon name="flame" size={15} /> Ограничить просмотр
  </button>
  {#if viewOnceConfigOpen}
    <div class="view-once-config">
      <label>Просмотров <input type="number" min="0" bind:value={viewOnceMaxViews} /></label>
      <label>Секунд после открытия <input type="number" min="0" bind:value={viewOnceSeconds} /></label>
    </div>
  {/if}
{/snippet}

{#if contourEditorOpen}
  <VideoContourEditor onRecord={recordWithContour} onClose={() => (contourEditorOpen = false)} />
{/if}

{#if recording?.kind === 'video-circle'}
  <div class="record-preview-overlay">
    <!-- svelte-ignore a11y_media_has_caption -->
    <video bind:this={recordingVideoEl} aria-label="Предпросмотр камеры" class="record-preview-large" class:mirrored-camera={videoPreviewMirror ?? recording.camera?.facing !== 'environment'} class:custom-contour={!!recording.contour}
      style:clip-path={contourClipPath(recording.contour)} autoplay muted playsinline></video>
  </div>
{/if}

{#if pollModalOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget) pollModalOpen = false }}>
    <form class="card stack poll-modal" onsubmit={submitPoll}>
      <div class="row">
        <h2>{pollEditingId != null ? 'Изменить опрос' : 'Опрос'}</h2>
        <button type="button" class="icon-btn ghost" onclick={() => (pollModalOpen = false)} aria-label="Закрыть">
          <Icon name="x" size={16} />
        </button>
      </div>
      <div class="field">
        <label for="poll-question">Вопрос</label>
        <input id="poll-question" type="text" bind:value={pollQuestion} placeholder="Например: Куда пойдём?" />
      </div>
      <div class="field">
        <label for="poll-option-0">Варианты ответа</label>
        {#each pollOptions as _opt, i (i)}
          <div class="row poll-option-row">
            <input id={`poll-option-${i}`} type="text" bind:value={pollOptions[i]} placeholder={`Вариант ${i + 1}`} />
            {#if pollOptions.length > 2}
              <button type="button" class="icon-btn ghost" onclick={() => removePollOption(i)} aria-label="Убрать вариант">
                <Icon name="x" size={14} />
              </button>
            {/if}
          </div>
        {/each}
        {#if pollOptions.length < 10}
          <button type="button" class="ghost" onclick={addPollOption}>
            <Icon name="plus" size={14} />
            Добавить вариант
          </button>
        {/if}
      </div>
      <InteractionOptions kind="poll" bind:allowOthers={pollAllowOthers} bind:allowForward={pollAllowForward} disabled={pollSaving} />
      <label class="row poll-multiple-toggle">
        <input type="checkbox" role="switch" bind:checked={pollAnonymous} disabled={pollSaving} />
        Анонимный опрос
      </label>
      <label class="row poll-multiple-toggle">
        <input type="checkbox" bind:checked={pollMultiple} />
        Можно выбрать несколько вариантов
      </label>
      {#if pollError}<p class="error">{pollError}</p>{/if}
      <button type="submit" class="primary">{pollEditingId != null ? 'Сохранить' : 'Отправить'}</button>
    </form>
  </div>
{/if}

{#if checklistModalOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget) checklistModalOpen = false }}>
    <form class="card stack poll-modal" onsubmit={submitChecklist}>
      <div class="row">
        <h2>{checklistEditingId != null ? 'Изменить чек-лист' : 'Чек-лист'}</h2>
        <button type="button" class="icon-btn ghost" onclick={() => (checklistModalOpen = false)} aria-label="Закрыть">
          <Icon name="x" size={16} />
        </button>
      </div>
      <div class="field">
        <label for="checklist-title">Название</label>
        <input id="checklist-title" type="text" bind:value={checklistTitle} placeholder="Например: Взять с собой" />
      </div>
      <div class="field">
        <label for="checklist-item-0">Пункты</label>
        {#each checklistItems as _item, i (i)}
          <div class="row poll-option-row">
            <input id={`checklist-item-${i}`} type="text" bind:value={checklistItems[i]} placeholder={`Пункт ${i + 1}`} />
            {#if checklistItems.length > 1}
              <button type="button" class="icon-btn ghost" onclick={() => removeChecklistItem(i)} aria-label="Убрать пункт">
                <Icon name="x" size={14} />
              </button>
            {/if}
          </div>
        {/each}
        {#if checklistItems.length < 30}
          <button type="button" class="ghost" onclick={addChecklistItem}>
            <Icon name="plus" size={14} />
            Добавить пункт
          </button>
        {/if}
      </div>
      <label class="row">
        <input type="checkbox" bind:checked={checklistAnnounceChanges} />
        Публиковать изменения и отметки в чате
      </label>
      <InteractionOptions kind="checklist" bind:allowOthers={checklistAllowOthers} bind:allowForward={checklistAllowForward} disabled={checklistSubmitting} />
      <label class="row">
        <input type="checkbox" role="switch" bind:checked={checklistAllowAdd} disabled={checklistSubmitting} />
        Разрешить другим добавлять пункты
      </label>
      {#if checklistError}<p class="error">{checklistError}</p>{/if}
      <button type="submit" class="primary" disabled={checklistSubmitting}>{checklistEditingId != null ? 'Сохранить' : 'Отправить'}</button>
    </form>
  </div>
{/if}

{#if checklistAppendId != null}
  <div class="modal-overlay" role="presentation" onclick={(event) => {
    if (event.target === event.currentTarget && !checklistAppendBusy) checklistAppendId = undefined
  }}>
    <form class="card stack poll-modal" onsubmit={appendChecklistItem} aria-label="Добавить пункт чеклиста">
      <div class="row">
        <h2>Добавить пункт чеклиста</h2>
        <button type="button" class="icon-btn ghost" aria-label="Закрыть" disabled={checklistAppendBusy}
          onclick={() => (checklistAppendId = undefined)}><Icon name="x" size={16} /></button>
      </div>
      <label>Пункт <input type="text" bind:value={checklistAppendText} maxlength="500" required /></label>
      {#if checklistError}<p class="error" role="alert">{checklistError}</p>{/if}
      <button type="submit" class="primary" disabled={checklistAppendBusy}>Добавить</button>
    </form>
  </div>
{/if}

{#if selectionToolbar}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="selection-toolbar"
    style="top: {selectionToolbar.top}px; left: {selectionToolbar.left}px;"
    onclick={(e) => e.stopPropagation()}
  >
    <button type="button" onclick={() => wrapSelection('**')} aria-label="Жирный"><strong>B</strong></button>
    <button type="button" onclick={() => wrapSelection('*')} aria-label="Курсив"><em>I</em></button>
    <button type="button" onclick={() => wrapSelection('`')} aria-label="Код"><code>{'</>'}</code></button>
    <button type="button" onclick={() => wrapSelection('||')} aria-label="Спойлер"><Icon name="lock" size={14} /></button>
    <button type="button" onclick={openLinkModal} aria-label="Ссылка"><Icon name="link" size={14} /></button>
  </div>
{/if}

{#if linkModalOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget) linkModalOpen = false }}>
    <div class="modal">
      <h2>Вставить ссылку</h2>
      <form class="stack" onsubmit={confirmLinkModal}>
        <div class="field">
          <label for="link-modal-text">Текст</label>
          <input id="link-modal-text" type="text" bind:value={linkModalText} placeholder="Текст ссылки" />
        </div>
        <div class="field">
          <label for="link-modal-url">Адрес</label>
          <input id="link-modal-url" type="url" bind:value={linkModalUrl} placeholder="https://example.com" required pattern="https?://.+" />
        </div>
        <div class="row modal-actions">
          <button type="button" onclick={() => (linkModalOpen = false)}>Отмена</button>
          <button class="primary" type="submit">Вставить</button>
        </div>
      </form>
    </div>
  </div>
{/if}

{#if profileModalOpen && contact}
  <ProfileViewerModal
    username={contact.username}
    displayName={saved ? 'Избранное' : contact.displayName}
    avatar={contact.avatar}
    avatars={contact.avatars}
    bio={contact.bio}
    isBot={!saved && !isGroupLike && contact.isBot}
    chatId={chatStore.activeChatId}
    selfMode={saved}
    onClose={() => (profileModalOpen = false)}
    onSendSensitive={() => {
      profileModalOpen = false
      sendSensitive = true
      void tick().then(() => composerEl?.focus())
    }}
    onWrite={() => {
      profileModalOpen = false
      void tick().then(() => composerEl?.focus())
    }}
    onCall={() => {
      profileModalOpen = false
      callPeer()
    }}
    onSearchChat={() => {
      profileModalOpen = false
      openThreadSearch()
    }}
    callsDisabled={!saved && !isGroupLike && contactBlocked}
  />
{/if}

{#if vaultUnlockOpen}
  <VaultUnlockModal onClose={() => (vaultUnlockOpen = false)} />
{/if}

{#if forwardModalOpen}
  {@const forwardTargets = chatStore.chats.filter(
    (c) => c.type !== 'conference' && c.type !== 'service' && (c.type !== 'channel' || c.role === 'owner' || c.role === 'admin'),
  )}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="modal-overlay"
    onclick={(e) => {
      if (e.target === e.currentTarget && !forwarding) forwardModalOpen = false
    }}
  >
    <div class="modal">
      <div class="row">
        <h2>{forwardingMessages.length > 1 ? `Переслать сообщения (${forwardingMessages.length})` : 'Переслать сообщение'}</h2>
      </div>
      <form class="stack" onsubmit={confirmForwardMulti}>
        <fieldset class="forward-fields stack" disabled={forwarding}>
          <div class="forward-target-list">
            {#each forwardTargets as c (c.id)}
              <!-- svelte-ignore a11y_click_events_have_key_events -->
              <!-- svelte-ignore a11y_no_static_element_interactions -->
              <div class="forward-target-row" role="button" tabindex="0" onclick={() => toggleForwardChatSelected(c.id)}>
                <input
                  type="checkbox"
                  class="message-select-checkbox"
                  checked={forwardSelectedChatIds.has(c.id)}
                  onclick={(e) => e.stopPropagation()}
                  onchange={() => toggleForwardChatSelected(c.id)}
                />
                <span class="forward-target-label">{forwardTargetLabel(c)}</span>
                {#if c.type === 'direct_secret'}<Icon name="lock" size={13} />{/if}
              </div>
            {/each}
          </div>
          <label class="row forward-name-row">
            <span>Показать отправителя</span>
            <input type="checkbox" bind:checked={forwardShowName} />
          </label>
          {#if forwardingMessages.some((m) => m.caption)}
            <label class="row forward-name-row">
              <span>Скрыть подпись (только медиа)</span>
              <input type="checkbox" bind:checked={forwardStripCaption} />
            </label>
          {/if}
        </fieldset>
        {#if forwardError}<p class="error">{forwardError}</p>{/if}
        <div class="row modal-actions">
          <button type="button" onclick={() => (forwardModalOpen = false)} disabled={forwarding}>Отмена</button>
          <button class="primary" type="submit" disabled={forwarding || forwardSelectedChatIds.size === 0}>
            {forwarding ? 'Пересылка…' : `Переслать (${forwardSelectedChatIds.size})`}
          </button>
        </div>
      </form>
    </div>
  </div>
{/if}

{#if backgroundModalOpen}
  <ChatBackgroundModal
    current={currentChatBackground}
    customImage={currentCustomImage}
    scopeToggle={{ checked: backgroundOnlyForMe, onChange: (v) => (backgroundOnlyForMe = v) }}
    onSelectPreset={applyChatBackground}
    onUploadImage={onCustomBackgroundFile}
    onClose={() => (backgroundModalOpen = false)}
  />
{/if}

{#if folderEditorOpen}
  <FolderEditorModal folder={folderEditorTarget} seedChatIds={folderSeedChatIds} onClose={closeFolderEditor} />
{:else if folderManagerOpen}
  <div class="modal-overlay" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) closeFolderManager() }}>
    <div class="card stack folder-manager" role="dialog" aria-modal="true" aria-labelledby="folder-manager-title">
      <div class="row">
        <h2 id="folder-manager-title">{folderSeedChatIds.length ? 'Добавить в папку' : 'Папки чатов'}</h2>
        <button type="button" class="icon-btn ghost" onclick={closeFolderManager} aria-label="Закрыть">
          <Icon name="x" size={16} />
        </button>
      </div>
      {#each customFolders.folders as folder, index (folder.id)}
        {@const alreadyAdded = folderSeedChatIds.length > 0 && folderSeedChatIds.every(id => folder.chatIds.includes(id))}
        <div class="folder-manager-line">
        <button type="button" class="folder-manager-row" disabled={alreadyAdded} onclick={() => chooseFolder(folder)}>
          {#if folder.icon.type === 'image'}
            <img src={folder.icon.value} alt="" />
          {:else if folder.icon.type === 'emoji'}
            <span>{folder.icon.value}</span>
          {:else}
            <Icon name={folder.icon.value} size={18} />
          {/if}
          <span>{folder.name}</span>
          <Icon name={alreadyAdded ? 'check' : folderSeedChatIds.length ? 'plus' : 'pencil'} size={15} />
        </button>
        {#if !folderSeedChatIds.length}
          <button type="button" class="icon-btn ghost" disabled={index === 0} onclick={() => customFolders.move(folder.id, -1)} aria-label={`Выше: ${folder.name}`}><span aria-hidden="true">↑</span></button>
          <button type="button" class="icon-btn ghost" disabled={index === customFolders.folders.length - 1} onclick={() => customFolders.move(folder.id, 1)} aria-label={`Ниже: ${folder.name}`}><Icon name="chevron-down" size={16} /></button>
        {/if}
        </div>
      {/each}
      <button type="button" class="primary" onclick={openNewFolder}>Добавить папку</button>
    </div>
  </div>
{/if}

{#if cameraModalOpen}
  <CameraCaptureModal onCapture={addCapturedFile} onClose={() => (cameraModalOpen = false)} />
{/if}

{#if mediaEditorTargetFile?.type.startsWith('video/')}
  <VideoEditorModal file={mediaEditorTargetFile} onSave={saveMediaEdit} onClose={() => (mediaEditorTargetId = undefined)} />
{:else if mediaEditorTargetFile}
  <PhotoEditorModal file={mediaEditorTargetFile} onSave={saveMediaEdit} onClose={() => (mediaEditorTargetId = undefined)} />
{/if}

{#if locationModalOpen}
  <LocationShareModal
    initialPoint={locationEditing?.location}
    onSendOnce={sendLocationOnce}
    onStartLive={startLiveLocationShare}
    onClose={closeLocationModal}
  />
{/if}

{#if viewingLocation && viewingLocationMsg?.location}
  <LocationViewModal
    lat={viewingLocationMsg.location.lat}
    lng={viewingLocationMsg.location.lng}
    title={viewingLocationMsg.location.label || 'Локация'}
    managed={viewingLocationMsg.location.managed}
    chatId={viewingLocation.chatId}
    messageId={viewingLocation.messageId}
    owner={viewingLocationMsg.from}
    ownerAvatar={locationOwnerAvatar(viewingLocationMsg.from)}
    own={viewingLocationMsg.from === authStore.user?.username}
    onClose={() => (viewingLocation = undefined)}
  />
{/if}

{#if createGroupOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="modal-overlay"
    onclick={(e) => {
      if (e.target === e.currentTarget && !creatingGroup) createGroupOpen = false
    }}
  >
    <div class="modal">
      <h2>{createGroupKind === 'channel' ? 'Новый канал' : 'Новая группа'}</h2>
      <form class="stack" onsubmit={submitCreateGroup}>
        <input
          type="text"
          bind:value={groupTitle}
          placeholder={createGroupKind === 'channel' ? 'Название канала' : 'Название группы'}
          required
        />
        {#if createGroupKind === 'channel'}
          <p class="hint">Писать сможете только вы (и те, кого сделаете администратором) -- остальные читают.</p>
        {/if}
        {#if chatStore.contacts.length > 0}
          <p class="hint">Добавить из контактов:</p>
          <div class="group-member-picker">
            {#each chatStore.contacts as c (c.username)}
              <label class="group-member-option">
                <input type="checkbox" checked={groupMemberUsernames.has(c.username)} onchange={() => toggleGroupMember(c.username)} />
                <Avatar username={c.username} displayName={c.displayName} src={c.avatar || undefined} />
                <span>{c.displayName}</span>
              </label>
            {/each}
          </div>
        {/if}
        {#if createGroupError}<p class="error">{createGroupError}</p>{/if}
        <div class="row modal-actions">
          <button type="button" onclick={() => (createGroupOpen = false)} disabled={creatingGroup}>Отмена</button>
          <button class="primary" type="submit" disabled={creatingGroup || !groupTitle.trim()}>
            {creatingGroup ? 'Создание…' : 'Создать'}
          </button>
        </div>
      </form>
    </div>
  </div>
{/if}

{#if pinConfirmTarget}
  {@const target = pinConfirmTarget}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget) pinConfirmTarget = undefined }}>
    <div class="modal">
      <h2>Закрепить сообщение?</h2>
      <p class="hint">«{pinnedSummary(target)}»</p>
      {#if !saved}
        <label class="row poll-multiple-toggle">
          <input type="checkbox" bind:checked={pinForEveryone} />
          Закрепить для всех
        </label>
      {/if}
      <div class="row modal-actions">
        <button onclick={() => (pinConfirmTarget = undefined)}>Отмена</button>
        <button class="primary" disabled={pinSubmitting} onclick={confirmPin}>Закрепить</button>
      </div>
    </div>
  </div>
{/if}

{#if confirmAction}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="modal-overlay"
    onclick={(e) => {
      if (e.target === e.currentTarget && !confirmBusy) confirmAction = undefined
    }}
  >
    <div class="modal" role="dialog" aria-modal="true" aria-labelledby="chat-confirm-title">
      <h2 id="chat-confirm-title">{confirmAction.title}</h2>
      <p class="hint">{confirmAction.body}</p>
      {#if !confirmAction.localOnly && SCOPED_CONFIRM_KINDS.includes(confirmAction.kind)}
        <div class="stack delete-scope-options">
          <label class="row">
            <input type="radio" name="delete-scope" value="everyone" checked={confirmDeleteScope === 'everyone'} onchange={() => (confirmDeleteScope = 'everyone')} />
            Удалить для всех
          </label>
          <label class="row">
            <input type="radio" name="delete-scope" value="me" checked={confirmDeleteScope === 'me'} onchange={() => (confirmDeleteScope = 'me')} />
            Удалить только у себя
          </label>
        </div>
      {/if}
      <div class="row modal-actions">
        <button onclick={() => (confirmAction = undefined)} disabled={confirmBusy}>Отмена</button>
        <button class="danger" onclick={runConfirmed} disabled={confirmBusy}>
          {confirmBusy ? 'Выполняется…' : 'Удалить'}
        </button>
      </div>
    </div>
  </div>
{/if}

{#if chatContext && contextChat}
  <div class="dropdown-menu chat-context-menu" role="group" aria-label="Действия с чатом" bind:this={chatContextEl}
    style:left={chatContext.x + 'px'} style:top={chatContext.y + 'px'}>
    <button type="button" onclick={() => { const chat = contextChat; closeChatContext(); if (chat) void showChatPreview(chat) }}>
      <Icon name="chat" size={16} /> Предпросмотр
    </button>
    <button type="button" onclick={() => runChatContextAction(contextChat, 'open')}>
      <Icon name="external-link" size={16} /> Открыть в новом окне
    </button>
    {#if contextChat.type !== 'saved'}
      <button type="button" onclick={() => runChatContextAction(contextChat, 'archive')}>
        <Icon name="archive" size={16} /> {contextChat.archived ? 'Вернуть из архива' : 'В архив'}
      </button>
    {/if}
    <button type="button" onclick={() => runChatContextAction(contextChat, 'pin')}>
      <Icon name="pushpin" size={16} /> {sidebarPinOrder(contextChat) != null ? 'Открепить' : 'Закрепить'}
    </button>
    {#if contextChat.type !== 'saved'}
      <button type="button" onclick={() => runChatContextAction(contextChat, 'mute')}>
        <Icon name={mutedChats.isMuted(contextChat.id) ? 'bell' : 'bell-off'} size={16} />
        {mutedChats.isMuted(contextChat.id) ? 'Включить уведомления' : 'Отключить уведомления'}
      </button>
    {/if}
    <button type="button" onclick={() => runChatContextAction(contextChat, 'read')}>
      <Icon name={contextChat.markedUnread || contextChat.unreadCount > 0 ? 'check' : 'chat'} size={16} />
      {contextChat.markedUnread || contextChat.unreadCount > 0 ? 'Пометить прочитанным' : 'Пометить непрочитанным'}
    </button>
    <button type="button" onclick={() => runChatContextAction(contextChat, 'folder')}>
      <Icon name="folder-plus" size={16} /> Добавить в папку
    </button>
    {#if mobileVideoCamera}
      <button type="button" onclick={() => runChatContextAction(contextChat, 'select')}>
        <Icon name="checklist" size={16} /> Выбрать чат
      </button>
    {/if}
    {#if canChangeSharedHistory(contextChat)}
      <button type="button" onclick={() => runChatContextAction(contextChat, 'clear')}>
        <Icon name="trash" size={16} /> Очистить историю
      </button>
      {#if contextChat.type !== 'saved'}
        <button type="button" class="danger" onclick={() => runChatContextAction(contextChat, 'delete')}>
          <Icon name="x" size={16} /> Удалить чат
        </button>
      {/if}
    {/if}
  </div>
{/if}

{#if stickersOpen || sharedStickerPack}
  <StickerPacksModal sharedCode={sharedStickerPack} onSend={sharedStickerPack ? undefined : sendSticker} onClose={closeStickers} />
{/if}

{#if topicEditor}
  <div class="modal-overlay" role="dialog" aria-modal="true" aria-labelledby="topic-editor-title">
    <form class="card stack topic-editor" onsubmit={saveTopic}>
      <h2 id="topic-editor-title">{topicEditor.id ? 'Изменить тему' : 'Новая тема'}</h2>
      <label>Название темы <input bind:value={topicEditor.title} required maxlength="100" /></label>
      {#if topicEditor.id && !topicEditor.general}
        <label class="row"><input type="checkbox" bind:checked={topicEditor.closed} /> Закрыть тему</label>
      {/if}
      {#if topicError}<p class="error" role="alert">{topicError}</p>{/if}
      <div class="row modal-actions">
        <button type="button" disabled={topicBusy} onclick={() => (topicEditor = undefined)}>Отмена</button>
        <button type="submit" class="primary" disabled={topicBusy}>Сохранить</button>
      </div>
    </form>
  </div>
{/if}

{#if offlineSecretOffer}
  <div class="modal-overlay" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) offlineSecretOffer = undefined }}>
    <div class="modal stack" role="dialog" aria-modal="true" aria-labelledby="offline-secret-title">
      <h2 id="offline-secret-title">
        {offlineSecretOffer.recipients.length > 1 ? 'Собеседники не в сети' : 'Собеседник не в сети'}
      </h2>
      {#if offlineSecretOffer.kind === 'forward'}
        <p class="hint">Пересылка для {offlineSecretOffer.recipients.map((peer) => `@${peer}`).join(', ')}
          дождётся подключения. В остальные чаты сообщения отправятся сразу.</p>
      {:else if offlineSecretOffer.kind === 'live'}
        <p class="hint">Трансляция начнётся со свежей геопозиции, когда собеседник появится в сети. Оставьте этот чат открытым.</p>
      {:else}
        <p class="hint">Отправка продолжится, когда оба аккаунта будут в сети и Frunicate открыт на этом устройстве.</p>
      {/if}
      <div class="row modal-actions">
        <button type="button" onclick={() => chooseOfflineSecret(false)}>Оставить в черновике</button>
        <button type="button" class="primary" onclick={() => chooseOfflineSecret(true)}>Отправить при подключении</button>
      </div>
    </div>
  </div>
{/if}

{#if muteChatId != null}
  <div class="modal-overlay" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) muteChatId = undefined }}>
    <div class="modal" role="dialog" aria-modal="true" aria-labelledby="mute-chat-title">
      <h2 id="mute-chat-title">Заглушить чат</h2>
      <form class="stack" onsubmit={async (e) => {
        e.preventDefault()
        if (muteChatId == null) return
        try {
          await mutedChats.mute(muteChatId, muteDuration)
          muteChatId = undefined
        } catch (err) {
          toastStore.show({ title: err instanceof Error ? err.message : 'Не удалось заглушить чат' })
        }
      }}>
        <label class="row" for="mute-chat-duration">Срок</label>
        <select id="mute-chat-duration" bind:value={muteDuration}>
          <option value={60 * 60_000}>1 час</option>
          <option value={8 * 60 * 60_000}>8 часов</option>
          <option value={2 * 24 * 60 * 60_000}>2 дня</option>
          <option value={null}>Бессрочно</option>
        </select>
        <div class="row modal-actions">
          <button type="button" onclick={() => (muteChatId = undefined)}>Отмена</button>
          <button type="submit" class="primary">Заглушить</button>
        </div>
      </form>
    </div>
  </div>
{/if}

<svelte:document onselectionchange={updateQuoteSelection} onvisibilitychange={() => chatStore.acknowledgeActiveTopic()} />
{#if peekChat}
  {@const chat = peekChat}
  <div class="modal-overlay">
    <div class="card stack chat-peek" role="dialog" aria-modal="true" aria-label="Предпросмотр чата">
      <div class="row"><strong>{sidebarChatTitle(chat)}</strong>
        <button type="button" class="icon-btn ghost" onclick={() => peekChat = undefined} aria-label="Закрыть предпросмотр"><Icon name="x" size={18} /></button>
      </div>
      <div class="peek-messages">
        {#if peekError}<p class="error">Не удалось загрузить переписку</p>
        {:else if !peekMessages}<p class="hint">Загружаем сообщения…</p>
        {:else if !peekMessages.length}<p class="hint">Сообщений пока нет</p>
        {:else}
          {#each peekMessages as message (message.id)}
            <p><strong>{message.from}</strong> {message.sensitive || message.spoiler || message.viewOnce || message.otpExpiresAt ? 'Скрытое сообщение' : replyPreviewText(message)}</p>
          {/each}
        {/if}
      </div>
      <button type="button" class="primary" onclick={() => { peekChat = undefined; navigateChat(chatHref(chat)) }}>Открыть чат</button>
    </div>
  </div>
{/if}

{#if selectedQuote}
  <button type="button" class="quote-selection-button" style:top={selectedQuote.top + 'px'} style:left={selectedQuote.left + 'px'}
    onpointerdown={(event) => event.preventDefault()} onclick={quoteSelection}>Цитировать</button>
{/if}

<svelte:window onclick={onWindowClick} onkeydown={onWindowKeydown} oncontextmenu={onChatListContextMenu} onpointerdown={onChatPointerDown} onpointermove={onChatPointerMove} onpointerup={finishChatGesture} onpointercancel={finishChatGesture} />

<style>
  .chat-offline-status { margin: 8px 14px; font-size: .82rem; }
  .topic-header .thread-header-text { flex: 1; min-width: 0; }
  .topic-list { overflow-y: auto; padding: 0.5rem; }
  .topic-row { gap: 0.3rem; padding: 0.2rem 0.4rem; }
  .topic-open { display: flex; align-items: center; gap: 0.65rem; flex: 1; min-width: 0; text-align: left; }
  .topic-description { display: grid; flex: 1; min-width: 0; gap: 0.12rem; }
  .topic-editor { width: min(400px, 94vw); }
  .topic-editor label:not(.row) { display: grid; gap: 0.35rem; }

  .forward-fields { min-width: 0; padding: 0; margin: 0; border: 0; }

  .secret-outbox {
    padding: var(--space-2) var(--space-3);
    color: var(--text-dim);
    font-size: 0.82rem;
  }
  .chat-selection-toolbar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: var(--space-1);
  }
  .chat-selection-toolbar button {
    padding: 0.35rem 0.6rem;
  }
  .contact-row[aria-pressed="true"] {
    background: var(--accent-dim);
    box-shadow: inset 0 0 0 1px var(--accent-bright);
  }
  .folder-manager {
    width: min(420px, 92vw);
    max-height: 85dvh;
    overflow: auto;
  }
  .folder-manager-line { display: flex; align-items: center; gap: .15rem; }
  .folder-manager-row { flex: 1; min-width: 0;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    text-align: left;
  }
  .folder-manager-row span:last-of-type {
    flex: 1;
  }
  .folder-manager-row img {
    width: 1.3rem;
    height: 1.3rem;
    border-radius: var(--radius-sm);
  }
  .global-search-results {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .global-search-result {
    display: flex;
    align-items: center;
    gap: 0.65rem;
    min-width: 0;
    text-align: left;
  }
  .chat-context-menu {
    position: fixed;
    width: min(248px, calc(100vw - 16px));
    max-height: calc(100dvh - 16px);
    overflow: auto;
    z-index: 30;
  }
  .chat-context-menu button :global(svg) { flex-shrink: 0; }
  .chat-unread-dot { flex: 0 0 .55rem; height: .55rem; border-radius: 50%; background: var(--accent-bright); }
  .message-row:focus-visible {
    outline: 2px solid var(--accent-bright);
    outline-offset: 2px;
    border-radius: var(--radius-md);
  }

  .chat-shell {
    --conversation-width: 47rem;
    display: flex;
    height: 100%;
    overflow: hidden;
  }
  /* Third column, like Telegram Web's folder rail -- desktop only (see
     media query below), a narrow icon strip to the left of the chat list.
     On mobile the same folders render as horizontal tabs inside the list
     instead (.folder-tabs), there's no room for a third column there. */
  .folder-rail {
    width: var(--rail-width, 64px);
    flex-shrink: 0;
    border-right: 1px solid var(--border);
    display: none;
    flex-direction: column;
    align-items: stretch;
    gap: var(--space-2);
    padding: 0.55rem 0.6rem;
    overflow-y: auto;
  }
  .rail-menu { align-self: flex-start; }
  .mobile-app-menu { display: none; }
  .chat-main { position: relative; }
  .empty-app-menu { position: absolute; inset: 0.35rem auto auto 0.6rem; }
  .folder-rail-btn {
    min-width: 44px;
    min-height: 44px;
    border-radius: var(--radius-md);
    background: transparent;
    border: 1px solid transparent;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-2);
    color: var(--text-dim);
    padding: 0 0.5rem;
  }
  .folder-rail-label {
    font-size: 0.8rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .folder-rail-btn:hover {
    background: var(--surface-2);
    border-color: transparent;
  }
  .folder-rail-btn.active {
    background: var(--surface-2);
    color: var(--accent-bright);
    border-color: var(--border);
  }
  .folder-rail-custom {
    position: relative;
    cursor: pointer;
  }
  .folder-rail-emoji {
    font-size: 1.1rem;
    line-height: 1;
  }
  .folder-rail-image {
    width: 20px;
    height: 20px;
    border-radius: var(--radius-sm);
    object-fit: cover;
  }
  .folder-rail-edit {
    position: absolute;
    top: -4px;
    right: -4px;
    width: 18px;
    height: 18px;
    min-width: 18px;
    background: var(--surface-3);
    border: 1px solid var(--border);
  }
  .folder-rail-manage {
    color: var(--text-dim);
    opacity: 0.7;
  }
  .folder-rail-manage:hover {
    opacity: 1;
  }
  .folder-tab-manage {
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 0.4em 0.6em;
  }
  .chat-sidebar {
    width: var(--sidebar-width, 360px);
    flex-shrink: 0;
    border-right: 1px solid var(--border);
    overflow-y: auto;
    padding: 0 0.55rem 0.65rem;
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .chat-list-pane {
    overflow: hidden;
    padding: 0;
    gap: 0;
  }
  .chat-list-body {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 0 0.55rem 0.65rem;
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .chat-list-body > * { flex-shrink: 0; }
  .resize-handle {
    display: none;
    width: 0;
    flex-shrink: 0;
    cursor: col-resize;
    position: relative;
    z-index: 9;
  }
  .resize-handle::before {
    content: '';
    position: absolute;
    inset: 0 -3px;
  }
  .resize-handle:is(:hover, :active)::before {
    background: var(--accent);
  }
  .chat-main {
    flex: 1;
    min-width: 0;
    height: 100%;
    display: flex;
    flex-direction: column;
  }
  .chat-empty-state {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--space-3);
    color: var(--text-dim);
    padding: var(--space-4);
    position: relative;
  }
  .chat-main-back {
    position: absolute;
    top: var(--space-3);
    left: var(--space-3);
  }
  /* Above this width there's room for the three-column desktop layout
     (rail + resizable list + chat, all visible together). Below it,
     collapse to whichever single pane is relevant -- same as Telegram
     Web's own breakpoint behaviour -- and swap the rail for horizontal
     tabs inside the list, since there's no room for a rail either. */
  @media (min-width: 861px) {
    .folder-rail {
      display: flex;
    }
    .resize-handle {
      display: block;
    }
    .chat-sidebar .folder-tabs {
      display: none;
    }
  }
  .chat-shell.embedded .folder-rail,
  .chat-shell.embedded .resize-handle,
  .chat-shell.embedded.thread-open .chat-sidebar,
  .chat-shell.embedded:not(.thread-open) .chat-main { display: none; }
  .chat-shell.embedded .chat-sidebar { width: 100%; border-right: 0; }
  .chat-shell.embedded .chat-sidebar .folder-tabs { display: flex; }
  .chat-shell.embedded .thread-header :global(.header-action-desktop) { display: none; }
  .chat-shell.embedded .chat-settings-menu .mobile-menu-only { display: flex; }
  .mobile-menu-only {
    display: none;
  }
  @media (max-width: 860px) {
    .mobile-app-menu { display: flex; flex: none; }
    .resize-handle {
      display: none;
    }
    .chat-sidebar {
      width: 100%;
      border-right: none;
    }
    .chat-shell.thread-open .chat-sidebar {
      display: none;
    }
    .chat-shell:not(.thread-open) .chat-main {
      display: none;
    }
    .header-action-desktop {
      display: none;
    }
    .mobile-menu-only {
      display: flex;
    }
  }
  .folder-tabs {
    display: flex;
    gap: var(--space-1);
    overflow-x: auto;
    padding-inline: 0.35rem 1rem;
    scrollbar-width: none;
    -ms-overflow-style: none;
    /* UI-audit: the hidden scrollbar left no hint there's more to scroll
       to -- the last tab just looked clipped mid-word. A fading edge
       (rather than a color overlay, which would need to match whatever
       background sits behind this in every context it's used) reads as
       "more content" regardless of theme/background. */
    -webkit-mask-image: linear-gradient(to right, black calc(100% - 24px), transparent 100%);
    mask-image: linear-gradient(to right, black calc(100% - 24px), transparent 100%);
  }
  .folder-tabs::-webkit-scrollbar {
    display: none;
  }
  .contact-row[data-sidebar-pinned] { cursor: grab; }
  .contact-row.drag-over {
    outline: 1px dashed var(--accent);
    outline-offset: -2px;
  }
  .sidebar-pin-icon {
    display: grid;
    place-items: center;
    flex: none;
    padding: 0.35rem;
    color: var(--text-dim);
    touch-action: none;
  }
  .folder-tab {
    flex-shrink: 0;
    background: transparent;
    border: 1px solid transparent;
    border-radius: var(--radius-sm) var(--radius-sm) 0 0;
    border-bottom: 2px solid transparent;
    padding: 0.55em 0.8em;
    font-size: 0.85rem;
    color: var(--text-dim);
  }
  .folder-tab:hover {
    background: var(--surface-2);
    border-color: transparent;
  }
  .folder-tab.active {
    background: transparent;
    color: var(--accent-bright);
    font-weight: 600;
    border-bottom-color: var(--accent-bright);
  }
  .conference-icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 2.75rem;
    height: 2.75rem;
    border-radius: var(--radius-round);
    background: var(--surface-3);
    color: var(--accent-bright);
    flex-shrink: 0;
  }
  .saved-icon {
    background: linear-gradient(180deg, var(--accent-bright), var(--accent));
    color: white;
  }
  .contact-list {
    display: flex;
    flex-direction: column;
  }
  .contact-row {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 3.9rem;
    padding: var(--space-2) var(--space-3);
    border: 1px solid transparent;
    border-radius: var(--radius-md);
    text-align: left;
    width: 100%;
    cursor: pointer;
  }
  .contact-row :global(.avatar-circle) { font-size: 2.75rem; }
  .contact-row :global(.avatar-letter),
  .thread-header-identity :global(.avatar-letter) { font-size: 0.43em; }
  .contact-row:hover { background: var(--surface-2); }
  .contact-row[aria-current="page"] {
    background: var(--accent-dim);
    border-color: color-mix(in srgb, var(--accent-bright) 35%, transparent);
  }
  .contact-row:focus-visible,
  .chat-list-search:focus-within {
    outline: 2px solid var(--accent-bright);
    outline-offset: -2px;
  }
  .contact-name {
    flex: 1;
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .bot-badge {
    flex-shrink: 0;
    font-size: 0.65rem;
    font-weight: 600;
    letter-spacing: 0.03em;
    padding: 0.05rem 0.35rem;
    border-radius: var(--radius-sm);
    background: var(--accent-dim);
    color: var(--accent);
  }
  .contact-info {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
  }
  .contact-info-top {
    display: flex;
    align-items: baseline;
    gap: var(--space-2);
  }
  .contact-time {
    font-size: 0.7rem;
    color: var(--text-dim);
    flex-shrink: 0;
  }
  .contact-preview {
    font-size: 0.82rem;
    color: var(--text-dim);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .remove-contact {
    width: 1.8rem;
    height: 1.8rem;
    flex-shrink: 0;
  }
  .add-contact {
    gap: var(--space-2);
  }
  .chat-list-toolbar {
    position: relative;
    z-index: 8;
    flex-shrink: 0;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
  }
  .chat-list-tools {
    min-height: 3.65rem;
    padding-inline: 0.55rem;
    gap: 0.4rem;
  }
  .chat-list-tools form {
    flex: 1;
    min-width: 0;
  }
  .chat-list-tools .list-actions > button {
    border-color: transparent;
  }
  .chat-list-search {
    display: flex;
    align-items: center;
    flex: 1;
    min-width: 0;
    gap: var(--space-2);
    padding-inline: var(--space-3);
    min-height: 2.35rem;
    border-radius: var(--radius-round);
    background: var(--surface-2);
    color: var(--text-dim);
  }
  .chat-list-search input {
    min-width: 0;
    width: 100%;
    padding: 0.5rem 0;
    border: 0;
    outline: 0;
    color: var(--text);
    background: transparent;
  }
  .search-box {
    margin-bottom: var(--space-1);
  }
  .thread {
    display: flex;
    flex-direction: column;
    height: 100%;
  }
  .thread-header {
    min-height: 3.65rem;
    padding: 0.35rem clamp(0.45rem, 1.5vw, 0.85rem);
    border-bottom: 1px solid var(--border);
    background: var(--surface);
    gap: clamp(0.25rem, 1vw, 0.6rem);
    flex-shrink: 0;
  }
  .thread-header .contact-name { font-weight: 600; }
  .thread-header .conference-icon { width: 2.4rem; height: 2.4rem; }
  .thread-header .chat-thread-back { width: 2rem; height: 2.5rem; }
  .thread-header-identity :global(.avatar-circle) { font-size: 2.4rem; }
  .thread-header :global(.icon-btn.ghost:not(.primary):not(.danger)) { border-color: transparent; }
  .thread-header :global(.icon-btn.ghost:focus-visible) { outline: 2px solid var(--accent-bright); }
  .secret-status { display: flex; align-items: center; gap: 0.2rem; color: var(--accent-bright); }
  .thread-header-identity {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    cursor: pointer;
    flex: 1;
    min-width: 0;
  }
  .thread-header-text {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .contact-name-row {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  /* Telegram-style presence subtitle: a text line under the name, not a dot
     on the avatar (online-status spec) -- reuses the same muted tone as
     .profile-username in ProfileViewerModal rather than a hardcoded color. */
  .presence-status {
    font-size: 0.75rem;
    color: var(--text-dim);
    line-height: 1.2;
  }
  .add-contact-banner {
    align-items: center;
    gap: var(--space-2);
    padding: 0.5rem 1rem;
    border-bottom: 1px solid var(--border);
    background: var(--surface-2);
    flex-shrink: 0;
  }
  .add-contact-banner span {
    flex: 1;
    font-size: 0.85rem;
    color: var(--text-dim);
  }
  .select-count {
    flex: 1;
    font-weight: 600;
  }
  /* Message multi-select needs a tick mark, not the app-wide iOS-toggle
     checkbox style (app.css) -- override appearance/::before entirely. */
  .message-select-checkbox {
    align-self: center;
    width: 1.25rem;
    height: 1.25rem;
    flex-shrink: 0;
    border-radius: 50%;
    background: var(--surface-2);
    border: 2px solid var(--border);
    position: relative;
  }
  .message-select-checkbox::before {
    content: none;
  }
  .message-select-checkbox:checked {
    background: var(--accent);
    border-color: var(--accent);
  }
  .message-select-checkbox:checked::after {
    content: '';
    position: absolute;
    left: 50%;
    top: 44%;
    width: 0.32rem;
    height: 0.58rem;
    border: solid white;
    border-width: 0 2px 2px 0;
    transform: translate(-50%, -50%) rotate(45deg);
  }
  .message-row.selectable {
    cursor: pointer;
  }
  .thread-search-bar {
    align-items: center;
    gap: var(--space-2);
    padding: 0.4rem 0.75rem;
    border-bottom: 1px solid var(--border);
    flex-shrink: 0;
  }
  .thread-search-bar input {
    flex: 1;
    background: transparent;
    border: none;
    padding: 0.2rem 0;
    font: inherit;
    color: inherit;
  }
  .thread-search-bar input:focus {
    outline: none;
  }
  .thread-search-count {
    font-size: 0.75rem;
    color: var(--text-dim);
    flex-shrink: 0;
  }
  .thread-search-prev :global(svg) {
    transform: rotate(180deg);
  }
  .pinned-bar {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.25rem 1rem;
    border-bottom: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--accent-bright);
    flex-shrink: 0;
  }
  .pinned-bar-jump {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.3rem 0.5rem;
    border: 0;
    border-left: 2px solid var(--accent);
    border-radius: var(--radius-sm);
    background: transparent;
    text-align: left;
  }
  .pinned-bar-jump:hover { background: var(--surface-3); }
  .pinned-bar-description {
    display: grid;
    gap: 0.1rem;
    min-width: 0;
  }
  .pinned-bar-title {
    font-size: 0.75rem;
    font-weight: 600;
    color: var(--accent-bright);
  }
  .pinned-bar-text {
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.85rem;
  }
  .pinned-bar-count {
    font-size: 0.75rem;
    color: var(--text-dim);
    flex-shrink: 0;
  }
  .pinned-bar-list-btn {
    flex-shrink: 0;
  }
  .pinned-list {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .sidebar-panel-header {
    align-items: center;
    gap: var(--space-2);
  }
  .sidebar-panel-header h1 {
    font-size: 1.1rem;
  }
  .archive-header { justify-content: flex-start; padding-inline: .65rem; }
  .archive-header h1 { margin: 0; }
  .pinned-list-item {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.5rem 0.6rem;
    border-radius: var(--radius-sm);
    background: none;
    border: none;
    width: 100%;
    text-align: left;
    cursor: pointer;
    color: var(--accent-bright);
  }
  .pinned-list-item span {
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.85rem;
  }
  .pinned-list-item:hover {
    background: var(--surface-2);
  }
  .quote-selection-button { position: fixed; z-index: 20; background: var(--surface-2); }
  .search-filters { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .35rem; padding: .5rem; }
  .search-filters label { min-width: 0; display: grid; gap: .15rem; font-size: .75rem; }
  .search-filters input, .search-filters select { width: 100%; min-width: 0; }
  .contact-row[data-context-chat] { touch-action: pan-y; }
  [data-chat-avatar] { display: flex; flex: none; }
  .chat-peek { width: min(27rem, 92vw); max-height: 82dvh; }
  .chat-peek .row { justify-content: space-between; }
  .peek-messages { overflow: auto; overflow-wrap: anywhere; }
  .peek-messages p { margin: .45rem 0; }
  .latest-overlay {
    height: 0;
    z-index: 3;
    align-self: flex-end;
    margin-right: 1rem;
    transform: translateY(-3.1rem);
  }
  .latest-button { position: relative; border-radius: 50%; width: 2.6rem; height: 2.6rem; background: var(--surface-2); }
  .latest-button .badge { position: absolute; top: -.5rem; right: -.4rem; }
  .unread-divider span { color: var(--accent-bright); }
  .messages {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 0.9rem max(0.65rem, calc((100% - var(--conversation-width)) / 2));
    display: flex;
    flex-direction: column;
    gap: 0.65rem;
  }
  .chat-bg-dots {
    background-image: radial-gradient(color-mix(in srgb, var(--accent) 25%, transparent) 1.5px, transparent 1.5px);
    background-size: 22px 22px;
  }
  .chat-bg-grid {
    background-image:
      linear-gradient(color-mix(in srgb, var(--accent) 12%, transparent) 1px, transparent 1px),
      linear-gradient(90deg, color-mix(in srgb, var(--accent) 12%, transparent) 1px, transparent 1px);
    background-size: 28px 28px;
  }
  .chat-bg-waves {
    background-image: repeating-radial-gradient(
      circle at 0 0,
      transparent 0,
      color-mix(in srgb, var(--accent) 8%, transparent) 40px
    );
    background-size: 56px 56px;
  }
  .chat-bg-custom {
    background-size: cover;
    background-position: center;
    background-repeat: no-repeat;
  }
  .date-divider {
    display: flex;
    justify-content: center;
    margin: var(--space-2) 0;
  }
  .date-divider span {
    font-size: 0.75rem;
    color: var(--text-dim);
    background: var(--surface-2);
    border-radius: var(--radius-round);
    padding: 0.25em 0.9em;
  }
  .system-message {
    display: flex;
    justify-content: center;
    margin: var(--space-1) 0;
    border-radius: var(--radius-sm);
  }
  .system-message span {
    font-size: 0.75rem;
    color: var(--text-dim);
    text-align: center;
    padding: 0.25em 0.9em;
  }
  .system-message.service-notice span { white-space: pre-line; }
  .message-group {
    display: flex;
    align-items: flex-end;
    gap: var(--space-2);
    max-width: 85%;
  }
  .message-group.own {
    align-self: flex-end;
    flex-direction: row-reverse;
    max-width: 75%;
  }
  .message-group :global(.avatar-circle) {
    font-size: 1.8rem;
    flex-shrink: 0;
  }
  .bubbles {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    min-width: 0;
  }
  .message-row {
    display: flex;
    align-items: flex-end;
    gap: 0.15rem;
    touch-action: pan-y;
  }
  .message-row:not(.swiping) {
    transition: transform 0.15s ease-out;
  }
  .message-row.own {
    flex-direction: row-reverse;
  }
  .message {
    position: relative;
    padding: 0.45rem 0.8rem;
    border-radius: var(--radius-lg);
    background: var(--surface-2);
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
    word-break: break-word;
  }
  .message-row.own .message {
    background: color-mix(in srgb, var(--accent) 27%, var(--surface));
    color: var(--text);
  }
  .message.tail {
    border-bottom-left-radius: 0.3rem;
  }
  .message-row.own .message.tail {
    border-bottom-left-radius: var(--radius-lg);
    border-bottom-right-radius: 0.3rem;
  }
  .message.emoji-bubble-1,
  .message.emoji-bubble-few,
  .message.bare-bubble {
    background: none;
    padding: 0.1rem 0;
  }
  .message-row.own .message.emoji-bubble-1,
  .message-row.own .message.emoji-bubble-few,
  .message-row.own .message.bare-bubble {
    background: none;
    color: inherit;
  }
  .message-text {
    font-size: var(--message-font-size, 0.95rem);
  }
  .message-text.emoji-1 {
    font-size: 3.6rem;
    line-height: 1.15;
  }
  .message-text.emoji-few {
    font-size: 2.4rem;
    line-height: 1.2;
  }
  .message-text :global(a) {
    color: inherit;
    text-decoration: underline;
  }
  .message-text :global(code) {
    background: rgba(0, 0, 0, 0.2);
    border-radius: 3px;
    padding: 0.1em 0.35em;
    font-size: 0.9em;
  }
  .message-time {
    font-size: 0.7rem;
    color: var(--text-dim);
    align-self: flex-end;
    display: flex;
    align-items: center;
    gap: 0.35em;
  }
  .message-row.own .message-time {
    color: rgba(255, 255, 255, 0.75);
  }
  .edited-label {
    font-style: italic;
    opacity: 0.8;
  }
  .forwarded-label {
    display: flex;
    align-items: center;
    gap: 0.3rem;
    font-size: 0.75rem;
    font-style: italic;
    opacity: 0.8;
  }
  .message.search-hit {
    outline: 2px solid var(--accent-bright);
    outline-offset: 2px;
  }
  :global(.search-term-highlight) {
    background: color-mix(in srgb, var(--accent-bright) 55%, transparent);
    color: inherit;
    border-radius: 0.15em;
    padding: 0 0.1em;
  }
  :global(.spoiler) {
    border-radius: 0.2em;
    cursor: pointer;
    transition: color 120ms ease, background-color 120ms ease;
    background: currentColor;
    color: transparent;
  }
  :global(.spoiler)::selection {
    background: var(--accent);
  }
  :global(.spoiler.revealed) {
    background: color-mix(in srgb, var(--accent) 18%, transparent);
    color: inherit;
    cursor: text;
  }
  .message.jump-highlight,
  .system-message.jump-highlight {
    animation: jump-flash 2s ease-out;
  }
  @keyframes jump-flash {
    0%, 30% { background: color-mix(in srgb, var(--accent) 35%, transparent); }
    100% { background: transparent; }
  }
  .sensitive-mask {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.3rem 0.1rem;
    font-size: 0.85rem;
    font-style: italic;
    opacity: 0.85;
    cursor: pointer;
  }
  .view-once-lock {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.3rem;
    width: 9rem;
    height: 9rem;
    border-radius: var(--radius-md);
    background: var(--surface-3);
    color: #f5793a;
    font-size: 0.75rem;
    text-align: center;
    cursor: pointer;
  }
  .view-once-badge {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    align-self: flex-start;
    font-size: 0.7rem;
    color: #f5793a;
    background: color-mix(in srgb, #f5793a 15%, transparent);
    border-radius: var(--radius-round);
    padding: 0.1rem 0.5rem;
    margin-bottom: 0.25rem;
  }
  /* 1: hold (mobile) / right-click (desktop) menu on the Send button --
     replaces the old always-visible lock/flame toolbar icons. */
  .send-btn-wrap {
    position: relative;
  }
  .send-options-popover {
    position: absolute;
    bottom: 100%;
    right: 0;
    margin-bottom: 0.4rem;
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
    padding: 0.35rem;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-md);
    white-space: nowrap;
    z-index: 10;
  }
  .send-option-row {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    background: none;
    border: none;
    padding: 0.5rem 0.6rem;
    border-radius: var(--radius-sm);
    font-size: 0.85rem;
    color: var(--text);
    cursor: pointer;
    text-align: left;
  }
  .send-option-row:hover {
    background: var(--surface-3);
  }
  .send-option-row.active {
    color: var(--accent);
  }
  /* .view-once-config is also used standalone elsewhere (absolute-
     positioned popup); nested here it should just flow with the rest of
     the send-options-popover instead of floating a second time. */
  .send-options-popover .view-once-config {
    position: static;
    margin: 0;
    padding: 0.3rem 0.6rem 0.1rem;
    background: none;
    border: none;
    box-shadow: none;
  }
  .emoji-picker-trigger {
    position: relative;
  }
  .emoji-picker-popover {
    position: absolute;
    bottom: 100%;
    left: 0;
    width: min(20rem, calc(100vw - 1.5rem));
    height: min(24rem, 62dvh);
    z-index: 10;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-lg);
    overflow: hidden;
  }
  .pinned-media-panel {
    box-sizing: border-box;
    flex: 0 0 19.5rem;
    height: 100%;
    min-width: 0;
    border-left: 1px solid var(--border);
  }
  .chat-shell { position: relative; }
  @media (max-width: 1060px) {
    .pinned-media-panel {
      position: absolute;
      inset: auto 0 0 auto;
      z-index: 31;
      width: min(21rem, 100%);
      height: min(27rem, 65dvh);
      border: 1px solid var(--border);
      border-radius: var(--radius-md) var(--radius-md) 0 0;
      overflow: hidden;
      box-shadow: var(--shadow-lg);
    }
  }
  .chat-shell.embedded .pinned-media-panel {
    position: absolute;
    inset: auto 0 0 auto;
    z-index: 31;
    width: min(21rem, 100%);
    height: min(27rem, 65dvh);
  }
  .animated-chat-emoji { display: none; }
  .animated-chat-emoji img { display: block; object-fit: contain; }
  @media (prefers-reduced-motion: no-preference) {
    .animated-chat-emoji { display: inline-block; vertical-align: middle; }
    .static-chat-emoji { display: none; }
  }
  .view-once-config {
    position: absolute;
    bottom: 100%;
    right: 0;
    margin-bottom: 0.4rem;
    display: flex;
    flex-direction: column;
    gap: 0.4rem;
    padding: 0.6rem;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-md);
    white-space: nowrap;
    z-index: 10;
  }
  .view-once-config label {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    font-size: 0.8rem;
  }
  .view-once-config input {
    width: 4rem;
  }
  .reply-quote {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.25rem 0.5rem;
    margin-bottom: 0.2rem;
    border-left: 2px solid var(--accent-bright);
    background: color-mix(in srgb, currentColor 8%, transparent);
    border-radius: 0.3rem;
    cursor: pointer;
    max-width: 100%;
  }
  .reply-quote-body {
    display: flex;
    flex-direction: column;
    gap: 0.05rem;
    min-width: 0;
  }
  .reply-quote-thumb {
    flex-shrink: 0;
    width: 30px;
    height: 30px;
    overflow: hidden;
    border-radius: 0.25rem;
    background: var(--surface-3);
    pointer-events: none;
  }
  .reply-quote-thumb :global(.attachment-preview) {
    height: 100%;
  }
  .reply-quote-thumb :global(img),
  .reply-quote-thumb :global(video) {
    width: 100%;
    height: 100%;
    max-height: none !important;
    object-fit: cover;
  }
  .reply-quote-from {
    font-size: 0.75rem;
    font-weight: 600;
    color: var(--accent-bright);
  }
  .message-row.own .reply-quote-from {
    color: inherit;
    opacity: 0.9;
  }
  .reply-quote-text {
    font-size: 0.8rem;
    opacity: 0.85;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .reply-quote-missing {
    font-size: 0.8rem;
    opacity: 0.6;
    font-style: italic;
    cursor: default;
  }
  .quick-reactions {
    display: flex;
    justify-content: space-between;
    gap: 0.1rem;
    padding: 0.2rem 0.3rem 0.4rem;
    border-bottom: 1px solid var(--border);
    margin-bottom: 0.25rem;
  }
  .quick-reaction-btn {
    background: transparent;
    border: none;
    border-radius: var(--radius-round);
    font-size: 1.2rem;
    line-height: 1;
    padding: 0.25rem;
    cursor: pointer;
  }
  .quick-reaction-btn:hover,
  .quick-reaction-btn.active {
    background: var(--surface-3);
  }
  .reaction-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem;
    margin-top: 0.15rem;
  }
  .reaction-pills.own {
    justify-content: flex-end;
  }
  /* UI-audit: was background:none/border:none/padding:0 -- a bare emoji+
     count floating next to the bubble with nothing tying it visually to
     the message, despite the class name implying a pill/badge. */
  .reaction-pill {
    display: inline-flex;
    align-items: center;
    gap: 0.2rem;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-round);
    padding: 0.1rem 0.45rem;
    font-size: 0.85rem;
    line-height: 1.3;
    cursor: pointer;
    color: var(--text-dim);
  }
  .reaction-pill.active {
    background: color-mix(in srgb, var(--accent-bright) 18%, var(--surface-2));
    border-color: var(--accent-bright);
    color: var(--accent-bright);
  }
  .forward-name-row {
    justify-content: space-between;
    gap: var(--space-3);
  }
  .forward-target-list {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    max-height: 280px;
    overflow-y: auto;
  }
  .forward-target-row {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.5rem 0.6rem;
    border-radius: var(--radius-sm);
    cursor: pointer;
  }
  .forward-target-row:hover {
    background: var(--surface-2);
  }
  .forward-target-label {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .message-hover-actions {
    position: relative;
    flex-shrink: 0;
    align-self: flex-end;
    margin-bottom: 0.2rem;
  }
  .message-more {
    width: 1.6rem;
    height: 1.6rem;
    min-width: 1.6rem;
    background: transparent;
    border-color: transparent;
    opacity: 0.4;
    transition: opacity 0.12s;
  }
  .message-row:hover .message-more,
  .message-hover-actions.open .message-more {
    opacity: 1;
  }
  .message-menu {
    top: auto;
    bottom: calc(100% + 0.3rem);
    left: auto;
    right: 0;
    min-width: 160px;
    max-width: calc(100vw - 2rem);
  }
  .message-menu.open-down {
    top: calc(100% + 0.3rem);
    bottom: auto;
  }
  .dropdown-menu button.danger {
    color: var(--danger);
    background: transparent;
  }
  .dropdown-menu button.danger:hover {
    background: color-mix(in srgb, var(--danger) 15%, transparent);
  }
  .call-link {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    color: inherit;
    font-weight: 600;
    text-decoration: underline;
  }
  .album-grid {
    display: grid;
    grid-template-columns: repeat(2, 1fr);
    gap: 2px;
    width: 260px;
    max-width: 100%;
    border-radius: var(--radius-sm);
    overflow: hidden;
    position: relative;
  }
  .album-spoiler-wrap {
    position: relative;
    overflow: hidden;
    border-radius: inherit;
    --obscure-radius: 24px;
  }
  .spoiler-media-hint {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    border: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.3rem;
    color: white;
    background: rgba(0, 0, 0, 0.35);
    font-size: 0.75rem;
    text-align: center;
    padding: 0.5rem;
  }
  .album-grid.single {
    width: auto;
    grid-template-columns: 1fr;
  }
  .album-grid:not(.single) :global(img),
  .album-grid:not(.single) :global(video) {
    width: 100%;
    height: 130px;
    max-height: none;
    object-fit: cover;
    border-radius: 0;
    display: block;
  }
  .attach-tray {
    display: flex;
    gap: var(--space-2);
    padding: 0.6rem 0.75rem 0;
    overflow-x: auto;
    flex-shrink: 0;
  }
  .attach-tray.sending {
    opacity: 0.6;
    pointer-events: none;
  }
  .attach-tray-item {
    position: relative;
    flex-shrink: 0;
    width: 112px;
    display: flex;
    flex-direction: column;
    border-radius: var(--radius-md);
    overflow: hidden;
    background: var(--surface-2);
    border: 1px solid var(--border);
    cursor: grab;
    transition:
      border-color 0.12s,
      transform 0.12s;
  }
  .attach-tray-item:active {
    cursor: grabbing;
  }
  .attach-tray-item.drag-over {
    border-color: var(--accent);
    transform: scale(1.04);
  }
  .attach-tray-item.dragging {
    position: relative;
    z-index: 5;
    transform: scale(1.08);
    box-shadow: var(--shadow-md);
    opacity: 0.95;
  }
  .attach-tray-remove,
  .attach-tray-edit {
    position: absolute;
    top: 0.2rem;
    width: 1.3rem;
    height: 1.3rem;
    min-width: 1.3rem;
    padding: 0;
    background: rgba(0, 0, 0, 0.45);
    border-color: transparent;
    color: white;
  }
  .attach-tray-remove {
    right: 0.2rem;
  }
  .attach-tray-edit {
    left: 0.2rem;
  }
  .attach-tray-item img,
  .attach-tray-item video {
    width: 100%;
    height: 96px;
    object-fit: cover;
    display: block;
  }
  .attach-tray-generic {
    width: 100%;
    height: 96px;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.2rem;
    padding: 0.2rem;
    font-size: 0.6rem;
    text-align: center;
  }
  .attach-tray-generic span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 100%;
  }
  .attach-tray-spinner {
    align-self: center;
    flex-shrink: 0;
  }
  .selection-toolbar {
    position: fixed;
    transform: translate(-50%, calc(-100% - 10px));
    display: flex;
    gap: 2px;
    background: var(--surface-3);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 0.25rem;
    box-shadow: var(--shadow-lg);
    z-index: 60;
    animation: selection-toolbar-in 0.1s ease-out;
  }
  @keyframes selection-toolbar-in {
    from {
      opacity: 0;
      transform: translate(-50%, calc(-100% - 4px)) scale(0.92);
    }
    to {
      opacity: 1;
      transform: translate(-50%, calc(-100% - 10px)) scale(1);
    }
  }
  .selection-toolbar button {
    width: 2rem;
    height: 2rem;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: transparent;
    border: none;
    border-radius: var(--radius-sm);
    color: var(--text);
  }
  .selection-toolbar button:hover {
    background: var(--surface-2);
  }
  .composer {
    position: relative;
    display: flex;
    align-items: flex-end;
    gap: var(--space-2);
    width: min(100%, calc(var(--conversation-width) + 1.3rem));
    margin-inline: auto;
    padding: 0.35rem 0.65rem max(0.65rem, env(safe-area-inset-bottom));
    flex-shrink: 0;
  }
  .composer-input {
    display: flex;
    align-items: flex-end;
    flex: 1;
    min-width: 0;
    gap: 0.15rem;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 1.15rem;
    padding-inline: 0.15rem;
  }
  .composer-input:focus-within { border-color: var(--accent); }
  .composer-input .icon-btn.ghost {
    border-color: transparent;
    color: var(--text-dim);
  }
  .record-btn-wrap .icon-btn { background: var(--surface); }
  .record-btn-wrap .record-hold { touch-action: none; }
  /* MiniAudioPlayer (a voice message playing in the background) is a
     fixed bar pinned to the viewport bottom -- without this the composer,
     which is otherwise just the last item in a normal flex column, would
     sit underneath it and lose its bottom portion, most noticeably the
     send button, on the single-pane mobile layout where every pixel at
     the bottom of the screen is already spoken for. */
  .composer.above-mini-player {
    margin-bottom: 3.25rem;
  }
  .emoji-suggestions {
    position: absolute;
    bottom: 100%;
    left: 0.75rem;
    display: flex;
    gap: 0.2rem;
    padding: 0.35rem;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-md);
    margin-bottom: 0.3rem;
  }
  .emoji-suggestion-btn {
    background: transparent;
    border: none;
    font-size: 1.4rem;
    line-height: 1;
    padding: 0.25rem;
    border-radius: var(--radius-sm);
    cursor: pointer;
  }
  .emoji-suggestion-btn:hover {
    background: var(--surface-3);
  }
  .composer textarea {
    flex: 1;
    min-width: 0;
    resize: none;
    max-height: 160px;
    background: transparent;
    border: 0;
    min-height: 2.65rem;
    padding: 0.65rem 0.1rem 0.5rem;
    font: inherit;
    color: inherit;
    line-height: 1.4;
    scrollbar-width: none;
    -ms-overflow-style: none;
  }
  .composer textarea::-webkit-scrollbar {
    display: none;
  }
  .composer textarea:focus {
    outline: none;
  }
  .composer-error {
    padding: 0 1rem;
  }
  .composer-readonly-hint {
    padding: 0.75rem 1rem;
    text-align: center;
  }
  .attach-menu {
    position: relative;
  }
  .composer .dropdown-menu.up {
    top: auto;
    bottom: calc(100% + var(--space-2));
    right: 0;
    max-height: min(23rem, 60dvh);
    overflow: auto;
    overscroll-behavior: contain;
  }
  .record-bar .video-camera-picker .dropdown-menu.up { left: 0; right: auto; }
  .attachment-media, .attachment-actions { display: flex; flex-direction: column; gap: var(--space-1); }
  .attachment-panel .attachment-close { display: none; }
  @media (max-width: 860px) and (pointer: coarse) {
    .composer .dropdown-menu.attachment-panel {
      position: fixed;
      inset: auto 0 0;
      z-index: 90;
      max-height: min(24rem, 72dvh);
      padding: 0.5rem max(0.5rem, env(safe-area-inset-right)) max(0.65rem, env(safe-area-inset-bottom)) max(0.5rem, env(safe-area-inset-left));
      border-radius: var(--radius-lg) var(--radius-lg) 0 0;
    }
    .attachment-panel .attachment-close { display: grid; align-self: flex-end; width: 44px; height: 44px; }
    .attachment-panel .attachment-media { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); }
    .attachment-media button {
      display: flex;
      flex-direction: column;
      justify-content: center;
      min-height: clamp(4rem, 21dvh, 7rem);
      background: var(--surface-2);
      border-radius: var(--radius-md);
    }
    .attachment-panel .attachment-actions { flex-direction: row; overflow-x: auto; border-top: 1px solid var(--border); }
    .attachment-actions button { flex: 1 0 auto; width: auto; flex-direction: column; min-height: 50px; font-size: 0.78rem; }
  }
  .record-bar {
    flex: 1;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 2.65rem;
  }
  .record-btn-wrap {
    display: flex;
    gap: var(--space-1);
    position: relative;
  }
  .record-lock-hint {
    position: absolute;
    bottom: 100%;
    left: 50%;
    translate: -50% 0;
    margin-bottom: 0.4rem;
    width: 1.8rem;
    height: 1.8rem;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: var(--radius-round);
    background: var(--surface-2);
    border: 1px solid var(--border);
    color: var(--accent);
    pointer-events: none;
  }
  .icon-btn.recording-active {
    color: #e5484d;
  }
  .record-dot {
    width: 0.7rem;
    height: 0.7rem;
    border-radius: var(--radius-round);
    background: #e5484d;
    animation: record-pulse 1.2s ease-in-out infinite;
  }
  @keyframes record-pulse {
    0%, 100% { opacity: 1; }
    50% { opacity: 0.3; }
  }
  .record-draft { padding: 0.35rem 0.7rem; }
  .record-draft > span { flex: 1; }
  .record-draft-preview { position: relative; flex: none; width: clamp(5.5rem, 24vw, 8rem); aspect-ratio: 1; }
  .record-draft-preview video { display: block; width: 100%; height: 100%; object-fit: cover; border-radius: 50%; background: var(--surface-2); }
  .record-draft-preview video.custom-contour { border-radius: 0; }
  .record-draft-preview button { position: absolute; inset: 50% auto auto 50%; translate: -50% -50%; color: white; background: #000a; border: 0; }
  .record-dot.paused { animation: none; opacity: 0.45; }
  .record-time {
    font-variant-numeric: tabular-nums;
    opacity: 0.85;
  }
  .record-visualizer {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 2px;
    height: 1.6rem;
    min-width: 0;
  }
  .record-visualizer-bar {
    flex: 1;
    min-width: 2px;
    max-width: 4px;
    border-radius: var(--radius-round);
    background: var(--accent);
    transition: height 80ms ease-out;
  }
  .composer.video-note-recording { position: relative; z-index: 81; background: var(--surface); }
  .camera-permission-hint { min-width: 12rem; margin: 0; padding: 0.55rem; }
  .record-preview-overlay {
    position: fixed;
    inset: 0;
    z-index: 80;
    display: flex;
    align-items: center;
    justify-content: center;
    background: rgba(0, 0, 0, 0.55);
    pointer-events: none;
  }
  .record-preview-large {
    width: min(68vw, 56dvh, 22rem);
    height: min(68vw, 56dvh, 22rem);
    border-radius: var(--radius-round);
    object-fit: cover;
    box-shadow: var(--shadow-lg);
  }
  .record-preview-large.mirrored-camera { transform: scaleX(-1); }
  .record-preview-large.custom-contour { border-radius: 0; box-shadow: none; }
  .poll-modal {
    width: min(400px, 92vw);
  }
  .poll-option-row {
    align-items: center;
    gap: var(--space-2);
    margin-bottom: var(--space-1);
  }
  .poll-option-row input {
    flex: 1;
  }
  .poll-multiple-toggle {
    align-items: center;
    gap: var(--space-2);
    font-size: 0.9rem;
  }
  .checklist-add { display: flex; align-items: center; justify-content: center; gap: 0.3rem; }
  .interactive-option { display: flex; align-items: center; gap: 0.3rem; }
  .interactive-option > button { min-width: 0; flex: 1; }
  .interactive-option > button:disabled { opacity: 0.83; }
  .poll-card {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    min-width: 14rem;
    max-width: 20rem;
  }
  .poll-question {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    font-weight: 600;
  }
  .poll-option {
    position: relative;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    padding: 0.45rem 0.7rem;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface-3);
    color: inherit;
    cursor: pointer;
    overflow: hidden;
    text-align: left;
  }
  .poll-option.voted {
    border-color: var(--accent);
  }
  .poll-option-fill {
    position: absolute;
    inset: 0;
    background: var(--accent-dim);
    z-index: 0;
    transition: width 0.2s ease;
  }
  .poll-option-label,
  .poll-option-pct {
    position: relative;
    z-index: 1;
  }
  .poll-option-pct {
    flex-shrink: 0;
    font-size: 0.8rem;
    opacity: 0.8;
  }
  .poll-meta {
    font-size: 0.75rem;
    opacity: 0.65;
  }
  .checklist-item {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.35rem 0.2rem;
    border: none;
    background: transparent;
    color: inherit;
    cursor: pointer;
    text-align: left;
  }
  .checklist-box {
    flex-shrink: 0;
    width: 1.1rem;
    height: 1.1rem;
    border-radius: 0.3rem;
    border: 1.5px solid var(--border);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .checklist-item.checked .checklist-box {
    background: var(--accent);
    border-color: var(--accent);
    color: white;
  }
  .checklist-item.checked .checklist-label {
    text-decoration: line-through;
    opacity: 0.65;
  }
  .checklist-label {
    flex: 1;
  }

  .location-card {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.6rem 0.8rem;
    border-radius: var(--radius-sm);
    background: var(--surface-3);
    border: none;
    color: inherit;
    text-decoration: none;
    text-align: left;
    min-width: 12rem;
    cursor: pointer;
    font: inherit;
  }
  .location-thumb {
    width: 2.6rem;
    height: 2.6rem;
    border-radius: var(--radius-sm);
    overflow: hidden;
    flex-shrink: 0;
    pointer-events: none;
  }
  .location-info {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .location-title {
    font-weight: 500;
  }
  .location-coords {
    font-size: 0.75rem;
    opacity: 0.7;
  }
  .avatar-suggestion-card {
    display: flex;
    flex-direction: column;
    gap: 0.4rem;
    max-width: 12rem;
  }
  .avatar-suggestion-accept {
    font-size: 0.8rem;
  }
  .avatar-suggestion-sent-hint {
    text-align: center;
  }
  .location-stop-live {
    margin-top: 0.3rem;
    font-size: 0.75rem;
    padding: 0.2rem 0.5rem;
    color: var(--danger);
  }
  .chat-menu {
    position: relative;
  }
  .chat-settings-menu {
    top: auto;
    bottom: auto;
    right: 0;
    left: auto;
    white-space: nowrap;
    min-width: 220px;
    max-width: calc(100vw - 2rem);
  }
  .members-menu {
    position: relative;
  }
  .members-dropdown {
    top: auto;
    bottom: auto;
    right: 0;
    left: auto;
    min-width: 220px;
    max-width: calc(100vw - 2rem);
  }
  .members-hint {
    padding: 0.3rem 0.5rem;
  }
  .member-row {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.3rem 0.5rem;
  }
  .member-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.85rem;
  }
  .member-add {
    display: flex;
    gap: var(--space-1);
    padding: 0.3rem 0.5rem;
    border-top: 1px solid var(--border);
    margin-top: 0.25rem;
  }
  .member-add input {
    flex: 1;
    padding: 0.4em 0.6em;
    font-size: 0.85rem;
  }
  .rename-btn {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    width: 100%;
    padding: 0.4rem 0.5rem;
    background: transparent;
    font-size: 0.85rem;
  }
  .rename-btn:hover {
    background: var(--surface-2);
  }
  .auto-delete-row {
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
    padding: 0.5rem 0.75rem;
    font-size: 0.85rem;
    color: var(--text-dim);
    border-bottom: 1px solid var(--border);
    margin-bottom: 0.25rem;
  }
  .auto-delete-row select {
    width: 100%;
  }
  .custom-auto-delete {
    display: flex;
    flex-direction: column;
    gap: 0.4rem;
    padding: 0.4rem 0.75rem 0.6rem;
    border-bottom: 1px solid var(--border);
    margin-bottom: 0.25rem;
  }
  .custom-auto-delete-fields {
    gap: var(--space-2);
  }
  .custom-auto-delete-fields label {
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
    font-size: 0.75rem;
    color: var(--text-dim);
  }
  .custom-auto-delete-fields input {
    width: 3.5rem;
  }
  .auto-delete-flame {
    display: inline-flex;
    color: #f5793a;
    animation: flame-pulse 1.6s ease-in-out infinite;
  }
  @keyframes flame-pulse {
    0%, 100% { opacity: 0.65; transform: scale(0.94); }
    50% { opacity: 1; transform: scale(1.08); }
  }
  .edit-bar {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.4rem 0.75rem;
    color: var(--accent-bright);
    font-size: 0.85rem;
  }
  .edit-bar span {
    flex: 1;
  }
  .reply-bar-text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .modal-actions {
    justify-content: flex-end;
    gap: var(--space-2);
  }
  .delete-scope-options {
    gap: 0.4rem;
  }
  .delete-scope-options label {
    align-items: center;
    gap: var(--space-2);
    cursor: pointer;
    font-size: 0.9rem;
  }
  .delete-scope-options input[type='radio'] {
    width: auto;
  }
  .group-member-picker {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    max-height: 220px;
    overflow-y: auto;
  }
  .group-member-option {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.35rem 0.5rem;
    border-radius: var(--radius-sm);
    cursor: pointer;
  }
  .group-member-option:hover {
    background: var(--surface-2);
  }
  .add-search-results {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    max-height: 220px;
    overflow-y: auto;
    margin-top: var(--space-1);
  }
  .add-search-result {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.35rem 0.5rem;
    border-radius: var(--radius-sm);
    background: none;
    border: none;
    width: 100%;
    text-align: left;
    cursor: pointer;
    color: inherit;
  }
  .add-search-result:hover {
    background: var(--surface-2);
  }
  .add-search-result-info {
    display: flex;
    flex-direction: column;
    min-width: 0;
    line-height: 1.25;
  }
  .add-search-result-name {
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .add-search-result-username {
    font-size: 0.8rem;
    opacity: 0.7;
  }
  /* Member picker is a multi-select, not a boolean toggle -- same tick-mark
     override as .message-select-checkbox instead of the app-wide iOS toggle. */
  .group-member-option input {
    width: 1.25rem;
    height: 1.25rem;
    flex-shrink: 0;
    border-radius: 50%;
    background: var(--surface-2);
    border: 2px solid var(--border);
    position: relative;
  }
  .group-member-option input::before {
    content: none;
  }
  .group-member-option input:checked {
    background: var(--accent);
    border-color: var(--accent);
  }
  .group-member-option input:checked::after {
    content: '';
    position: absolute;
    left: 50%;
    top: 44%;
    width: 0.32rem;
    height: 0.58rem;
    border: solid white;
    border-width: 0 2px 2px 0;
    transform: translate(-50%, -50%) rotate(45deg);
  }
</style>
