<script lang="ts">
  import { onMount } from 'svelte'
  import { api, stickerUrl, type StickerItem, type StickerPack } from '../lib/api/client'
  import { readStickerAnimation } from '../lib/stickerAnimation'
  import Icon from './Icon.svelte'
  import { createRasterSticker } from '../lib/stickerCreator'
  import StickerImage from './StickerImage.svelte'

  let { sharedCode, onSend, onClose }: {
    sharedCode?: string
    onSend?: (pack: StickerPack, item: StickerItem) => Promise<boolean>
    onClose: () => void
  } = $props()

  let packs = $state<StickerPack[]>([])
  let selected = $state('')
  let mode = $state<'pick' | 'create' | 'import'>('pick')
  let packTitle = $state('')
  let importValue = $state('')
  let uploadLabel = $state('')
  let uploadInput = $state<HTMLInputElement>()
  let images = $state<File[]>([])
  let frameDelay = $state(150)
  let preview = $state('')
  let prepared = $state<File>()
  let preparing = $state(false)

  $effect(() => {
    const file = prepared
    preview = ''
    if (!file || /\.tgs$/i.test(file.name)) return
    const url = URL.createObjectURL(file)
    preview = url
    return () => URL.revokeObjectURL(url)
  })

  function pickImages(event: Event) {
    const input = event.currentTarget as HTMLInputElement
    if (input.files?.length) images = [...input.files]
    prepared = undefined
  }

  function moveFrame(index: number, shift: number) {
    const next = [...images]
    ;[next[index], next[index + shift]] = [next[index + shift], next[index]]
    images = next
    prepared = undefined
  }

  async function prepare(): Promise<File> {
    const only = images.length === 1 ? images[0] : undefined
    if (only && /\.tgs$/i.test(only.name)) {
      await readStickerAnimation(only)
      return only
    }
    return createRasterSticker(images, frameDelay)
  }

  async function showPreview() {
    error = ''
    preparing = true
    try { prepared = await prepare() }
    catch (err) { error = err instanceof Error ? err.message : 'Не удалось создать стикер' }
    finally { preparing = false }
  }
  let busy = $state(false)
  let loading = $state(true)
  let error = $state('')
  let shareVisible = $state(false)
  let copied = $state(false)
  let removing = $state<StickerItem>()
  const pack = $derived(packs.find((item) => item.code === selected))
  const shareUrl = $derived(selected ? new URL(`#/chat/packs/${selected}`, window.location.href).href : '')

  onMount(() => { void load() })

  async function load() {
    loading = true
    try {
      packs = sharedCode ? [await api.stickers.get(sharedCode)] : await api.stickers.list()
      selected = packs[0]?.code ?? ''
    } catch {
      error = sharedCode ? 'Набор стикеров недоступен' : 'Не удалось загрузить наборы'
    } finally {
      loading = false
    }
  }

  function selectCode(code: string) {
    selected = code
    error = ''
    shareVisible = false
    copied = false
    removing = undefined
  }

  function update(next: StickerPack) {
    const found = packs.some((current) => current.code === next.code)
    packs = found ? packs.map((current) => current.code === next.code ? next : current) : [...packs, next]
    selectCode(next.code)
  }

  async function run(action: () => Promise<void>, fallback: string) {
    if (busy) return
    busy = true
    error = ''
    try {
      await action()
    } catch (err) {
      error = err instanceof Error ? err.message : fallback
    } finally {
      busy = false
    }
  }

  function create(event: SubmitEvent) {
    event.preventDefault()
    void run(async () => {
      update(await api.stickers.create(packTitle.trim()))
      packTitle = ''
      mode = 'pick'
    }, 'Не удалось создать набор')
  }

  function importPack(event: SubmitEvent) {
    event.preventDefault()
    void run(async () => {
      const input = importValue.trim()
      const code = /^(twemoji|[a-f0-9]{32})$/.test(input) ? input :
        input.match(/#\/chat\/packs\/(twemoji|[a-f0-9]{32})\/?$/)?.[1]
      if (!code) throw new Error('Укажите ссылку на набор Frunicate')
      update(await api.stickers.get(code))
      importValue = ''
      mode = 'pick'
    }, 'Не удалось загрузить набор')
  }

  function toggleInstallation() {
    if (!pack) return
    const { code, installed } = pack
    void run(async () => {
      const result = await api.stickers.install(code, !installed)
      if (!result.installed && !sharedCode) {
        packs = packs.filter((item) => item.code !== code)
        selectCode(packs[0]?.code ?? '')
      } else {
        update(result)
      }
    }, 'Не удалось изменить набор')
  }

  function upload(event: SubmitEvent) {
    event.preventDefault()
    const active = pack
    if (!active || !images.length) return
    void run(async () => {
      const file = prepared ?? await prepare()
      const sticker = await api.stickers.upload(active.code, file, uploadLabel.trim())
      update({ ...active, stickers: [...active.stickers, sticker] })
      if (uploadInput) uploadInput.value = ''
      uploadLabel = ''
      images = []
      prepared = undefined
    }, 'Не удалось добавить стикер')
  }

  function remove() {
    const active = pack
    const item = removing
    if (!active || !item) return
    void run(async () => {
      await api.stickers.remove(active.code, item.id)
      update({ ...active, stickers: active.stickers.filter((sticker) => sticker.id !== item.id) })
    }, 'Не удалось удалить стикер')
  }

  function pick(sticker: StickerItem) {
    const active = pack
    if (!active || !onSend) return
    void run(async () => {
      if (await onSend?.(active, sticker)) onClose()
    }, 'Не удалось отправить стикер')
  }

  async function share() {
    shareVisible = true
    copied = false
    try {
      await navigator.clipboard.writeText(shareUrl)
      copied = true
    } catch {
      // The selectable link supports browsers without clipboard permission.
    }
  }
</script>

<svelte:window onkeydown={(event) => { if (event.key === 'Escape' && !busy) onClose() }} />

<div class="modal-overlay" role="presentation" onclick={(event) => { if (event.target === event.currentTarget && !busy) onClose() }}>
  <div class="card stack stickers-modal" role="dialog" aria-modal="true" aria-labelledby="stickers-title">
    <div class="row heading">
      <h2 id="stickers-title">Стикеры</h2>
      <button class="icon-btn ghost" type="button" aria-label="Закрыть стикеры" disabled={busy} onclick={onClose}>
        <Icon name="x" size={18} />
      </button>
    </div>

    {#if loading}
      <p class="hint" role="status">Загрузка наборов…</p>
    {:else if mode === 'create'}
      <form class="stack" onsubmit={create}>
        <label>Название набора <input bind:value={packTitle} maxlength="60" required /></label>
        <div class="row controls">
          <button type="button" disabled={busy} onclick={() => (mode = 'pick')}>Назад</button>
          <button type="submit" class="primary" disabled={busy}>Создать набор</button>
        </div>
      </form>
    {:else if mode === 'import'}
      <form class="stack" onsubmit={importPack}>
        <label>Ссылка на набор <input bind:value={importValue} required /></label>
        <div class="row controls">
          <button type="button" disabled={busy} onclick={() => (mode = 'pick')}>Назад</button>
          <button type="submit" class="primary" disabled={busy}>Открыть набор</button>
        </div>
      </form>
    {:else}
      {#if !sharedCode}
        <div class="row pack-select">
          <select aria-label="Набор стикеров" value={selected} disabled={busy} onchange={(event) => selectCode(event.currentTarget.value)}>
            {#each packs as item (item.code)}<option value={item.code}>{item.title}</option>{/each}
          </select>
          <button type="button" class="icon-btn ghost" aria-label="Новый набор" title="Новый набор" disabled={busy}
            onclick={() => { error = ''; mode = 'create' }}><Icon name="plus" size={18} /></button>
          <button type="button" class="icon-btn ghost" aria-label="Открыть по ссылке" title="Открыть по ссылке" disabled={busy}
            onclick={() => { error = ''; mode = 'import' }}><Icon name="link" size={18} /></button>
        </div>
      {/if}
      {#if pack}
        <div class="row pack-heading">
          {#if sharedCode}<h3>{pack.title}</h3>{/if}
          <button type="button" class="ghost" onclick={share}>Поделиться</button>
          {#if pack.code !== 'twemoji' && !pack.owned}
            <button type="button" class:primary={!pack.installed} disabled={busy} onclick={toggleInstallation}>
              {pack.installed ? 'Убрать набор' : 'Добавить набор'}
            </button>
          {/if}
        </div>
        {#if shareVisible}
          <label>Ссылка <input value={shareUrl} readonly onclick={(event) => event.currentTarget.select()} /></label>
          {#if copied}<p class="hint" role="status">Ссылка скопирована</p>{/if}
        {/if}
        {#if pack.attribution}
          <a class="hint" href="https://github.com/twitter/twemoji/blob/v14.0.2/LICENSE-GRAPHICS" target="_blank" rel="noreferrer">{pack.attribution}</a>
        {/if}
        {#if pack.stickers.length}
          <div class="sticker-grid">
            {#each pack.stickers as sticker (sticker.id)}
              <div class="sticker-tile">
                {#if onSend && pack.installed}
                  <button class="ghost sticker-tile-preview" type="button" aria-label={`Отправить стикер ${sticker.label}`}
                    title={sticker.label} disabled={busy} onclick={() => pick(sticker)}>
                    <StickerImage src={stickerUrl(pack.code, sticker.id)} mime={sticker.mime} label={sticker.label} />
                  </button>
                {:else}
                  <div class="sticker-tile-preview">
                    <StickerImage src={stickerUrl(pack.code, sticker.id)} mime={sticker.mime} label={sticker.label} />
                  </div>
                {/if}
                {#if pack.owned}
                  <button class="icon-btn ghost sticker-tile-remove" type="button" aria-label={`Удалить стикер ${sticker.label}`}
                    disabled={busy} onclick={() => (removing = sticker)}><Icon name="x" size={13} /></button>
                {/if}
              </div>
            {/each}
          </div>
        {:else}
          <p class="hint">В наборе пока нет стикеров.</p>
        {/if}
        {#if pack.owned}
          {#if removing}
            <div class="row controls">
              <span>Удалить «{removing.label}»?</span>
              <button type="button" disabled={busy} onclick={() => (removing = undefined)}>Отмена</button>
              <button type="button" class="danger" disabled={busy} onclick={remove}>Удалить</button>
            </div>
          {/if}
          <form class="stack pack-upload" onsubmit={upload}>
            <label>Изображения для стикера
              <input type="file" accept=".png,.apng,.webp,.gif,.tgs,image/png,image/apng,image/webp,image/gif"
                bind:this={uploadInput} onchange={pickImages} multiple disabled={busy || preparing} required />
            </label>
            <small class="hint">Один PNG с прозрачным фоном, готовая анимация GIF, APNG, WebP или TGS, либо до 12 кадров PNG/WebP.</small>
            {#if images.length > 1}
              <ol class="sticker-frames">
                {#each images as image, index}
                  <li class="row">
                    <span>{image.name}</span>
                    <button type="button" class="icon-btn ghost" aria-label={`Кадр ${index + 1} раньше`} disabled={index === 0 || busy || preparing}
                      onclick={() => moveFrame(index, -1)}>↑</button>
                    <button type="button" class="icon-btn ghost" aria-label={`Кадр ${index + 1} позже`} disabled={index === images.length - 1 || busy || preparing}
                      onclick={() => moveFrame(index, 1)}>↓</button>
                  </li>
                {/each}
              </ol>
              <label class="row">Миллисекунд на кадр
                <input type="number" min="60" max="2000" bind:value={frameDelay} oninput={() => (prepared = undefined)} disabled={busy || preparing} />
              </label>
            {/if}
            {#if images.length && !(images.length === 1 && /\.tgs$/i.test(images[0].name))}
              <button type="button" class="ghost" disabled={busy || preparing} onclick={showPreview}>Предпросмотр</button>
            {/if}
            {#if preview}<img class="sticker-preview" src={preview} alt="Предпросмотр стикера" />{/if}
            <div class="row pack-upload-label">
              <input aria-label="Подпись стикера" placeholder="Подпись" bind:value={uploadLabel} maxlength="60" />
              <button type="submit" disabled={busy}>Добавить стикер</button>
            </div>
          </form>
        {/if}
      {/if}
    {/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
  </div>
</div>

<style>
  .stickers-modal { width: min(540px, 94vw); max-height: 92dvh; overflow: auto; padding: 0.9rem; }
  .heading, .controls { justify-content: space-between; }
  h2, h3 { margin: 0; }
  .pack-select select { flex: 1; min-width: 0; }
  .pack-heading { justify-content: flex-end; }
  .pack-heading h3 { flex: 1; overflow-wrap: anywhere; }
  .sticker-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(68px, 1fr)); gap: 0.35rem; }
  .sticker-tile { position: relative; min-width: 0; }
  .sticker-tile-preview { display: block; width: 100%; height: 78px; padding: 0.4rem; }
  .sticker-tile-remove { position: absolute; right: 0; top: 0; background: var(--surface); min-width: 24px; min-height: 24px; padding: 0.15rem; }
  .pack-upload { border-top: 1px solid var(--border); padding-top: 0.6rem; }
  label { display: grid; gap: 0.25rem; }
  .sticker-frames { margin: 0; padding-left: 1.25rem; max-height: 10rem; overflow-y: auto; }
  .sticker-frames span { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sticker-preview { width: 6rem; height: 6rem; object-fit: contain; align-self: center; background: var(--surface-2); }
  .pack-upload-label input { flex: 1; min-width: 0; }
  .pack-upload input[type=file] { min-width: 0; width: 100%; }
</style>
