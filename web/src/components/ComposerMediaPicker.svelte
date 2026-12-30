<script lang="ts">
  import { onMount } from 'svelte'
  import { api, savedGifUrl, stickerUrl, type SavedGif, type StickerItem, type StickerPack } from '../lib/api/client'
  import { fetchCatalogGif, maxGifBytes, searchGifCatalog, type CatalogGif } from '../lib/gifCatalog'
  import { englishMediaQuery, loadEmojiAnnotations, mediaSearchScore, mediaTextFields, type EmojiAnnotations } from '../lib/mediaSearch'
  import EmojiPicker from './EmojiPicker.svelte'
  import Icon from './Icon.svelte'
  import StickerImage from './StickerImage.svelte'

  let { onEmoji, onSticker, onGif, onManageStickers, onClose }: {
    onEmoji: (emoji: string) => void
    onSticker: (pack: StickerPack, item: StickerItem) => Promise<boolean>
    onGif: (file: File, credit?: string) => Promise<void>
    onManageStickers: () => void
    onClose: () => void
  } = $props()

  const tabs = [{ id: 'emoji', label: 'Эмодзи' }, { id: 'stickers', label: 'Стикеры' }, { id: 'gifs', label: 'GIF' }] as const
  let tab = $state<(typeof tabs)[number]['id']>('emoji')
  let stickerQuery = $state('')
  let gifQuery = $state('')
  let packs = $state<StickerPack[]>()
  let saved = $state<SavedGif[]>()
  let catalog = $state<CatalogGif[]>([])
  let pending = $state(false)
  let busy = $state(false)
  let error = $state('')
  let catalogError = $state('')
  let input = $state<HTMLInputElement>()
  let annotations = $state.raw<EmojiAnnotations>({})
  onMount(() => { void loadEmojiAnnotations().then(data => { annotations = data }) })

  $effect(() => {
    if (tab === 'stickers' && !packs) {
      void api.stickers.list().then(result => { packs = result }).catch(() => { error = 'Не удалось загрузить стикеры' })
    }
    if (tab === 'gifs' && !saved) {
      void api.gifs.list().then(result => { saved = result }).catch(() => { error = 'Не удалось загрузить сохранённые GIF' })
    }
  })

  $effect(() => {
    const query = gifQuery.trim()
    catalog = []
    catalogError = ''
    pending = false
    if (tab !== 'gifs' || query.length < 2) return
    const controller = new AbortController()
    pending = true
    const timer = setTimeout(() => {
      void searchGifCatalog(query, controller.signal).then(items => {
        if (!controller.signal.aborted) catalog = items
      }).catch(() => {
        if (!controller.signal.aborted) catalogError = 'Каталог GIF временно недоступен'
      }).finally(() => { if (!controller.signal.aborted) pending = false })
    }, 300)
    return () => { clearTimeout(timer); controller.abort() }
  })

  function findMedia<T>(items: T[], query: string, labels: (item: T) => string[]) {
    if (!query.trim()) return items
    const english = englishMediaQuery(query, annotations)
    return items.flatMap(item => {
      const fields = labels(item).flatMap(text => mediaTextFields(text, annotations))
      const score = mediaSearchScore(query, fields) * 2 || (english ? mediaSearchScore(english, fields) : 0)
      return score ? [{ item, score }] : []
    }).sort((a, b) => b.score - a.score).map(({ item }) => item)
  }

  const stickerMatches = $derived((packs ?? []).map(pack => ({
    pack,
    items: findMedia(pack.stickers, stickerQuery, item => [item.label, pack.title]),
  })).filter(group => group.items.length > 0))
  const savedMatches = $derived(findMedia(saved ?? [], gifQuery, item => [item.name, item.credit ?? '']))

  async function run(task: () => Promise<void>) {
    if (busy) return
    busy = true
    error = ''
    try { await task() }
    catch (err) { error = err instanceof Error ? err.message : 'Не удалось выполнить действие' }
    finally { busy = false }
  }

  async function save(file: File, credit?: string) {
    if (file.size > maxGifBytes) throw new Error('GIF больше 12 МБ')
    const item = await api.gifs.save(file, file.name.replace(/\.gif$/i, '').slice(0, 200), credit)
    const existing = saved ?? await api.gifs.list()
    saved = [item, ...existing.filter(current => current.id !== item.id)]
  }

  function upload(event: Event) {
    const element = event.currentTarget as HTMLInputElement
    const file = element.files?.[0]
    element.value = ''
    if (file) void run(() => save(file))
  }
</script>

<section class="media-panel" aria-label="Эмодзи, стикеры и GIF">
  <header>
    <div class="media-tabs" aria-label="Разделы панели" role="group">
      {#each tabs as option (option.id)}
        <button type="button" class="ghost" aria-pressed={tab === option.id}
          onclick={() => { tab = option.id; error = '' }}>{option.label}</button>
      {/each}
    </div>
    <button type="button" class="icon-btn ghost" aria-label="Закрыть панель" onclick={onClose}><Icon name="x" size={16} /></button>
  </header>
  {#if tab === 'emoji'}
    <div class="emoji-content"><EmojiPicker embedded onPick={onEmoji} /></div>
    <a class="source" href="https://googlefonts.github.io/noto-emoji-files/?view=docs" target="_blank" rel="noreferrer">Animated Noto Emoji · Google · CC BY 4.0</a>
  {:else if tab === 'stickers'}
    <div class="media-search">
      <input type="search" placeholder="Поиск стикеров" aria-label="Поиск стикеров" bind:value={stickerQuery} />
      <button type="button" class="icon-btn ghost" aria-label="Управление наборами" title="Управление наборами" onclick={onManageStickers}>
        <Icon name="settings" size={18} />
      </button>
    </div>
    <div class="results">
      {#each stickerMatches as group (group.pack.code)}
        <h3>{group.pack.title}</h3>
        <div class="sticker-grid">
          {#each group.items as item (item.id)}
            <button type="button" class="ghost" aria-label={item.label} title={item.label} disabled={busy}
              onclick={() => run(async () => { await onSticker(group.pack, item) })}>
              <StickerImage src={stickerUrl(group.pack.code, item.id)} mime={item.mime} label={item.label} />
            </button>
          {/each}
        </div>
      {:else}
        <p class="hint">{packs ? 'Стикеры не найдены' : 'Загрузка стикеров…'}</p>
      {/each}
    </div>
  {:else}
    <div class="media-search">
      <input type="search" placeholder="Поиск GIF" aria-label="Поиск GIF" bind:value={gifQuery} />
      <input type="file" accept="image/gif,.gif" hidden bind:this={input} onchange={upload} />
      <button type="button" class="icon-btn ghost" aria-label="Добавить свой GIF" title="Добавить свой GIF" disabled={busy}
        onclick={() => input?.click()}><Icon name="upload" size={18} /></button>
    </div>
    <div class="results">
      {#if savedMatches.length || !gifQuery.trim()}<h3>Сохранённые</h3>{/if}
      <div class="gif-grid">
        {#each savedMatches as item (item.id)}
          <div class="gif-tile">
            <button type="button" class="ghost" aria-label={`Отправить GIF ${item.name}`} title={item.name}
              disabled={busy} onclick={() => run(async () => onGif(await api.gifs.file(item), item.credit))}>
              <img src={savedGifUrl(item.id)} alt={item.name} loading="lazy" />
            </button>
            <button type="button" class="icon-btn ghost tile-action" aria-label={`Удалить GIF ${item.name}`} title="Удалить из сохранённых"
              disabled={busy} onclick={() => run(async () => {
                await api.gifs.remove(item.id)
                saved = saved?.filter(current => current.id !== item.id)
              })}><Icon name="x" size={14} /></button>
          </div>
        {/each}
      </div>
      {#if !saved?.length && !gifQuery.trim()}<p class="hint">Добавьте свой GIF или сохраните его из сообщения.</p>{/if}
      {#if gifQuery.trim().length >= 2}
        <h3>Wikimedia Commons</h3>
        {#if pending}<p class="hint">Ищем GIF…</p>{/if}
        {#if catalogError}<p class="error">{catalogError}</p>{:else if !pending && !catalog.length}<p class="hint">GIF не найдены</p>{/if}
        <div class="gif-grid">
          {#each catalog as item (item.id)}
            <div class="gif-tile">
              <button type="button" class="ghost" aria-label={`Отправить GIF ${item.name}`} title={item.name}
                disabled={busy} onclick={() => run(async () => onGif(await fetchCatalogGif(item), item.credit))}>
                <img src={item.preview} alt={item.name} loading="lazy" referrerpolicy="no-referrer" />
              </button>
              <button type="button" class="icon-btn ghost tile-action" aria-label={`Сохранить GIF ${item.name}`} title="Сохранить GIF"
                disabled={busy} onclick={() => run(async () => save(await fetchCatalogGif(item), item.credit))}><Icon name="bookmark" size={14} /></button>
              <a class="gif-credit" href={item.source} target="_blank" rel="noreferrer" title={item.credit}>{item.name}</a>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
  {#if error}<p class="error panel-error" role="alert">{error}</p>{/if}
</section>

<style>
  .media-panel { display: flex; flex-direction: column; height: 100%; min-height: 0; background: var(--surface-2); }
  header, .media-search { display: flex; align-items: center; gap: 0.3rem; padding: 0.35rem; border-bottom: 1px solid var(--border); }
  .media-tabs { display: flex; gap: 0.1rem; flex: 1; }
  .media-tabs button { border-color: transparent; min-width: 0; flex: 1; padding-inline: 0.25rem; }
  .media-tabs button[aria-pressed="true"] { background: var(--accent-dim); color: var(--accent-bright); }
  .media-search input[type="search"] {
    width: 100%;
    min-width: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
    color: var(--text);
    padding: 0.48rem 0.6rem;
    font: inherit;
    font-size: 0.86rem;
  }
  .emoji-content { flex: 1; min-height: 0; }
  .source { flex: none; font-size: 0.68rem; color: var(--text-dim); padding: 0.3rem 0.5rem; }
  .results { padding: 0.45rem; overflow-y: auto; flex: 1; }
  h3 { font-size: 0.9rem; margin: 0.45rem 0 0.35rem; }
  .sticker-grid, .gif-grid { display: grid; gap: 0.3rem; }
  .sticker-grid { grid-template-columns: repeat(4, minmax(0, 1fr)); }
  .gif-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .sticker-grid button, .gif-grid button:first-child { display: grid; place-items: center; width: 100%; padding: 0.18rem; border-color: transparent; }
  .sticker-grid button { aspect-ratio: 1; overflow: hidden; }
  .sticker-grid button :global(img), .sticker-grid button :global(svg) { width: 100%; max-height: 3.5rem; object-fit: contain; }
  .gif-tile { position: relative; min-width: 0; }
  .gif-tile img { width: 100%; aspect-ratio: 4 / 3; object-fit: contain; }
  .gif-tile .tile-action { position: absolute; inset: 0.2rem 0.2rem auto auto; background: var(--surface); width: 1.9rem; height: 1.9rem; }
  .gif-credit { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 0.7rem; color: var(--text-dim); }
  .panel-error { padding: 0.35rem; }
</style>
