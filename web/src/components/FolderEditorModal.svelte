<script lang="ts">
  import { untrack } from 'svelte'
  import Avatar from './Avatar.svelte'
  import { chatStore } from '../lib/stores/chat.svelte'
  import { customFolders, FOLDER_ICON_PRESETS, type CustomFolder, type FolderIcon } from '../lib/stores/customFolders.svelte'
  import { resizeImageToDataUrl } from '../lib/imageResize'
  import Icon from './Icon.svelte'
  import EmojiPicker from './EmojiPicker.svelte'

  let { folder, seedChatIds = [], onClose }: { folder?: CustomFolder; seedChatIds?: number[]; onClose: () => void } = $props()

  let name = $state(untrack(() => folder?.name ?? ''))
  let icon = $state<FolderIcon>(untrack(() => folder?.icon ?? { type: 'preset', value: FOLDER_ICON_PRESETS[0] }))
  let chatIds = $state<Set<number>>(untrack(() => new Set([...(folder?.chatIds ?? []), ...seedChatIds])))
  let iconTab = $state<'preset' | 'emoji' | 'image'>(untrack(() => icon.type))
  let emojiPickerOpen = $state(false)
  let error = $state('')
  let include = $state<CustomFolder['include']>(untrack(() => folder?.include ?? ''))
  let unreadOnly = $state(untrack(() => folder?.unreadOnly ?? false))
  let excluded = $state<Set<number>>(untrack(() => new Set(folder?.excludedChatIds)))

  function toggleChat(id: number) {
    const next = new Set(chatIds)
    if (next.has(id)) next.delete(id)
    else {
      next.add(id)
      excluded = new Set([...excluded].filter(chatId => chatId !== id))
    }
    chatIds = next
  }

  function chatLabel(c: (typeof chatStore.chats)[number]): string {
    if (c.type === 'saved') return 'Избранное'
    const title = c.peer?.displayName || c.title || c.conferenceRoomCode || 'Чат'
    return c.type === 'direct_secret' ? `${title} · Секретный чат` : title
  }

  function previewTime(date: string): string {
    return new Date(date).toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' })
  }

  async function onImageFile(e: Event) {
    const file = (e.target as HTMLInputElement).files?.[0]
    if (!file) return
    // 64px is plenty for a rail icon -- resizeImageToDataUrl also
    // rasterizes to a flat JPEG via canvas, so an SVG upload can't smuggle
    // a <script> through (canvas drawImage of an SVG never executes it,
    // and the output here is JPEG regardless of the input format).
    const dataUrl = await resizeImageToDataUrl(file, 64)
    icon = { type: 'image', value: dataUrl }
  }

  function save(e: Event) {
    e.preventDefault()
    const trimmed = name.trim()
    if (!trimmed) {
      error = 'Введите название папки'
      return
    }
    const ids = [...chatIds]
    const rules = { include, unreadOnly, excludedChatIds: [...excluded] }
    if (folder) {
      customFolders.update(folder.id, { name: trimmed, icon, chatIds: ids, ...rules })
    } else {
      customFolders.create(trimmed, icon, ids, rules)
    }
    onClose()
  }

  function remove() {
    if (folder) customFolders.remove(folder.id)
    onClose()
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && onClose()} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget) onClose() }}>
  <form class="card stack folder-editor" onsubmit={save}>
    <div class="row">
      <h2>{folder ? 'Изменить папку' : 'Новая папка'}</h2>
      <button type="button" class="icon-btn ghost" onclick={onClose} aria-label="Закрыть">
        <Icon name="x" size={16} />
      </button>
    </div>

    <div class="field">
      <label for="folder-name">Название</label>
      <input id="folder-name" type="text" bind:value={name} maxlength="60" placeholder="Например: Работа" />
    </div>

    <div class="field">
      <span>Иконка</span>
      <div class="folder-icon-tabs">
        <button type="button" class:active={iconTab === 'preset'} onclick={() => (iconTab = 'preset')}>Готовые</button>
        <button type="button" class:active={iconTab === 'emoji'} onclick={() => (iconTab = 'emoji')}>Эмодзи</button>
        <button type="button" class:active={iconTab === 'image'} onclick={() => (iconTab = 'image')}>Своё изображение</button>
      </div>
      {#if iconTab === 'preset'}
        <div class="folder-icon-preset-grid">
          {#each FOLDER_ICON_PRESETS as p (p)}
            <button
              type="button"
              class="folder-icon-preset-btn"
              class:active={icon.type === 'preset' && icon.value === p}
              onclick={() => (icon = { type: 'preset', value: p })}
              aria-label={p}
            >
              <Icon name={p} size={18} />
            </button>
          {/each}
        </div>
      {:else if iconTab === 'emoji'}
        <div class="row folder-icon-emoji-row">
          <button type="button" class="folder-icon-emoji-current" onclick={() => (emojiPickerOpen = !emojiPickerOpen)}>
            {icon.type === 'emoji' ? icon.value : 'Выбрать…'}
          </button>
          {#if emojiPickerOpen}
            <div class="folder-icon-emoji-popover">
              <EmojiPicker
                onPick={(e) => {
                  icon = { type: 'emoji', value: e }
                  emojiPickerOpen = false
                }}
                onClose={() => (emojiPickerOpen = false)}
              />
            </div>
          {/if}
        </div>
      {:else}
        <label class="folder-icon-upload" style={icon.type === 'image' ? `background-image: url(${icon.value})` : undefined}>
          {#if icon.type !== 'image'}<Icon name="upload" size={18} />{/if}
          <input type="file" accept="image/*" onchange={onImageFile} hidden />
        </label>
      {/if}
    </div>

    <div class="field">
      <label for="folder-dynamic-rule">Добавлять автоматически</label>
      <select id="folder-dynamic-rule" bind:value={include}>
        <option value="">Только выбранные чаты</option>
        <option value="all">Все чаты</option>
        <option value="direct">Личные</option>
        <option value="group">Группы</option>
        <option value="channel">Каналы</option>
        <option value="conference">Конференции</option>
      </select>
      {#if include}<label><input type="checkbox" bind:checked={unreadOnly} /> Только непрочитанные</label>{/if}
      <span>Добавить вручную</span>
      <div class="folder-chat-list">
        {#each chatStore.chats as c (c.id)}
          <button type="button" class="folder-chat-row" aria-pressed={chatIds.has(c.id)} onclick={() => toggleChat(c.id)}>
            {#if c.peer}
              <Avatar username={c.peer.username} displayName={c.peer.displayName} src={c.peer.avatar || undefined} />
            {:else}
              <span class="folder-chat-icon">
                <Icon name={c.type === 'saved' ? 'bookmark' : c.type === 'service' ? 'bell' : c.type === 'channel' ? 'megaphone' : c.type === 'group' ? 'users' : 'chat'} size={18} />
              </span>
            {/if}
            <span class="folder-chat-info">
              <span class="folder-chat-title">
                <strong>{chatLabel(c)}</strong>
                {#if c.lastMessage}<time datetime={c.lastMessage.createdAt}>{previewTime(c.lastMessage.createdAt)}</time>{/if}
              </span>
              {#if chatStore.lastMessagePreview[c.id]}
                <span class="folder-chat-preview">{chatStore.lastMessagePreview[c.id]}</span>
              {/if}
            </span>
            {#if c.unreadCount}<span class="badge success">{c.unreadCount}</span>{/if}
          </button>
        {/each}
        {#if chatStore.chats.length === 0}<p class="hint">Пока нет чатов</p>{/if}
      </div>
    </div>

    {#if include}
      <details>
        <summary>Исключить из папки</summary>
        <div class="folder-chat-list">
          {#each chatStore.chats as chat (chat.id)}
            <label class="folder-chat-row">
              <input type="checkbox" checked={excluded.has(chat.id)} onchange={(event) => {
                const next = new Set(excluded)
                if (event.currentTarget.checked) next.add(chat.id)
                else next.delete(chat.id)
                excluded = next
              }} /> {chatLabel(chat)}
            </label>
          {/each}
        </div>
      </details>
    {/if}
    {#if error}<p class="error">{error}</p>{/if}
    <div class="row modal-actions">
      {#if folder}
        <button type="button" class="danger" onclick={remove}>Удалить папку</button>
      {/if}
      <button type="button" onclick={onClose}>Отмена</button>
      <button class="primary" type="submit">Сохранить</button>
    </div>
  </form>
</div>

<style>
  .folder-editor {
    width: min(420px, 92vw);
    max-height: 85vh;
    overflow-y: auto;
  }
  .folder-icon-tabs {
    display: flex;
    gap: var(--space-1);
    margin-bottom: var(--space-2);
  }
  .folder-icon-tabs button {
    flex: 1;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.4em 0.5em;
    font-size: 0.78rem;
    color: var(--text-dim);
  }
  .folder-icon-tabs button.active {
    color: var(--text);
    border-color: var(--accent-bright);
  }
  .folder-icon-preset-grid {
    display: grid;
    grid-template-columns: repeat(6, 1fr);
    gap: var(--space-2);
  }
  .folder-icon-preset-btn {
    aspect-ratio: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--surface-2);
    border: 2px solid var(--border);
    border-radius: var(--radius-sm);
    color: var(--text-dim);
  }
  .folder-icon-preset-btn.active {
    border-color: var(--accent-bright);
    color: var(--accent-bright);
  }
  .folder-icon-emoji-row {
    position: relative;
  }
  .folder-icon-emoji-current {
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 0.4em 1em;
    font-size: 1.3rem;
  }
  .folder-icon-emoji-popover {
    position: absolute;
    top: calc(100% + 0.3rem);
    left: 0;
    z-index: 10;
  }
  .folder-icon-upload {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 64px;
    height: 64px;
    border-radius: var(--radius-sm);
    background-color: var(--surface-2);
    background-size: cover;
    background-position: center;
    border: 2px dashed var(--border);
    cursor: pointer;
    color: var(--text-dim);
  }
  .folder-chat-list {
    max-height: 220px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
  }
  .folder-chat-row {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 3.65rem;
    background: transparent;
    border: 1px solid transparent;
    text-align: left;
  }
  .folder-chat-row:hover {
    background: var(--surface-2);
  }
  .folder-chat-row[aria-pressed="true"] {
    background: var(--accent-dim);
    border-color: var(--accent-bright);
  }
  .folder-chat-info {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
  }
  .folder-chat-title {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: var(--space-2);
  }
  .folder-chat-title strong,
  .folder-chat-preview {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .folder-chat-title time,
  .folder-chat-preview {
    color: var(--text-dim);
    font-size: 0.78rem;
  }
  .folder-chat-icon {
    display: grid;
    place-items: center;
    flex: 0 0 2.75rem;
    height: 2.75rem;
    border-radius: 50%;
    color: var(--accent-bright);
    background: var(--surface-3);
  }
</style>
