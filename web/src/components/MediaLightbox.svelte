<script lang="ts">
  import { onDestroy } from 'svelte'
  import { lightboxStore, type LightboxMedia } from '../lib/stores/lightbox.svelte'
  import Icon from './Icon.svelte'
  import PhotoDrawing from './PhotoDrawing.svelte'
  import VideoPlayback from './VideoPlayback.svelte'

  const media = $derived(lightboxStore.active)
  let stageWidth = $state(0)
  let stageHeight = $state(0)
  let width = $state(0)
  let height = $state(0)
  let rotation = $state(0)
  let mirrored = $state(false)
  let drawing = $state(false)
  let closeButton = $state<HTMLButtonElement>()
  let dialog = $state<HTMLDivElement>()
  let nativeFullscreen = $state(false)
  let inlineFullscreen = $state(false)
  const fullscreen = $derived(nativeFullscreen || inlineFullscreen)
  let fullscreenError = $state('')
  let chromeVisible = $state(true)
  let chromeTimer: ReturnType<typeof setTimeout>
  let revealOnTap = false
  const sideways = $derived(rotation % 180 !== 0)
  const scale = $derived(Math.min(1, stageWidth / ((sideways ? height : width) || 1), stageHeight / ((sideways ? width : height) || 1)))
  const transform = $derived(`scaleX(${mirrored ? -1 : 1}) rotate(${rotation}deg)`)

  $effect.pre(() => {
    void media
    rotation = 0
    mirrored = false
    drawing = false
    fullscreenError = ''
    inlineFullscreen = false
    width = 0
    height = 0
  })

  $effect(() => {
    closeButton?.focus()
  })

  function revealChrome() {
    clearTimeout(chromeTimer)
    chromeVisible = true
    if (!fullscreen) return
    chromeTimer = setTimeout(() => {
      chromeVisible = false
      if (dialog?.contains(document.activeElement)) dialog.focus({ preventScroll: true })
    }, 3500)
  }

  function videoSurfaceAction() {
    const visible = chromeVisible && !revealOnTap
    revealOnTap = false
    revealChrome()
    return visible || !fullscreen
  }

  onDestroy(() => clearTimeout(chromeTimer))

  function onKeydown(event: KeyboardEvent) {
    if (!media || drawing) return
    if (event.key === 'Escape') {
      if (nativeFullscreen) return
      event.preventDefault()
      if (inlineFullscreen) {
        inlineFullscreen = false
        revealChrome()
      } else lightboxStore.close()
    } else if (fullscreen) revealChrome()
  }

  function updateFullscreen() {
    nativeFullscreen = document.fullscreenElement === dialog
    revealOnTap = false
    revealChrome()
  }

  async function toggleFullscreen() {
    if (!dialog) return
    fullscreenError = ''
    if (nativeFullscreen) {
      try {
        await document.exitFullscreen()
      } catch {
        fullscreenError = 'Не удалось выйти из полноэкранного режима'
      }
      return
    }
    if (!inlineFullscreen && document.fullscreenEnabled && dialog.requestFullscreen) {
      try {
        await dialog.requestFullscreen()
        return
      } catch {
        // Keep the custom player and its controls when native fullscreen is unavailable.
      }
    }
    inlineFullscreen = !inlineFullscreen
    revealOnTap = false
    revealChrome()
  }

  async function sendDrawing(file: File, original: LightboxMedia) {
    await original.onSendDrawing?.(file)
    if (lightboxStore.active === original) lightboxStore.close()
  }
</script>

<svelte:window onkeydown={onKeydown} />
<svelte:document onfullscreenchange={updateFullscreen} />

{#if media}
  {#if drawing && media.onSendDrawing}
    {@const original = media}
    <PhotoDrawing url={original.url} name={original.alt ?? 'photo'} {rotation} {mirrored}
      onSend={(file) => sendDrawing(file, original)} onClose={() => (drawing = false)} />
  {:else}
    <div class="lightbox-overlay" class:fullscreen class:chrome-hidden={fullscreen && !chromeVisible} bind:this={dialog}
      role="dialog" aria-modal="true" tabindex="-1" aria-label={media.kind === 'image' ? 'Просмотр фото' : 'Просмотр видео'}
      onpointermove={(event) => { if (fullscreen && event.pointerType !== 'touch') revealChrome() }}
      onpointerdown={(event) => { revealOnTap = fullscreen && !chromeVisible && event.pointerType === 'touch' }}
      onpointercancel={() => (revealOnTap = false)}
      onfocusin={(event) => { if (fullscreen && event.target !== dialog) revealChrome() }}>
      <header class="lightbox-toolbar" inert={fullscreen && !chromeVisible}>
        <span class="lightbox-filename">{media.alt ?? ''}</span>
        {#if media.kind === 'image' && media.onSendDrawing}
          <button class="icon-btn ghost" type="button" onclick={() => (drawing = true)} aria-label="Рисовать на фото" title="Рисовать на фото">
            <Icon name="brush" size={20} />
          </button>
        {/if}
        <button class="icon-btn ghost" type="button" onclick={() => (rotation = (rotation + 90) % 360)} aria-label="Повернуть" title="Повернуть">
          <Icon name="rotate" size={19} />
        </button>
        <button class="icon-btn ghost" type="button" onclick={() => (mirrored = !mirrored)} aria-label="Отразить" aria-pressed={mirrored} title="Отразить">
          <Icon name="mirror" size={19} />
        </button>
        {#if media.kind === 'video'}
          <button class="icon-btn ghost" type="button" onclick={toggleFullscreen}
            aria-label={fullscreen ? 'Выйти из полноэкранного режима' : 'Полноэкранный режим'}>
            <Icon name={fullscreen ? 'minimize' : 'maximize'} size={19} />
          </button>
        {/if}
        <button bind:this={closeButton} class="icon-btn ghost" type="button" onclick={() => lightboxStore.close()} aria-label="Закрыть">
          <Icon name="x" size={21} />
        </button>
      </header>
      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div class="lightbox-stage" bind:clientWidth={stageWidth} bind:clientHeight={stageHeight}
        onclick={(event) => { if (event.target === event.currentTarget) lightboxStore.close() }}>
        {#if media.kind === 'image'}
          <img src={media.url} alt={media.alt ?? ''} style:width={width * scale + 'px'} style:height={height * scale + 'px'}
            style:transform={transform} onload={(event) => {
              width = (event.currentTarget as HTMLImageElement).naturalWidth
              height = (event.currentTarget as HTMLImageElement).naturalHeight
            }} />
        {:else}
          {#key media.url}
            <VideoPlayback url={media.url} {rotation} {mirrored} {fullscreen} {chromeVisible} onSurfaceAction={videoSurfaceAction} />
          {/key}
        {/if}
      </div>
      {#if fullscreenError}<p class="lightbox-error" role="alert">{fullscreenError}</p>{/if}
    </div>
  {/if}
{/if}

<style>
  .lightbox-overlay {
    position: fixed;
    inset: 0;
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
    z-index: 200;
    background: #101116f7;
    color: #f3f4f7;
  }
  .lightbox-toolbar {
    display: flex;
    align-items: center;
    gap: 0.3rem;
    padding: max(0.5rem, env(safe-area-inset-top)) max(0.75rem, env(safe-area-inset-right)) 0.5rem max(0.75rem, env(safe-area-inset-left));
    background: #20222a;
  }
  .lightbox-overlay.fullscreen {
    grid-template-rows: minmax(0, 1fr);
    background: #101116;
  }
  .fullscreen .lightbox-toolbar {
    position: absolute;
    inset: 0 0 auto;
    z-index: 2;
    transition: opacity 160ms ease;
  }
  .chrome-hidden .lightbox-toolbar { opacity: 0; pointer-events: none; }
  .fullscreen .lightbox-stage { margin: 0; }
  .lightbox-toolbar button { flex: none; }
  .lightbox-filename {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.85rem;
    color: #cacdd8;
  }
  .lightbox-stage {
    min-height: 0;
    display: grid;
    grid-template: minmax(0, 1fr) / minmax(0, 1fr);
    place-items: center;
    overflow: hidden;
    margin: 0.5rem;
  }
  img { display: block; max-width: none; }
  .lightbox-error { margin: 0.3rem 0.75rem; color: #ffaaa5; }
</style>
