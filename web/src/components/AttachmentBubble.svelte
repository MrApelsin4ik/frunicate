<script lang="ts">
  import { isAndroidApp, saveAndroidDocument } from '../lib/android'
  import { onDestroy } from 'svelte'
  import { chatStore, type FileEnvelope } from '../lib/stores/chat.svelte'
  import { lightboxStore } from '../lib/stores/lightbox.svelte'
  import { audioPlayerStore } from '../lib/stores/audioPlayer.svelte'
  import Icon from './Icon.svelte'
  import { contourClipPath } from '../lib/media/videoContour'
  import OfficePreview from './OfficePreview.svelte'
  import StickerImage from './StickerImage.svelte'

  let { chatId, file, onSendDrawing }: {
    chatId: number
    file: FileEnvelope
    onSendDrawing?: (drawing: File) => Promise<void>
  } = $props()

  let blob: Blob | undefined = $state()
  let blobUrl: string | undefined = $state()
  let loading = $state(false)
  let error = $state('')
  const lifetime = new AbortController()

  const isImage = file.mimeType.startsWith('image/')
  const isVideo = file.mimeType.startsWith('video/')
  const isAudio = file.mimeType.startsWith('audio/')
  const isPreviewable = isImage || isVideo || isAudio
  const isVoice = file.kind === 'voice'
  const isVideoCircle = file.kind === 'video-circle'
  const clip = $derived(contourClipPath(file.contour))
  const isSticker = $derived(file.kind === 'sticker')

  // H7: inline preview for a handful of office/text formats that a
  // browser (or mammoth, for docx) can render client-side without a
  // server round trip -- everything else (legacy .doc, .ppt/.pptx,
  // .xls/.xlsx) falls back to the plain download card. xlsx was
  // deliberately left out too: the only maintained client-side parser
  // (SheetJS/xlsx) has unfixed high-severity prototype-pollution/ReDoS
  // advisories and attachments come from other accounts, so it's not
  // worth the exposure for a nice-to-have preview.
  type OfficeKind = 'pdf' | 'text' | 'markdown' | 'docx'
  const officeKind: OfficeKind | undefined = (() => {
    const ext = file.filename.split('.').pop()?.toLowerCase() ?? ''
    if (file.mimeType === 'application/pdf' || ext === 'pdf') return 'pdf'
    if (ext === 'md' || ext === 'markdown') return 'markdown'
    if (file.mimeType === 'text/plain' || ext === 'txt') return 'text'
    if (ext === 'docx' || file.mimeType === 'application/vnd.openxmlformats-officedocument.wordprocessingml.document') return 'docx'
    return undefined
  })()
  let officeOpen = $state(false)

  let playing = $state(false)
  let mediaEl: HTMLVideoElement | undefined = $state()
  // item 3: an already-sent video-circle used to just toggle play/pause in
  // place, small, exactly as it was recorded -- clicking should instead
  // blow it up centered on screen (Telegram-style), same <video> element so
  // playback isn't interrupted, click again (or the backdrop) shrinks it
  // back down.
  let enlarged = $state(false)

  function onCircleClick() {
    if (enlarged) {
      enlarged = false
      return
    }
    enlarged = true
    if (mediaEl?.paused) void mediaEl.play()
  }

  function formatDuration(sec: number | undefined): string {
    const s = Math.max(0, Math.round(sec ?? 0))
    return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
  }

  function togglePlay() {
    if (!mediaEl) return
    if (mediaEl.paused) void mediaEl.play()
    else mediaEl.pause()
  }

  // Audio (voice or a plain audio attachment) plays through the shared
  // global player instead of a local <audio> element -- see
  // audioPlayer.svelte.ts -- so it keeps going when this bubble scrolls
  // out of view or the chat is switched.
  const audioActive = $derived(isAudio && audioPlayerStore.isActive(chatId, file))
  const audioPlaying = $derived(audioActive && audioPlayerStore.playing)
  const audioLoading = $derived(audioActive && audioPlayerStore.loading)
  const audioCurrentTime = $derived(audioActive ? audioPlayerStore.currentTime : 0)
  const audioDuration = $derived(audioActive && audioPlayerStore.duration > 0 ? audioPlayerStore.duration : (file.duration ?? 0))

  function toggleAudio() {
    if (audioActive) audioPlayerStore.toggle()
    else void audioPlayerStore.play(chatId, file, isVoice ? 'Голосовое сообщение' : file.filename)
  }

  async function load() {
    if (blobUrl || loading) return
    loading = true
    error = ''
    try {
      const fetched = await chatStore.downloadFile(chatId, file, lifetime.signal)
      if (lifetime.signal.aborted) return
      blob = fetched
      blobUrl = URL.createObjectURL(fetched)
    } catch {
      if (!lifetime.signal.aborted) error = 'Не удалось загрузить файл'
    } finally {
      if (!lifetime.signal.aborted) loading = false
    }
  }

  function toggleOfficePreview() {
    officeOpen = !officeOpen
    if (officeOpen) void load()
  }

  function loadNearViewport(element: HTMLElement) {
    // Previews outside a scrolling chat (for example, pinned content) can
    // still use the browser viewport as their root.
    if (typeof IntersectionObserver === 'undefined') {
      void load()
      return
    }
    const observer = new IntersectionObserver(entries => {
      if (!entries.some(entry => entry.isIntersecting)) return
      observer.disconnect()
      void load()
    }, { root: element.closest('.messages'), rootMargin: '160px 0px' })
    observer.observe(element)
    return { destroy: () => observer.disconnect() }
  }

  async function saveToDisk() {
    if (!blobUrl) await load()
    if (!blobUrl) return
    if (isAndroidApp && blob) {
      try { await saveAndroidDocument(blob, file.filename) }
      catch (failure) { error = failure instanceof Error ? failure.message : 'Не удалось сохранить файл' }
      return
    }
    const a = document.createElement('a')
    a.href = blobUrl
    a.download = file.filename
    a.click()
  }

  function formatSize(bytes: number): string {
    if (bytes < 1024) return `${bytes} Б`
    if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} КБ`
    return `${(bytes / 1024 / 1024).toFixed(1)} МБ`
  }

  onDestroy(() => {
    lifetime.abort()
    if (!blobUrl) return
    if (lightboxStore.active?.url === blobUrl) lightboxStore.close()
    URL.revokeObjectURL(blobUrl)
  })
</script>

{#if isSticker}
  <div class="message-sticker" use:loadNearViewport>
    {#if blobUrl}
      <StickerImage src={blobUrl} mime={file.mimeType} label={file.filename.replace(/\.\w+$/, '')} />
      {#if file.stickerSource === 'twemoji'}
        <a class="sticker-license" href="https://github.com/twitter/twemoji/blob/v14.0.2/LICENSE-GRAPHICS"
          target="_blank" rel="noreferrer" title="Twemoji · CC BY 4.0">Twemoji</a>
      {/if}
    {:else if error}
      <button class="ghost" type="button" onclick={load}>Скачать стикер</button>
    {/if}
  </div>
{:else if isAudio}
  <div class="attachment-preview">
    <div class="voice-player">
      <button type="button" class="icon-btn ghost voice-play" onclick={toggleAudio} aria-label={audioPlaying ? 'Пауза' : 'Воспроизвести'}>
        {#if audioLoading}
          <span class="spinner small"></span>
        {:else}
          <Icon name={audioPlaying ? 'pause' : 'play'} size={16} />
        {/if}
      </button>
      <div class="voice-info">
        {#if !isVoice}<span class="voice-filename">{file.filename}</span>{/if}
        <div class="voice-bar" class:active={audioActive}>
          {#if audioActive && audioDuration > 0}
            <div class="voice-bar-fill" style="width: {Math.min(100, (audioCurrentTime / audioDuration) * 100)}%"></div>
          {/if}
        </div>
      </div>
      <span class="voice-duration">{formatDuration(audioActive ? audioCurrentTime : (file.duration ?? 0))}{#if audioDuration > 0} / {formatDuration(audioDuration)}{/if}</span>
    </div>
  </div>
{:else if isPreviewable}
  <div class="attachment-preview" use:loadNearViewport>
    {#if blobUrl}
      {#if isVideoCircle}
        {#if enlarged}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div class="video-circle-backdrop" onclick={() => (enlarged = false)}></div>
        {/if}
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div class="video-circle-wrap" class:enlarged class:custom-contour={!!clip} onclick={onCircleClick}>
          <!-- svelte-ignore a11y_media_has_caption -->
          <video
            bind:this={mediaEl}
            src={blobUrl}
            style:clip-path={clip}
            loop
            playsinline
            onplay={() => (playing = true)}
            onpause={() => (playing = false)}
          ></video>
          {#if !playing}
            <div class="video-circle-play" style:clip-path={clip}><Icon name="play" size={22} /></div>
          {/if}
          <span class="video-circle-duration">{formatDuration(file.duration)}</span>
        </div>
      {:else if isImage}
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
        <img
          src={blobUrl}
          alt={file.filename}
          class="clickable"
          onclick={() => lightboxStore.open({ url: blobUrl!, kind: 'image', alt: file.filename, onSendDrawing })}
        />
      {:else if isVideo}
        <div class="video-wrap">
          <!-- svelte-ignore a11y_media_has_caption -->
          <video src={blobUrl} controls></video>
          <button
            type="button"
            class="icon-btn ghost video-expand"
            onclick={() => lightboxStore.open({ url: blobUrl!, kind: 'video', alt: file.filename })}
            aria-label="Открыть на весь экран"
          >
            <Icon name="maximize" size={14} />
          </button>
        </div>
      {/if}
    {:else}
      <div class="media-placeholder" class:circle={isVideoCircle} aria-busy={loading}>
        {#if error}
          <button class="ghost" type="button" onclick={load}>Повторить загрузку</button>
        {:else}
          <Icon name={isVideo ? 'camera' : 'image'} size={24} />
        {/if}
      </div>
    {/if}
  </div>
{:else if officeKind}
  <div class="office-attachment">
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div
      class="attachment-card"
      role="button"
      tabindex="0"
      onclick={toggleOfficePreview}
      onkeydown={(e) => {
        if (e.key === 'Enter') toggleOfficePreview()
      }}
    >
      <Icon name="file" size={20} />
      <div class="attachment-info">
        <span class="attachment-name">{file.filename}</span>
        <span class="attachment-size">{formatSize(file.size)}</span>
      </div>
      <Icon name="chevron-down" size={14} />
    </div>
    {#if officeOpen}
      {#if loading}
        <p class="hint">Открываем документ…</p>
      {:else if error}
        <p class="error">{error}</p>
      {:else if blob}
        <OfficePreview {blob} kind={officeKind} />
        <button type="button" class="ghost office-download" onclick={saveToDisk}>
          <Icon name="download" size={14} />
          Скачать
        </button>
      {/if}
    {/if}
  </div>
{:else}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="attachment-card"
    role="button"
    tabindex="0"
    onclick={saveToDisk}
    onkeydown={(e) => {
      if (e.key === 'Enter') void saveToDisk()
    }}
  >
    <Icon name="file" size={20} />
    <div class="attachment-info">
      <span class="attachment-name">{file.filename}</span>
      <span class="attachment-size">{formatSize(file.size)}</span>
    </div>
  </div>
  {#if error}<p class="error">{error}</p>{/if}
{/if}

<style>
  .message-sticker { position: relative; width: min(145px, 55vw); aspect-ratio: 1; }
  .sticker-license { position: absolute; right: 0; bottom: 0; font-size: 0.63rem; color: var(--text-dim); }

  .media-placeholder {
    display: grid;
    place-items: center;
    width: min(14rem, 45vw);
    max-width: 100%;
    aspect-ratio: 4 / 3;
    border-radius: var(--radius-sm);
    background: var(--surface-2);
    color: var(--text-dim);
  }
  .media-placeholder.circle {
    width: min(12rem, 45vw);
    aspect-ratio: 1;
    border-radius: 50%;
  }

  .attachment-preview img,
  .attachment-preview video {
    max-width: 100%;
    max-height: 16rem;
    border-radius: var(--radius-sm);
    display: block;
  }
  .attachment-preview img.clickable {
    cursor: zoom-in;
  }
  .video-wrap {
    position: relative;
  }
  .video-wrap video {
    max-height: 16rem;
  }
  .voice-player {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-width: 12rem;
  }
  .voice-play {
    flex-shrink: 0;
    background: var(--accent);
    color: white;
    border-color: transparent;
  }
  .voice-info {
    flex: 1;
    min-width: 6rem;
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
  }
  .voice-filename {
    font-size: 0.8rem;
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .voice-bar {
    height: 3px;
    border-radius: var(--radius-round);
    background: currentColor;
    opacity: 0.3;
    overflow: hidden;
  }
  .voice-bar.active {
    opacity: 0.5;
  }
  .voice-bar-fill {
    height: 100%;
    background: var(--accent);
    opacity: 1;
    border-radius: var(--radius-round);
  }
  .voice-duration {
    font-size: 0.75rem;
    opacity: 0.75;
    flex-shrink: 0;
    white-space: nowrap;
  }
  .video-circle-wrap {
    position: relative;
    width: 10rem;
    height: 10rem;
    border-radius: var(--radius-round);
    overflow: hidden;
    cursor: pointer;
    background: var(--surface-3);
  }
  .video-circle-wrap.enlarged {
    position: fixed;
    top: 50%;
    left: 50%;
    transform: translate(-50%, -50%);
    width: min(70vw, 70vh, 24rem);
    height: min(70vw, 70vh, 24rem);
    z-index: 201;
    box-shadow: var(--shadow-lg);
  }
  .video-circle-wrap.custom-contour {
    background: transparent;
    border-radius: 0;
    box-shadow: none;
  }
  .video-circle-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(0, 0, 0, 0.7);
    z-index: 200;
  }
  .attachment-preview .video-circle-wrap video {
    max-width: none;
    max-height: none;
    border-radius: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .video-circle-play {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    background: rgba(0, 0, 0, 0.25);
    color: white;
  }
  .video-circle-duration {
    position: absolute;
    bottom: 0.5rem;
    right: 0.6rem;
    font-size: 0.7rem;
    color: white;
    background: rgba(0, 0, 0, 0.5);
    padding: 0.05rem 0.4rem;
    border-radius: var(--radius-round);
  }
  .video-expand {
    position: absolute;
    top: 0.4rem;
    right: 0.4rem;
    width: 1.8rem;
    height: 1.8rem;
    background: rgba(0, 0, 0, 0.5);
    border-color: transparent;
    color: white;
  }
  .attachment-card {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-2);
    background: var(--surface-3);
    border-radius: var(--radius-sm);
    cursor: pointer;
  }
  .attachment-info {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .attachment-name {
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 12rem;
  }
  .attachment-size {
    font-size: 0.75rem;
    opacity: 0.75;
  }
  .office-attachment {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  .office-download {
    align-self: flex-start;
    display: flex;
    align-items: center;
    gap: var(--space-1);
    font-size: 0.8rem;
  }
</style>
