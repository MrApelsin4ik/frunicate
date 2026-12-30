<script lang="ts">
  import { contactOverrides } from '../lib/stores/contactOverrides.svelte'
  import { vaultStore } from '../lib/stores/vault.svelte'
  import { mutedChats } from '../lib/stores/mutedChats.svelte'
  import { resizeImageToDataUrl } from '../lib/imageResize'
  import { chatStore, type DecryptedMessage, type FileEnvelope } from '../lib/stores/chat.svelte'
  import { presenceStore } from '../lib/stores/presence.svelte'
  import { customFolders } from '../lib/stores/customFolders.svelte'
  import { profileShareLink } from '../lib/qr'
  import { api } from '../lib/api/client'
  import { router } from '../lib/stores/router.svelte'
  import { toastStore } from '../lib/stores/toast.svelte'
  import Avatar from './Avatar.svelte'
  import Icon from './Icon.svelte'
  import AttachmentBubble from './AttachmentBubble.svelte'
  import VaultUnlockModal from './VaultUnlockModal.svelte'

  let {
    username,
    displayName,
    avatar,
    avatars = [],
    bio = '',
    isBot = false,
    chatId,
    onClose,
    onSendSensitive,
    onWrite,
    onCall,
    onSearchChat,
    callsDisabled = false,
    selfMode = false,
  }: {
    username: string
    displayName: string
    avatar: string
    avatars?: string[]
    // Bio ("about me") -- plain text, rendered as-is via {bio} interpolation
    // below (never {@html}: it's user-controlled text from another account).
    bio?: string
    // Gates the "в сети" subtitle -- bots never open a chat WebSocket so
    // presenceStore would already say false for them, but the explicit flag
    // is the same belt-and-suspenders boundary ChatView's header uses.
    isBot?: boolean
    chatId?: number
    onClose: () => void
    // M: "send sensitive" straight from the profile panel -- optional since
    // this modal is also used from contexts with no composer to hand off to.
    onSendSensitive?: () => void
    // J1: Telegram-style compact action row under the name (Написать/
    // Позвонить/Видеозвонок/Поиск по чату) -- all four just hand off to
    // ChatView's own composer-focus/startCall/openThreadSearch, same as
    // onSendSensitive above. Optional for the same reason: this modal has
    // one caller today (ChatView), but nothing here should hard-require it.
    onWrite?: () => void
    onCall?: () => void
    onSearchChat?: () => void
    // Mirrors the chat header's own disabled={chatStore.isBlocked(...)} on
    // the call buttons -- passed in rather than recomputed here since
    // "blocked" is keyed by username and ChatView already has it derived.
    callsDisabled?: boolean
    // H: this is the viewer's own profile, shown via the Saved Messages
    // chat header -- no "add/remove contact" or nickname/override-avatar
    // affordances make sense pointed at yourself, so that whole section is
    // skipped and only the shared media/files/... tabs below it render.
    selfMode?: boolean
  } = $props()

  // Route through the same override-aware lookup the sidebar/thread header
  // use (ChatView's contactAvatarUrl) -- this modal was reading the raw
  // server `avatar` prop directly, so a contact with only a locally-set
  // override avatar (the common case pre-upload-feature) showed blank here
  // even though it rendered correctly everywhere else (L: profile avatar
  // not visible).
  const effectiveAvatar = $derived(contactOverrides.avatarFor(username, avatar))
  const gallery = $derived([effectiveAvatar, ...avatars].filter(Boolean))

  // selfMode is the viewer's own profile (Saved Messages header) -- showing
  // your own "в сети" is meaningless, so it's excluded same as bots.
  const showPresence = $derived(!selfMode && !isBot && presenceStore.isOnline(username))
  let index = $state(0)

  function prev() {
    if (gallery.length === 0) return
    index = (index - 1 + gallery.length) % gallery.length
  }
  function next() {
    if (gallery.length === 0) return
    index = (index + 1) % gallery.length
  }

  // AA: "имя/фамилия" fields -- kept on the same single local `nickname`
  // string contactOverrides already stores (no new storage shape), just
  // split into two inputs at the UI layer and rejoined with a space on
  // save. A nickname with more than one word keeps everything after the
  // first word as "last name" (e.g. "Иван Петрович Сидоров" round-trips as
  // first="Иван", last="Петрович Сидоров") rather than truncating it.
  const initialNickname = contactOverrides.overrides[username]?.nickname ?? ''
  const [initialFirst, ...initialRest] = initialNickname.split(' ')
  let nicknameFirst = $state(initialFirst ?? '')
  let nicknameLast = $state(initialRest.join(' '))

  function saveNickname() {
    const combined = [nicknameFirst.trim(), nicknameLast.trim()].filter(Boolean).join(' ')
    contactOverrides.setNickname(username, combined)
  }

  // AA: "suggest an avatar" -- sends the image as its own message
  // (chatStore.sendAvatarSuggestion), the recipient decides whether to
  // actually add it to their own avatars. Distinct from the override below,
  // which is a local-only, no-consent-needed "I'll just show it to myself"
  // swap.
  let suggestingAvatar = $state(false)

  // J1: this input used to live inline with a `<p class="error">` right
  // below it -- now it's a file-picker <label> inside the "⋮" dropdown,
  // which closes as soon as the file is picked (see moreMenuOpen resets
  // elsewhere), so an inline paragraph would never actually be seen. A
  // toast survives the menu closing.
  async function onSuggestAvatarChange(e: Event) {
    moreMenuOpen = false
    const file = (e.target as HTMLInputElement).files?.[0]
    if (!file || chatId == null) return
    suggestingAvatar = true
    try {
      await chatStore.sendAvatarSuggestion(chatId, file)
      toastStore.show({ title: 'Аватарка отправлена', body: `Предложена собеседнику @${username}` })
    } catch (err) {
      toastStore.show({ title: 'Не удалось отправить', body: err instanceof Error ? err.message : 'Ошибка' })
    } finally {
      suggestingAvatar = false
    }
  }

  async function onOverrideAvatarChange(e: Event) {
    moreMenuOpen = false
    const file = (e.target as HTMLInputElement).files?.[0]
    if (!file) return
    const dataUrl = await resizeImageToDataUrl(file, 128)
    contactOverrides.setAvatar(username, dataUrl)
    toastStore.show({ title: 'Аватарка обновлена', body: 'Видна только вам' })
  }

  function clearOverrideAvatar() {
    moreMenuOpen = false
    contactOverrides.setAvatar(username, undefined)
  }

  // Chats no longer imply being a contact (O) -- this modal is the other
  // explicit entry point for adding one (alongside the chat-header banner),
  // and now also where you remove one.
  const isContact = $derived(chatStore.contacts.some((c) => c.username === username))
  let addingContact = $state(false)
  let removeConfirmOpen = $state(false)
  let removingContact = $state(false)

  async function addAsContact() {
    if (addingContact) return
    addingContact = true
    try {
      await chatStore.addContact(username)
    } finally {
      addingContact = false
    }
  }

  async function confirmRemoveContact() {
    if (removingContact) return
    removingContact = true
    try {
      await chatStore.removeContact(username)
      removeConfirmOpen = false
    } finally {
      removingContact = false
    }
  }

  // ---- shared media/files/links/audio/music/other tabs (H3, M) ----
  // Derived from whatever's already decrypted in chatStore for this chat --
  // no dedicated endpoint, since for secret chats the server can't
  // enumerate attachments by type itself (see chat.svelte.ts).
  type Tab = 'media' | 'files' | 'links' | 'audio' | 'music' | 'location' | 'checklist' | 'poll' | 'sensitive' | 'groups'
  let activeTab = $state<Tab>('media')

  interface AttItem {
    message: DecryptedMessage
    file: FileEnvelope
  }
  interface LinkItem {
    message: DecryptedMessage
    url: string
  }

  const messages = $derived(chatId != null ? (chatStore.messagesByChat[chatId] ?? []).filter((m) => !m.viewOnce) : [])

  // M: "show photo/video" filter for the Медиа tab. J1: the toggles used to
  // sit as their own row directly under the tab strip, permanently visible
  // -- moved into a small "⋮" menu inside the Медиа tab itself (Telegram
  // puts this exact filter behind the tab's own overflow menu), freeing up
  // the vertical space the tab strip and shrunk avatar needed.
  let showPhotos = $state(true)
  let showVideos = $state(true)
  let mediaFilterMenuOpen = $state(false)
  let mediaFilterMenuRoot: HTMLDivElement | undefined = $state()

  const mediaItems = $derived.by((): AttItem[] => {
    const items: AttItem[] = []
    for (const m of messages) {
      for (const file of m.files ?? []) {
        if (file.kind === 'video-circle') continue
        if (showPhotos && file.mimeType.startsWith('image/')) items.push({ message: m, file })
        else if (showVideos && file.mimeType.startsWith('video/')) items.push({ message: m, file })
      }
    }
    return items.reverse()
  })

  const fileItems = $derived.by((): AttItem[] => {
    const items: AttItem[] = []
    for (const m of messages) {
      for (const file of m.files ?? []) {
        if (!file.mimeType.startsWith('image/') && !file.mimeType.startsWith('video/') && !file.mimeType.startsWith('audio/')) {
          items.push({ message: m, file })
        }
      }
    }
    return items.reverse()
  })

  // "Аудио" = voice messages and video-circles (both are you-recorded,
  // one-take talk); "Музыка" = everything else audio (forwarded tracks and
  // the like) -- previously all audio/* mime types were lumped into one
  // "Аудио" tab and video-circles weren't shown in ANY tab at all (excluded
  // from mediaItems by kind, but not audio/* mime so never matched here
  // either -- M: split + fixed the video-circle gap).
  const voiceItems = $derived.by((): AttItem[] => {
    const items: AttItem[] = []
    for (const m of messages) {
      for (const file of m.files ?? []) {
        if (file.kind === 'voice' || file.kind === 'video-circle') items.push({ message: m, file })
      }
    }
    return items.reverse()
  })

  const musicItems = $derived.by((): AttItem[] => {
    const items: AttItem[] = []
    for (const m of messages) {
      for (const file of m.files ?? []) {
        if (file.mimeType.startsWith('audio/') && file.kind !== 'voice') items.push({ message: m, file })
      }
    }
    return items.reverse()
  })

  // M/AA: geolocation/poll/checklist messages, missing from this panel
  // entirely before -- originally one combined "Прочее" list (summary line
  // only, same Опрос/Чеклист/Геопозиция format as the pinned-messages list);
  // AA split it into three separate tabs, one per type.
  interface OtherItem {
    message: DecryptedMessage
    summary: string
  }
  const locationItems = $derived.by((): OtherItem[] => {
    const items: OtherItem[] = []
    for (const m of messages) {
      if (m.location) items.push({ message: m, summary: `Геопозиция — ${m.location.lat.toFixed(4)}, ${m.location.lng.toFixed(4)}` })
    }
    return items.reverse()
  })
  const checklistItems = $derived.by((): OtherItem[] => {
    const items: OtherItem[] = []
    for (const m of messages) {
      if (m.checklist) items.push({ message: m, summary: `Чеклист — ${m.checklist.title}` })
    }
    return items.reverse()
  })
  const pollItems = $derived.by((): OtherItem[] => {
    const items: OtherItem[] = []
    for (const m of messages) {
      if (m.poll) items.push({ message: m, summary: `Опрос — ${m.poll.question}` })
    }
    return items.reverse()
  })

  const URL_RE = /https?:\/\/\S+/g

  const linkItems = $derived.by((): LinkItem[] => {
    const items: LinkItem[] = []
    for (const m of messages) {
      if (m.files || m.poll || m.checklist || m.location) continue
      const matches = m.text.match(URL_RE)
      if (matches) for (const url of matches) items.push({ message: m, url })
    }
    return items.reverse()
  })

  // D.2: sensitive messages (text or file, see chat.svelte.ts) shown as
  // their own vault-gated tab in this same panel.
  const sensitiveItems = $derived.by((): DecryptedMessage[] => messages.filter((m) => m.sensitive).reverse())
  let vaultUnlockOpen = $state(false)

  // AA: mark items in every tab that are also pinned (T) in the chat itself.
  function isPinned(messageId: number): boolean {
    return chatId != null && (chatStore.pinnedByChat[chatId] ?? []).some((p) => p.id === messageId)
  }

  function formatDate(iso: string): string {
    return new Date(iso).toLocaleDateString([], { day: 'numeric', month: 'short', year: 'numeric' })
  }

  // AA: "three dots" menu -- share contact / block / add to folder. Nickname
  // edit and remove-contact already have their own dedicated spots below
  // this menu (inline field + danger button), not duplicated here.
  let moreMenuOpen = $state(false)
  let moreMenuRoot: HTMLDivElement | undefined = $state()
  let foldersSubmenuOpen = $state(false)
  const isBlocked = $derived(chatStore.isBlocked(username))

  function onWindowClick(e: MouseEvent) {
    if (moreMenuRoot && !moreMenuRoot.contains(e.target as Node)) {
      moreMenuOpen = false
      foldersSubmenuOpen = false
    }
    if (mediaFilterMenuRoot && !mediaFilterMenuRoot.contains(e.target as Node)) {
      mediaFilterMenuOpen = false
    }
  }

  function onWindowKeydown(e: KeyboardEvent) {
    if (e.key !== 'Escape') return
    if (moreMenuOpen) {
      moreMenuOpen = false
      foldersSubmenuOpen = false
    } else if (mediaFilterMenuOpen) {
      mediaFilterMenuOpen = false
    } else {
      onClose()
    }
  }

  async function shareContact() {
    moreMenuOpen = false
    try {
      await navigator.clipboard.writeText(profileShareLink(username))
      toastStore.show({ title: 'Ссылка скопирована', body: `@${username}` })
    } catch {
      // Clipboard unavailable/denied -- nothing more to do.
    }
  }

  // Click-to-copy @username -- same clipboard approach/error handling as
  // shareContact above (navigator.clipboard can reject on permissions or an
  // insecure context; fail quietly rather than throwing into the console).
  let usernameCopied = $state(false)
  let usernameCopiedTimer: ReturnType<typeof setTimeout> | undefined
  async function copyUsername() {
    try {
      await navigator.clipboard.writeText(`@${username}`)
      toastStore.show({ title: 'Скопировано', body: `@${username}` })
      usernameCopied = true
      clearTimeout(usernameCopiedTimer)
      usernameCopiedTimer = setTimeout(() => (usernameCopied = false), 1500)
    } catch {
      // Clipboard unavailable/denied -- nothing more to do.
    }
  }

  async function toggleBlock() {
    moreMenuOpen = false
    if (isBlocked) await chatStore.unblockUser(username)
    else await chatStore.blockUser(username)
  }

  // AA: common groups tab -- loaded once on open, not per-tab-switch (cheap
  // query, no reason to refetch every time the tab is revisited).
  let commonGroupsList = $state<{ id: number; type: string; title: string }[]>([])
  $effect(() => {
    if (selfMode) return
    void api.chat.commonGroups(username).then((groups) => (commonGroupsList = groups))
  })

  function isInFolder(folderId: string): boolean {
    return customFolders.get(folderId)?.chatIds.includes(chatId ?? -1) ?? false
  }

  function toggleInFolder(folderId: string) {
    if (chatId == null) return
    const folder = customFolders.get(folderId)
    if (!folder) return
    const ids = folder.chatIds.includes(chatId) ? folder.chatIds.filter((id) => id !== chatId) : [...folder.chatIds, chatId]
    customFolders.update(folderId, { chatIds: ids })
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  class="modal-overlay"
  onclick={(e) => {
    if (e.target === e.currentTarget) onClose()
  }}
>
  <div class="card stack profile-modal">
    <div class="row">
      <h2>Профиль</h2>
      {#if !selfMode}
        <div class="dropdown profile-more-menu" bind:this={moreMenuRoot}>
          <button type="button" class="icon-btn ghost" onclick={() => (moreMenuOpen = !moreMenuOpen)} aria-label="Ещё">
            <Icon name="more" size={16} />
          </button>
          {#if moreMenuOpen}
            <div class="dropdown-menu">
              <button type="button" onclick={shareContact}>
                <Icon name="copy" size={15} />
                Поделиться контактом
              </button>
              {#if chatId != null}
                <div class="dropdown folder-submenu">
                  <button type="button" onclick={() => (foldersSubmenuOpen = !foldersSubmenuOpen)}>
                    <Icon name="grid" size={15} />
                    Добавить в папку
                  </button>
                  {#if foldersSubmenuOpen}
                    <div class="dropdown-menu up folder-submenu-list">
                      {#if customFolders.folders.length === 0}
                        <p class="hint folder-submenu-hint">Нет папок -- создайте в списке чатов</p>
                      {:else}
                        {#each customFolders.folders as f (f.id)}
                          <button type="button" onclick={() => toggleInFolder(f.id)}>
                            <input type="checkbox" checked={isInFolder(f.id)} onclick={(e) => e.stopPropagation()} onchange={() => toggleInFolder(f.id)} />
                            {f.name}
                          </button>
                        {/each}
                      {/if}
                    </div>
                  {/if}
                </div>
              {/if}
              {#if isContact}
                {#if chatId != null}
                  <label class="dropdown-menu-file" class:disabled={suggestingAvatar}>
                    <Icon name="upload" size={15} />
                    {suggestingAvatar ? 'Отправка…' : 'Предложить аватарку'}
                    <input type="file" accept="image/*" onchange={onSuggestAvatarChange} disabled={suggestingAvatar} hidden />
                  </label>
                {/if}
                <label class="dropdown-menu-file">
                  <Icon name="image" size={15} />
                  Своя аватарка для контакта
                  <input type="file" accept="image/*" onchange={onOverrideAvatarChange} hidden />
                </label>
                {#if contactOverrides.overrides[username]?.avatar}
                  <button type="button" onclick={clearOverrideAvatar}>
                    <Icon name="refresh" size={15} />
                    Сбросить аватарку к оригиналу
                  </button>
                {/if}
              {/if}
              <button type="button" class="danger" onclick={toggleBlock}>
                <Icon name="x" size={15} />
                {isBlocked ? 'Разблокировать' : 'Заблокировать'}
              </button>
              {#if isContact}
                <button type="button" class="danger" onclick={() => { moreMenuOpen = false; removeConfirmOpen = true }}>
                  <Icon name="trash" size={15} />
                  Удалить контакт
                </button>
              {/if}
            </div>
          {/if}
        </div>
      {/if}
      <button class="icon-btn ghost" onclick={onClose} aria-label="Закрыть">
        <Icon name="x" size={16} />
      </button>
    </div>

    <div class="profile-gallery">
      {#if gallery.length > 0}
        <img src={gallery[index]} alt={displayName} class="profile-gallery-img" />
        {#if gallery.length > 1}
          <button type="button" class="icon-btn ghost profile-gallery-nav prev" onclick={prev} aria-label="Предыдущая аватарка">
            <Icon name="chevron-down" size={16} />
          </button>
          <button type="button" class="icon-btn ghost profile-gallery-nav next" onclick={next} aria-label="Следующая аватарка">
            <Icon name="chevron-down" size={16} />
          </button>
          <div class="profile-gallery-dots">
            {#each gallery as _g, i (i)}
              <span class="profile-gallery-dot" class:active={i === index}></span>
            {/each}
          </div>
        {/if}
      {:else}
        <Avatar {username} {displayName} />
      {/if}
    </div>

    <div class="profile-names">
      <span class="profile-display-name">{displayName}</span>
      <button
        type="button"
        class="profile-username"
        onclick={copyUsername}
        title="Скопировать имя пользователя"
      >
        @{username}
        {#if usernameCopied}
          <Icon name="check" size={13} />
        {/if}
      </button>
      {#if showPresence}
        <span class="profile-presence">в сети</span>
      {/if}
      {#if bio}
        <p class="profile-bio">{bio}</p>
      {/if}
    </div>

    <!-- J1: Telegram-style compact action row -- Написать/Позвонить/
         Видеозвонок/Заглушить/Поиск по чату, one line, no wrap. Hidden in
         selfMode (Избранное): calling/muting/messaging yourself makes no
         sense, same reasoning that already skips add-contact/nickname below. -->
    {#if !selfMode && chatId != null}
      <div class="profile-action-row">
        {#if onWrite}
          <button type="button" class="profile-action" onclick={onWrite}>
            <Icon name="send" size={18} />
            <span>Написать</span>
          </button>
        {/if}
        {#if onCall}
          <button type="button" class="profile-action" disabled={callsDisabled} onclick={onCall} aria-label="Позвонить" title="Позвонить">
            <Icon name="phone" size={18} />
            <span>Звонок</span>
          </button>
        {/if}
        {#if chatId != null}
          <button
            type="button"
            class="profile-action"
            onclick={() => mutedChats.toggle(chatId!).catch(() => {
              toastStore.show({ title: 'Не удалось изменить уведомления' })
            })}
            aria-label={mutedChats.isMuted(chatId) ? 'Включить уведомления' : 'Заглушить'}
            title={mutedChats.isMuted(chatId) ? 'Включить уведомления' : 'Заглушить'}
          >
            <Icon name={mutedChats.isMuted(chatId) ? 'bell-off' : 'bell'} size={18} />
            <!-- J1: label stays a short constant word -- "Заглушить" (9
               chars) truncated to "Заглуш…" in this button's ~64px width
               (UI-audit screenshot). The icon + aria-label/title already
               carry the actual on/off state, same as the mic-mute button
               in CallView. -->
            <span>Звук</span>
          </button>
        {/if}
        {#if onSearchChat}
          <button type="button" class="profile-action" onclick={onSearchChat} aria-label="Поиск по чату" title="Поиск по чату">
            <Icon name="search" size={18} />
            <span>Поиск</span>
          </button>
        {/if}
      </div>
    {/if}

    {#if onSendSensitive && vaultStore.hasPassword}
      <button type="button" class="ghost" onclick={onSendSensitive}>
        <Icon name="lock" size={15} />
        Отправить чувствительное
      </button>
    {/if}

    {#if !selfMode}
      {#if !isContact}
        <button type="button" class="primary" disabled={addingContact} onclick={addAsContact}>
          <Icon name="plus" size={15} />
          {addingContact ? 'Добавление…' : 'Добавить в контакты'}
        </button>
      {:else}
        <div class="field">
          <label for="contact-nickname-first">Локальные имя/фамилия (видны только вам)</label>
          <div class="row">
            <input id="contact-nickname-first" type="text" bind:value={nicknameFirst} onchange={saveNickname} placeholder="Имя" />
            <input type="text" bind:value={nicknameLast} onchange={saveNickname} placeholder="Фамилия" />
          </div>
        </div>
        <!-- J1: avatar-suggest/override/reset and "Удалить контакт" moved
             into the "⋮" menu at the top of the modal -- same handlers
             (onSuggestAvatarChange/onOverrideAvatarChange/clearOverrideAvatar/
             removeConfirmOpen), just relocated so this body isn't three
             stacked file-upload fields plus a danger button before you even
             reach the tabs. Nothing here was removed, only moved -- see the
             profile-more-menu dropdown above. -->
      {/if}
    {/if}

    {#if chatId != null}
      <div class="profile-tabs">
        <button type="button" class:active={activeTab === 'media'} onclick={() => (activeTab = 'media')}>Медиа</button>
        <button type="button" class:active={activeTab === 'files'} onclick={() => (activeTab = 'files')}>Файлы</button>
        <button type="button" class:active={activeTab === 'links'} onclick={() => (activeTab = 'links')}>Ссылки</button>
        <button type="button" class:active={activeTab === 'audio'} onclick={() => (activeTab = 'audio')}>Аудио</button>
        <button type="button" class:active={activeTab === 'music'} onclick={() => (activeTab = 'music')}>Музыка</button>
        <button type="button" class:active={activeTab === 'location'} onclick={() => (activeTab = 'location')}>Геопозиции</button>
        <button type="button" class:active={activeTab === 'checklist'} onclick={() => (activeTab = 'checklist')}>Чек-листы</button>
        <button type="button" class:active={activeTab === 'poll'} onclick={() => (activeTab = 'poll')}>Опросы</button>
        <button type="button" class:active={activeTab === 'sensitive'} onclick={() => (activeTab = 'sensitive')}>Чувствительное</button>
        {#if !selfMode}
          <button type="button" class:active={activeTab === 'groups'} onclick={() => (activeTab = 'groups')}>Группы</button>
        {/if}
      </div>
      {#if activeTab === 'media'}
        <!-- J1: Фото/Видео toggles used to be their own permanently-visible
             row under the tab strip -- moved behind this tab's own "⋮",
             Telegram's spot for the same filter, freeing the vertical
             space. Same showPhotos/showVideos state, same mediaItems
             derivation -- only the control surface moved. Sits OUTSIDE
             .profile-tab-content (below) rather than as its first child --
             that div scrolls (`overflow-y: auto`), which clips any
             absolutely-positioned dropdown opened inside it exactly the
             way the header's own "⋮" was clipped before AO fixed it. -->
        <div class="row profile-tab-toolbar">
          <span class="profile-tab-toolbar-spacer"></span>
          <div class="dropdown media-filter-menu" bind:this={mediaFilterMenuRoot}>
            <button type="button" class="icon-btn ghost" onclick={() => (mediaFilterMenuOpen = !mediaFilterMenuOpen)} aria-label="Фильтр медиа">
              <Icon name="more" size={15} />
            </button>
            {#if mediaFilterMenuOpen}
              <div class="dropdown-menu media-filter-dropdown">
                <label><input type="checkbox" bind:checked={showPhotos} /> Фото</label>
                <label><input type="checkbox" bind:checked={showVideos} /> Видео</label>
              </div>
            {/if}
          </div>
        </div>
      {/if}
      <div class="profile-tab-content">
        {#if activeTab === 'media'}
          {#if mediaItems.length === 0}
            <p class="hint">Нет общих медиафайлов</p>
          {:else}
            <div class="profile-media-grid">
              {#each mediaItems as item (item.file.attachmentId)}
                <div class="profile-media-cell">
                  <AttachmentBubble chatId={chatId} file={item.file} />
                </div>
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'files'}
          {#if fileItems.length === 0}
            <p class="hint">Нет общих файлов</p>
          {:else}
            <div class="profile-list">
              {#each fileItems as item (item.file.attachmentId)}
                <AttachmentBubble chatId={chatId} file={item.file} />
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'links'}
          {#if linkItems.length === 0}
            <p class="hint">Нет общих ссылок</p>
          {:else}
            <div class="profile-list">
              {#each linkItems as item, i (i)}
                <a class="profile-link-row" href={item.url} target="_blank" rel="noopener noreferrer">
                  <Icon name="link" size={16} />
                  <div class="profile-link-info">
                    <span class="profile-link-url">{item.url}</span>
                    <span class="profile-link-date">{formatDate(item.message.createdAt)}</span>
                  </div>
                  {#if isPinned(item.message.id)}<Icon name="bookmark" size={13} />{/if}
                </a>
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'audio'}
          {#if voiceItems.length === 0}
            <p class="hint">Нет голосовых и видео-кружков</p>
          {:else}
            <div class="profile-list">
              {#each voiceItems as item (item.file.attachmentId)}
                <AttachmentBubble chatId={chatId} file={item.file} />
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'music'}
          {#if musicItems.length === 0}
            <p class="hint">Нет музыки</p>
          {:else}
            <div class="profile-list">
              {#each musicItems as item (item.file.attachmentId)}
                <AttachmentBubble chatId={chatId} file={item.file} />
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'location'}
          {#if locationItems.length === 0}
            <p class="hint">Нет геопозиций</p>
          {:else}
            <div class="profile-list">
              {#each locationItems as item, i (i)}
                <div class="profile-other-row">
                  <Icon name="map-pin" size={16} />
                  <div class="profile-link-info">
                    <span class="profile-link-url">{item.summary}</span>
                    <span class="profile-link-date">{formatDate(item.message.createdAt)}</span>
                  </div>
                  {#if isPinned(item.message.id)}<Icon name="bookmark" size={13} />{/if}
                </div>
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'checklist'}
          {#if checklistItems.length === 0}
            <p class="hint">Нет чек-листов</p>
          {:else}
            <div class="profile-list">
              {#each checklistItems as item, i (i)}
                <div class="profile-other-row">
                  <Icon name="checklist" size={16} />
                  <div class="profile-link-info">
                    <span class="profile-link-url">{item.summary}</span>
                    <span class="profile-link-date">{formatDate(item.message.createdAt)}</span>
                  </div>
                  {#if isPinned(item.message.id)}<Icon name="bookmark" size={13} />{/if}
                </div>
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'poll'}
          {#if pollItems.length === 0}
            <p class="hint">Нет опросов</p>
          {:else}
            <div class="profile-list">
              {#each pollItems as item, i (i)}
                <div class="profile-other-row">
                  <Icon name="poll" size={16} />
                  <div class="profile-link-info">
                    <span class="profile-link-url">{item.summary}</span>
                    <span class="profile-link-date">{formatDate(item.message.createdAt)}</span>
                  </div>
                  {#if isPinned(item.message.id)}<Icon name="bookmark" size={13} />{/if}
                </div>
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'sensitive'}
          {#if sensitiveItems.length === 0}
            <p class="hint">Нет чувствительных сообщений</p>
          {:else}
            <!-- J2: hide the CONTENT, not the fact there is any -- before
                 unlock this used to render nothing but a bare "enter vault
                 password" button (no count, no tiles), which reads as "no
                 sensitive data" and is exactly the "покажи хотя бы что оно
                 не пустое" the brief asked for. Now the real tiles/rows
                 always render (content is already decrypted client-side --
                 vaultStore is a local reveal-gate, not encryption, see
                 vault.svelte.ts) and get CSS-blurred + made inert until
                 vaultStore.unlocked flips, which needs no reload since it's
                 the same reactive $state VaultUnlockModal sets. -->
            <div class="profile-sensitive-wrap">
              <div class="profile-list" class:obscured-content={!vaultStore.unlocked} inert={!vaultStore.unlocked ? true : undefined}>
                {#each sensitiveItems as m (m.id)}
                  {#if m.files}
                    {#each m.files as file (file.attachmentId)}
                      <AttachmentBubble chatId={chatId} {file} />
                    {/each}
                  {:else}
                    <div class="profile-other-row">
                      <Icon name="lock" size={16} />
                      <div class="profile-link-info">
                        <span class="profile-link-url">{m.text}</span>
                        <span class="profile-link-date">{formatDate(m.createdAt)}</span>
                      </div>
                    </div>
                  {/if}
                {/each}
              </div>
              {#if !vaultStore.unlocked}
                <div class="profile-sensitive-gate">
                  <button type="button" class="primary" onclick={() => (vaultUnlockOpen = true)}>
                    <Icon name="lock" size={15} />
                    Ввести пароль вейлта · {sensitiveItems.length}
                  </button>
                </div>
              {/if}
            </div>
          {/if}
        {:else if activeTab === 'groups'}
          {#if commonGroupsList.length === 0}
            <p class="hint">Нет общих групп</p>
          {:else}
            <div class="profile-list">
              {#each commonGroupsList as g (g.id)}
                <!-- svelte-ignore a11y_click_events_have_key_events -->
                <!-- svelte-ignore a11y_no_static_element_interactions -->
                <div class="profile-other-row profile-group-row" role="button" tabindex="0" onclick={() => { onClose(); router.navigate(`#/chat/g/${g.id}`) }}>
                  <Icon name={g.type === 'channel' ? 'megaphone' : 'users'} size={16} />
                  <div class="profile-link-info">
                    <span class="profile-link-url">{g.title}</span>
                  </div>
                </div>
              {/each}
            </div>
          {/if}
        {/if}
      </div>
    {/if}
  </div>
</div>

{#if vaultUnlockOpen}
  <VaultUnlockModal onClose={() => (vaultUnlockOpen = false)} />
{/if}

{#if removeConfirmOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget && !removingContact) removeConfirmOpen = false }}>
    <div class="modal">
      <h2>Удалить контакт?</h2>
      <p class="hint">Переписка с {displayName} останется в чатах, но его не будет в списке контактов.</p>
      <div class="row modal-actions">
        <button onclick={() => (removeConfirmOpen = false)} disabled={removingContact}>Отмена</button>
        <button class="danger" onclick={confirmRemoveContact} disabled={removingContact}>
          {removingContact ? 'Удаление…' : 'Удалить'}
        </button>
      </div>
    </div>
  </div>
{/if}

<svelte:window onclick={onWindowClick} onkeydown={onWindowKeydown} />

<style>
  .profile-modal {
    width: min(400px, 92vw);
    max-height: 85vh;
    overflow-y: auto;
  }
  /* AN: was `flex-wrap: wrap` with `flex: 1 1 auto` per button -- with
     9-10 tabs (media/files/links/audio/music/location/checklists/polls/
     sensitive/groups) that wrapped into a cramped 3-row block instead of
     Telegram's single scrollable strip. Now a horizontally-scrolling row
     like Telegram's chat-info media tabs -- buttons keep their natural
     width and overflow scrolls instead of wrapping. */
  .profile-tabs {
    display: flex;
    flex-wrap: nowrap;
    overflow-x: auto;
    scrollbar-width: none;
    -ms-overflow-style: none;
    border-bottom: 1px solid var(--border);
    gap: var(--space-1);
    -webkit-mask-image: linear-gradient(to right, black calc(100% - 24px), transparent 100%);
    mask-image: linear-gradient(to right, black calc(100% - 24px), transparent 100%);
  }
  .profile-tabs::-webkit-scrollbar {
    display: none;
  }
  .profile-tabs button {
    flex: 0 0 auto;
    white-space: nowrap;
    background: none;
    border: none;
    border-bottom: 2px solid transparent;
    padding: 0.6rem 1rem;
    font-size: 0.95rem;
    font-weight: 500;
    color: var(--text-dim);
    cursor: pointer;
  }
  .profile-tabs button.active {
    color: var(--accent);
    border-bottom-color: var(--accent);
  }
  .profile-tab-content {
    min-height: 4rem;
    max-height: 18rem;
    overflow-y: auto;
  }
  .profile-media-grid {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .profile-media-cell {
    width: 88px;
    height: 88px;
    aspect-ratio: 1;
    overflow: hidden;
    border-radius: var(--radius-sm);
    background: var(--surface-3);
  }
  .profile-media-cell :global(.attachment-preview) {
    height: 100%;
  }
  .profile-media-cell :global(img),
  .profile-media-cell :global(video) {
    width: 100%;
    height: 100%;
    max-height: none !important;
    object-fit: cover;
  }
  .profile-list {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .profile-link-row,
  .profile-other-row {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.5rem;
    border-radius: var(--radius-sm);
    background: var(--surface-3);
    color: inherit;
    text-decoration: none;
  }
  .profile-link-info {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .profile-link-url {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--accent);
  }
  .profile-link-date {
    font-size: 0.7rem;
    opacity: 0.6;
  }
  .profile-gallery {
    position: relative;
    /* J1: 160px -> 120px -- frees up the room the shrunk-to-fit tab strip
       and the new action row need without the modal growing taller. */
    width: 120px;
    height: 120px;
    align-self: center;
    border-radius: var(--radius-round);
    overflow: hidden;
    background: var(--surface-2);
  }
  .profile-gallery-img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  /* J1 avatar fallback bug: Avatar's `.avatar-circle` sizes itself via
     font-size (1em width/height, default 1rem = 16px, see app.css) -- the
     same trick ParticipantTile/ChatView's message-group avatars use to
     rescale it per-context. Un-sized here, the no-avatar fallback rendered
     as a 16px dot in the corner of this 120px circle -- readable as "no
     initial at all" (UI-audit screenshot: a flat empty grey circle). Fill
     the circle instead, same technique as every other context that resizes
     this component. */
  .profile-gallery :global(.avatar-circle) {
    width: 100%;
    height: 100%;
    font-size: 3rem;
  }
  .profile-gallery-nav {
    position: absolute;
    top: 50%;
    transform: translateY(-50%);
    background: rgba(0, 0, 0, 0.4);
    color: white;
    border-color: transparent;
  }
  .profile-gallery-nav.prev {
    left: 0.25rem;
    rotate: 90deg;
  }
  .profile-gallery-nav.next {
    right: 0.25rem;
    rotate: -90deg;
  }
  .profile-gallery-dots {
    position: absolute;
    bottom: 0.4rem;
    left: 50%;
    transform: translateX(-50%);
    display: flex;
    gap: 0.25rem;
  }
  .profile-gallery-dot {
    width: 6px;
    height: 6px;
    border-radius: var(--radius-round);
    background: rgba(255, 255, 255, 0.5);
  }
  .profile-gallery-dot.active {
    background: white;
  }
  .profile-names {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.1rem;
  }
  .profile-display-name {
    font-weight: 600;
    font-size: 1.1rem;
  }
  .profile-username {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    color: var(--text-dim);
    font-size: 0.85rem;
    background: none;
    border: none;
    padding: 0.1rem 0.4rem;
    margin: 0;
    border-radius: var(--radius-sm);
    cursor: pointer;
    font: inherit;
  }
  .profile-username:hover,
  .profile-username:focus-visible {
    color: var(--text);
    background: var(--surface-3);
  }
  .profile-username :global(svg) {
    color: var(--accent);
  }
  /* Same muted tone as .profile-username -- see online-status spec: text
     subtitle, not a dot on the avatar. */
  .profile-presence {
    font-size: 0.85rem;
    color: var(--text-dim);
  }
  .profile-bio {
    margin: 0.2rem 0 0;
    max-width: 22rem;
    text-align: center;
    font-size: 0.9rem;
    color: var(--text);
    white-space: pre-wrap;
    word-break: break-word;
  }
  .profile-group-row {
    cursor: pointer;
  }
  .profile-more-menu {
    position: relative;
  }
  /* AO: was `.dropdown-menu.up`, opening upward -- but this trigger sits
     right at the top of the modal (next to the "Профиль" title), so
     "upward" had nowhere to go and rendered clipped above the modal
     entirely ("уехала", per the user). Plain downward-opening default
     (min-width bumped -- the base 12rem was cramped for "Поделиться
     контактом"/"Добавить в папку"/"Заблокировать"). */
  .profile-more-menu .dropdown-menu {
    min-width: 220px;
  }
  .folder-submenu {
    position: relative;
  }
  .folder-submenu-list {
    top: 0;
    bottom: auto;
    left: calc(100% + 0.3rem);
    right: auto;
    min-width: 180px;
  }
  .folder-submenu-list button {
    gap: var(--space-2);
  }
  .folder-submenu-hint {
    padding: 0.3rem 0.6rem;
  }
  /* J1: file-picker <label>s relocated into the "⋮" dropdown (avatar
     suggest/override) -- .dropdown-menu button styling from app.css is
     button-only, so this mirrors it for a <label> acting as a menu row. */
  .dropdown-menu-file {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: 0.6em 0.8em;
    border-radius: var(--radius-sm);
    cursor: pointer;
    font: inherit;
    color: inherit;
  }
  .dropdown-menu-file:hover {
    background: var(--surface-2);
  }
  .dropdown-menu-file.disabled {
    opacity: 0.5;
    cursor: not-allowed;
    pointer-events: none;
  }

  /* J1: compact Telegram-style action row (Написать/Позвонить/Видеозвонок/
     Заглушить/Поиск по чату) -- one line, no wrap, icon-over-label like
     Telegram's own profile page rather than a horizontal icon+text button
     (there isn't room for 5 of those at 400px). */
  .profile-action-row {
    display: flex;
    justify-content: space-between;
    gap: var(--space-1);
  }
  .profile-action {
    flex: 1 1 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.25rem;
    padding: 0.5rem 0.25rem;
    border: none;
    border-radius: var(--radius-sm);
    background: var(--surface-2);
    color: var(--text);
    cursor: pointer;
    min-width: 0;
  }
  .profile-action:hover {
    background: var(--surface-3);
  }
  .profile-action:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }
  .profile-action span {
    /* J1: at 390px "Написать" (the longest label) truncated to "Напис…"
       with the nowrap+ellipsis this started as (UI-audit screenshot) --
       letting it wrap to a second line instead reads better than a cut-off
       word in a 5-across row this narrow. */
    font-size: 0.68rem;
    line-height: 1.15;
    text-align: center;
    max-width: 100%;
  }

  /* J1: Фото/Видео filter relocated from a permanent row under the tab
     strip into this tab's own "⋮" (Telegram's spot for the same filter). */
  .profile-tab-toolbar {
    display: flex;
    justify-content: flex-end;
    margin-bottom: var(--space-2);
  }
  .profile-tab-toolbar-spacer {
    flex: 1;
  }
  .media-filter-menu {
    position: relative;
  }
  .media-filter-dropdown {
    right: 0;
    min-width: 8rem;
  }
  .media-filter-dropdown label {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    padding: 0.3rem 0.4rem;
    font-size: 0.85rem;
    cursor: pointer;
  }

  /* J2: sensitive tab -- content blurred + inert until the vault is
     unlocked, count and tile shapes still visible (see the markup comment
     above this tab's branch for why). */
  .profile-sensitive-wrap {
    position: relative;
  }
  .profile-sensitive-gate {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    background: color-mix(in srgb, var(--surface) 55%, transparent);
    border-radius: var(--radius-sm);
  }
</style>
