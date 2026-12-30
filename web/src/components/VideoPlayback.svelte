<script lang="ts">
  import Icon from './Icon.svelte'

  let { url, rotation, mirrored, fullscreen = false, chromeVisible = true, onSurfaceAction }: {
    url: string
    rotation: number
    mirrored: boolean
    fullscreen?: boolean
    chromeVisible?: boolean
    onSurfaceAction?: () => boolean
  } = $props()
  let video = $state<HTMLVideoElement>()
  let stageWidth = $state(0)
  let stageHeight = $state(0)
  let width = $state(0)
  let height = $state(0)
  let paused = $state(true)
  let time = $state(0)
  let duration = $state(0)
  let volume = $state(1)
  let muted = $state(false)
  let speed = $state(1)
  let error = $state('')
  const speeds = [0.5, 0.75, 1, 1.25, 1.5, 1.75, 2, 2.5, 3]
  const sideways = $derived(rotation % 180 !== 0)
  const scale = $derived(Math.min(stageWidth / ((sideways ? height : width) || 1), stageHeight / ((sideways ? width : height) || 1)))

  function readTime() {
    if (!video) return
    time = video.currentTime
    const end = video.seekable.length ? video.seekable.end(video.seekable.length - 1) : 0
    duration = Number.isFinite(video.duration) ? video.duration : end
  }

  function metadata() {
    if (!video) return
    width = video.videoWidth
    height = video.videoHeight
    readTime()
  }

  function formatTime(seconds: number) {
    const whole = Math.max(0, Math.floor(seconds))
    return `${Math.floor(whole / 60)}:${String(whole % 60).padStart(2, '0')}`
  }

  function togglePlay() {
    if (!video) return
    if (video.paused) void video.play().catch(() => (error = 'Не удалось воспроизвести видео'))
    else video.pause()
  }

  function seek(next: number) {
    if (!video || !duration) return
    video.currentTime = Math.max(0, Math.min(duration, next))
    readTime()
  }

  function keydown(event: KeyboardEvent) {
    if (!video || event.ctrlKey || event.altKey || event.metaKey || event.shiftKey) return
    if (!video.closest('[role="dialog"]')?.contains(document.activeElement)) return
    if (event.target instanceof HTMLElement && event.target.closest('input,select,textarea')) return
    if (event.key === ' ' && event.target instanceof HTMLButtonElement) return
    switch (event.key.toLowerCase()) {
      case ' ':
      case 'k': togglePlay(); break
      case 'arrowleft': seek(time - 5); break
      case 'arrowright': seek(time + 5); break
      case 'm': muted = !muted; break
      default: return
    }
    event.preventDefault()
  }
</script>

<svelte:window onkeydown={keydown} />

<div class="viewer-video" class:fullscreen class:chrome-hidden={fullscreen && !chromeVisible}>
  <div class="viewer-video-stage" bind:clientWidth={stageWidth} bind:clientHeight={stageHeight}>
    <!-- svelte-ignore a11y_media_has_caption -->
    <video bind:this={video} src={url} autoplay playsinline preload="metadata"
      bind:paused bind:volume bind:muted bind:playbackRate={speed}
      style:width={width * scale + 'px'} style:height={height * scale + 'px'}
      style:transform={`scaleX(${mirrored ? -1 : 1}) rotate(${rotation}deg)`}
      onloadedmetadata={metadata} onresize={metadata} ondurationchange={readTime} onprogress={readTime} ontimeupdate={readTime}
      onplaying={() => (error = '')} onerror={() => (error = 'Не удалось открыть видео')}></video>
    <button class="video-surface-btn" type="button" onclick={() => { if (onSurfaceAction?.() !== false) togglePlay() }} aria-label={paused ? 'Воспроизвести видео' : 'Приостановить видео'}>
      {#if paused}<span><Icon name="play" size={28} /></span>{/if}
    </button>
  </div>
  {#if error}<p class="video-error" role="alert">{error}</p>{/if}
  <footer class="video-controls" inert={fullscreen && !chromeVisible}>
    <input type="range" class="video-seek" aria-label="Позиция видео" min="0" max={duration || 1} step="0.01"
      value={Math.min(duration, time)} style:--fill={duration ? Math.min(100, time / duration * 100) + '%' : '0%'}
      disabled={!duration} oninput={event => seek(event.currentTarget.valueAsNumber)} />
    <div class="video-controls-row">
      <button type="button" class="icon-btn ghost" onclick={togglePlay} aria-label={paused ? 'Воспроизвести' : 'Пауза'}>
        <Icon name={paused ? 'play' : 'pause'} size={20} />
      </button>
      <span class="video-time">{formatTime(time)} / {formatTime(duration)}</span>
      <span class="video-spacer"></span>
      <button type="button" class="icon-btn ghost" onclick={() => {
        if (!volume) {
          volume = 1
          muted = false
        } else {
          muted = !muted
        }
      }} aria-label={muted || !volume ? 'Включить звук' : 'Выключить звук'}>
        <Icon name={muted || !volume ? 'volume-off' : 'volume'} size={18} />
      </button>
      <input class="video-volume" type="range" min="0" max="1" step="0.05" value={muted ? 0 : volume}
        style:--fill={(muted ? 0 : volume * 100) + '%'}
        oninput={event => { volume = event.currentTarget.valueAsNumber; muted = false }} aria-label="Громкость" />
      <select bind:value={speed} aria-label="Скорость воспроизведения">
        {#each speeds as option}
          <option value={option}>{option.toLocaleString('ru-RU')}×</option>
        {/each}
      </select>
    </div>
  </footer>
</div>

<style>
  .viewer-video {
    align-self: stretch;
    justify-self: stretch;
    display: grid;
    grid-template-rows: minmax(0, 1fr) auto auto;
    min-height: 0;
  }
  .viewer-video.fullscreen { position: relative; grid-template-rows: minmax(0, 1fr); }
  .fullscreen .video-controls {
    position: absolute;
    inset: auto 0 max(0.35rem, env(safe-area-inset-bottom));
    transition: opacity 160ms ease;
  }
  .chrome-hidden .video-controls, .chrome-hidden .video-surface-btn span { opacity: 0; pointer-events: none; }
  .viewer-video-stage {
    position: relative;
    min-height: 0;
    display: grid;
    grid-template: minmax(0, 1fr) / minmax(0, 1fr);
    place-items: center;
    overflow: hidden;
  }
  video { display: block; max-width: none; }
  .video-surface-btn {
    position: absolute;
    inset: 0;
    display: grid;
    place-items: center;
    background: transparent;
    border: 0;
  }
  .video-surface-btn:not(:focus-visible):hover { background: transparent; }
  .video-surface-btn span {
    display: grid;
    place-items: center;
    width: 3.5rem;
    height: 3.5rem;
    border-radius: 50%;
    background: #17181ed9;
    color: white;
  }
  .video-error { margin: 0.35rem; color: #ffaaa5; }
  .video-controls {
    grid-row: 3;
    width: min(100%, 780px);
    margin-inline: auto;
    padding: 0.35rem max(0.55rem, env(safe-area-inset-right)) max(0.4rem, env(safe-area-inset-bottom)) max(0.55rem, env(safe-area-inset-left));
    background: #20222a;
    border-radius: 0.7rem;
  }
  .video-seek { width: 100%; display: block; }
  .video-controls-row { display: flex; align-items: center; gap: 0.4rem; }
  .video-spacer { flex: 1; }
  .video-time { color: #cacdd8; font-size: 0.82rem; font-variant-numeric: tabular-nums; white-space: nowrap; }
  .video-volume { width: clamp(2rem, 12vw, 6rem); }
  select { width: auto; min-width: 4.25rem; }
</style>
