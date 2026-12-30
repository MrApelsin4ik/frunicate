<script lang="ts">
  import { onMount } from 'svelte'
  import { MAX_CACHE_GIB, MIB, MIB_PER_GIB, SMALL_CACHE_LIMITS, androidChatCache, readAutoMediaSettings, saveAutoMediaSettings, type AutoMediaSettings, type CacheContents, type CachedFileKind } from '../lib/androidChatCache'
  import { chatStore } from '../lib/stores/chat.svelte'
  import CachedFilePreview from './CachedFilePreview.svelte'
  import Avatar from './Avatar.svelte'

  type Tab = 'chats' | 'all' | CachedFileKind
  const tabs: { id: Tab; title: string }[] = [
    { id: 'chats', title: 'Чаты' },
    { id: 'all', title: 'Все файлы' },
    { id: 'photo', title: 'Фото' },
    { id: 'video', title: 'Видео' },
    { id: 'audio', title: 'Аудио' },
    { id: 'document', title: 'Документы' },
    { id: 'sticker', title: 'Стикеры' },
  ]
  const categories = tabs.slice(2)
  const number = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 1 })

  let cache = $state<CacheContents>({ bytes: 0, files: [], chats: [] })
  const initialLimit = androidChatCache.limit()
  let limit = $state(initialLimit)
  let draftLimit = $state(initialLimit)
  const sliderGiB = $derived(Math.max(1, draftLimit / MIB_PER_GIB))
  let loading = $state(true)
  let busy = $state(false)
  let status = $state('')
  let expanded = $state(false)
  let confirmAll = $state(false)
  let tab = $state<Tab>('chats')
  let visible = $state(24)
  let checked = $state(new Set<number | string>())

  const chats = $derived(new Map(chatStore.chats.map(chat => [chat.id, chat])))
  const categoryBytes = $derived(new Map(categories.map(category => [category.id,
    cache.files.filter(file => file.kind === category.id).reduce((total, file) => total + file.bytes, 0)])))
  const files = $derived(tab === 'all' ? cache.files : cache.files.filter(file => file.kind === tab))
  const rows = $derived(tab === 'chats' ? cache.chats : files)
  const selection = $derived(rows.filter(row => checked.has(row.id)))
  const selectedBytes = $derived(selection.reduce((total, row) => total + row.bytes, 0))

  let autoMedia = $state<AutoMediaSettings>()
  let autoMediaSaving = $state(false)
  let autoMediaStatus = $state('')
  onMount(() => {
    void refresh()
    void readAutoMediaSettings().then(settings => { autoMedia = settings })
  })

  async function applyAutoMedia() {
    if (!autoMedia || autoMediaSaving) return
    autoMediaSaving = true
    autoMediaStatus = ''
    try {
      await saveAutoMediaSettings({ ...autoMedia })
      autoMediaStatus = 'Настройки сохранены'
      await refresh()
    } catch { autoMediaStatus = 'Не удалось сохранить настройки' }
    finally { autoMediaSaving = false }
  }

  async function refresh() {
    try { cache = await androidChatCache.contents() }
    catch { status = 'Не удалось прочитать кэш' }
    finally { loading = false }
  }

  function size(bytes: number) {
    if (bytes < 1024) return `${bytes} Б`
    if (bytes < MIB) return `${number.format(bytes / 1024)} КиБ`
    if (bytes < MIB * 1024) return `${number.format(bytes / MIB)} МиБ`
    return `${number.format(bytes / (MIB * 1024))} ГиБ`
  }

  function title(chatId: number) {
    const chat = chats.get(chatId)
    if (chat?.type === 'saved') return 'Избранное'
    return chat?.peer?.displayName || chat?.peer?.username || chat?.title || 'Чат'
  }

  function selectTab(next: Tab) {
    tab = next
    checked = new Set()
    visible = 24
  }

  function toggle(id: string | number) {
    const next = new Set(checked)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    checked = next
  }

  async function applyLimit() {
    if (busy || draftLimit === limit) return
    const selected = draftLimit
    busy = true
    status = ''
    try {
      await androidChatCache.setLimit(selected)
      limit = selected
      await refresh()
    } catch { status = 'Не удалось применить лимит' }
    finally { busy = false }
  }

  async function clear(all = false) {
    if (busy || (!all && !selection.length)) return
    busy = true
    status = ''
    try {
      const chatIds = new Set(cache.chats.filter(chat => all || checked.has(chat.id)).map(chat => chat.id))
      if (all || tab === 'chats') {
        chatStore.dropAndroidHistory(chatIds)
        await androidChatCache.clear({ all, chats: chatIds })
      } else {
        await androidChatCache.clear({ files: new Set(files.filter(file => checked.has(file.id)).map(file => file.id)) })
      }
      confirmAll = false
      checked = new Set()
      status = 'Кэш очищен'
      await refresh()
    } catch { status = 'Не удалось очистить кэш' }
    finally { busy = false }
  }
</script>

<section class="card stack cache-settings" aria-label="Кэш переписок">
  <div class="cache-heading">
    <h3>Кэш переписок</h3>
    {#if !loading}<strong>{size(cache.bytes)}</strong>{/if}
  </div>
  {#if limit && !loading}
    <progress value={Math.min(cache.bytes, limit * MIB)} max={limit * MIB} aria-label="Заполнение кэша"></progress>
  {/if}
  <p class="hint">Недавняя переписка и загруженные файлы хранятся на устройстве до 7 дней.</p>
  <div class="cache-limit">
    <label for="cache-limit-slider">Лимит кэша</label>
    <strong>{draftLimit ? size(draftLimit * MIB) : 'Без лимита'}</strong>
  </div>
  <input id="cache-limit-slider" type="range" min="1" max={MAX_CACHE_GIB} step="1"
    value={sliderGiB} disabled={busy} aria-valuetext={`${sliderGiB} ГиБ`}
    style:--fill={`${(sliderGiB - 1) * 100 / (MAX_CACHE_GIB - 1)}%`}
    oninput={(event) => { draftLimit = event.currentTarget.valueAsNumber * MIB_PER_GIB }} />
  <div class="cache-limit cache-limit-actions">
    <select value={draftLimit >= MIB_PER_GIB ? 'gib' : String(draftLimit)} disabled={busy}
      aria-label="Варианты лимита" onchange={(event) => {
        draftLimit = event.currentTarget.value === 'gib' ? MIB_PER_GIB : Number(event.currentTarget.value)
      }}>
      <option value="gib">1–{MAX_CACHE_GIB} ГиБ</option>
      {#each SMALL_CACHE_LIMITS as option}
        <option value={option}>{size(option * MIB)}</option>
      {/each}
      <option value="0">Без лимита</option>
    </select>
    <button type="button" class="ghost" disabled={busy || draftLimit === limit} onclick={() => void applyLimit()}>Применить</button>
  </div>
  {#if autoMedia}
    <details class="auto-media-settings">
      <summary>Фоновая автозагрузка</summary>
      <label><input type="checkbox" bind:checked={autoMedia.enabled} /> Загружать медиа в фоне</label>
      {#if autoMedia.enabled}
        <fieldset>
          <legend>Сеть</legend>
          <label><input type="checkbox" bind:checked={autoMedia.wifi} /> Wi-Fi</label>
          <label><input type="checkbox" bind:checked={autoMedia.mobile} /> Мобильная сеть</label>
          <label><input type="checkbox" bind:checked={autoMedia.roaming} /> Роуминг</label>
        </fieldset>
        <fieldset>
          <legend>Типы файлов</legend>
          {#each categories as { id, title }}
            <label><input type="checkbox" checked={autoMedia.kinds.split(',').includes(id)} onchange={(event) => {
              if (!autoMedia) return
              const kinds = new Set(autoMedia.kinds.split(',').filter(Boolean))
              if (event.currentTarget.checked) kinds.add(id)
              else kinds.delete(id)
              autoMedia.kinds = [...kinds].join(',')
            }} /> {title}</label>
          {/each}
        </fieldset>
        <label for="auto-media-max">Размер одного файла до {autoMedia.maxMiB} МиБ</label>
        <input id="auto-media-max" type="range" min="1" max="64" bind:value={autoMedia.maxMiB} />
      {/if}
      <button type="button" class="ghost" disabled={autoMediaSaving || (autoMedia.enabled && (!autoMedia.kinds || !(autoMedia.wifi || autoMedia.mobile || autoMedia.roaming)))} onclick={applyAutoMedia}>Сохранить автозагрузку</button>
      {#if autoMediaStatus}<span role="status">{autoMediaStatus}</span>{/if}
    </details>
  {/if}
  <button type="button" class="ghost" aria-expanded={expanded} onclick={() => { expanded = !expanded; confirmAll = false }}>Управление кэшем</button>
  {#if expanded}
    <div class="cache-tabs" aria-label="Разделы кэша">
      {#each tabs as section}
        <button type="button" class="ghost cache-tab" aria-pressed={tab === section.id} onclick={() => selectTab(section.id)}>
          {section.title}
          {#if categoryBytes.get(section.id)}<small>{size(categoryBytes.get(section.id)!)}</small>{/if}
        </button>
      {/each}
    </div>
    {#if rows.length}
      <div class="cache-tools">
        <span class="hint">Сначала крупные</span>
        <button type="button" class="ghost" disabled={busy}
          onclick={() => checked = selection.length === rows.length ? new Set() : new Set(rows.map(row => row.id))}>
          {selection.length === rows.length ? 'Снять выбор' : 'Выбрать все'}
        </button>
      </div>
      <ul class="cache-rows">
        {#if tab === 'chats'}
          {#each cache.chats.slice(0, visible) as chat (chat.id)}
            <li>
              <label class="cache-row">
                <Avatar username={chats.get(chat.id)?.peer?.username || String(chat.id)} displayName={title(chat.id)}
                  src={chats.get(chat.id)?.peer?.avatar} />
                <span class="cache-label">
                  <strong>{title(chat.id)}</strong>
                  <small>{chat.messages} сообщ. · {chat.files} влож.</small>
                </span>
                <span class="cache-size">{size(chat.bytes)}</span>
                <input type="checkbox" checked={checked.has(chat.id)} onchange={() => toggle(chat.id)} disabled={busy} />
              </label>
            </li>
          {/each}
        {:else}
          {#each files.slice(0, visible) as file (file.id)}
            <li>
              <label class="cache-row">
                <CachedFilePreview {file} />
                <span class="cache-label"><strong>{file.name}</strong><small>{title(file.chatId)}</small></span>
                <span class="cache-size">{size(file.bytes)}</span>
                <input type="checkbox" checked={checked.has(file.id)} onchange={() => toggle(file.id)} disabled={busy} />
              </label>
            </li>
          {/each}
        {/if}
      </ul>
      {#if rows.length > visible}
        <button type="button" class="ghost" onclick={() => { visible += 24 }}>Показать ещё</button>
      {/if}
      {#if selection.length}
        <button type="button" class="danger" disabled={busy} onclick={() => void clear()}>
          Очистить выбранное · {size(selectedBytes)}
        </button>
      {/if}
    {:else if !loading}
      <p class="hint">В этом разделе пока ничего нет.</p>
    {/if}
  {/if}
  {#if cache.bytes > 0}
    {#if confirmAll}
      <div class="stack confirm-clear">
        <p>Очистить все сохранённые переписки и файлы на устройстве?</p>
        <div class="row">
          <button type="button" class="ghost" disabled={busy} onclick={() => { confirmAll = false }}>Отмена</button>
          <button type="button" class="danger" disabled={busy} onclick={() => void clear(true)}>Очистить весь кэш</button>
        </div>
      </div>
    {:else}
      <button type="button" class="ghost" disabled={busy} onclick={() => { confirmAll = true }}>Очистить кэш на устройстве</button>
    {/if}
  {/if}
  {#if status}<p class="hint" role="status">{status}</p>{/if}
</section>

<style>
  .auto-media-settings { display: grid; }
  .auto-media-settings summary { cursor: pointer; font-weight: 600; }
  .auto-media-settings label { display: flex; align-items: center; gap: .4rem; margin-block: .4rem; }
  .auto-media-settings fieldset { display: flex; flex-wrap: wrap; gap: .1rem .75rem; margin-block: .5rem; border: 1px solid var(--border); border-radius: .5rem; }
  p, ul, h3 { margin: 0; }
  .cache-settings { min-width: 0; }
  .cache-heading, .cache-limit, .cache-tools { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
  .cache-settings progress { width: 100%; height: 8px; accent-color: var(--accent); }
  .cache-limit select { min-width: 0; width: auto; }
  .cache-limit-actions { flex-wrap: wrap; }
  .cache-tabs { display: flex; gap: 6px; flex-wrap: wrap; }
  .cache-tab { min-height: 40px; white-space: nowrap; }
  .cache-tab[aria-pressed='true'] { border-color: var(--accent); color: var(--accent); background: var(--surface-2); }
  .cache-tab small { margin-left: 4px; color: var(--muted); }
  .cache-rows { list-style: none; padding: 0; }
  .cache-row { display: flex; align-items: center; gap: 10px; min-height: 56px; padding-block: 4px; cursor: pointer; }
  .cache-row :global(.avatar-circle) { flex: none; }
  .cache-label { min-width: 0; display: grid; gap: 2px; flex: 1; }
  .cache-label strong, .cache-label small { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .cache-label small { color: var(--muted); }
  .cache-size { white-space: nowrap; font-variant-numeric: tabular-nums; }
  .cache-row input { width: 18px; height: 18px; flex: none; accent-color: var(--accent); }
  .confirm-clear .row { flex-wrap: wrap; }
</style>
