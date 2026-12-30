<script lang="ts">
  import { isAndroidApp, saveAndroidDocument } from '../lib/android'
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import { conferenceArchive, recordingTime, type Recording } from '../lib/conference/archive'
  import { RecordingPlayback, type PlaybackState } from '../lib/conference/playback'
  import { exportLayout, loadConferenceView, saveConferenceView, type ConferenceView } from '../lib/conference/view'
  import ExportViewDialog, { type ExportChoice } from './ExportViewDialog.svelte'
  import { chatStore } from '../lib/stores/chat.svelte'

  let { recording, trackURL, room, shared = false }: {
    recording: Recording
    trackURL: (track: string) => string
    room?: string
    // A shared-link viewer is authorised by a cookie, not a session, so the
    // export has to go through the public route.
    shared?: boolean
  } = $props()

  let canvas: HTMLCanvasElement
  let playback = $state<RecordingPlayback>()
  let playState = $state<PlaybackState>({ playing: false, exporting: false, buffering: false, position: 0 })
  let error = $state('')
  let download = $state<{ url: string; name: string; blob: Blob }>()
  let excluded = $state<string[]>([])
  // The view starts from the last arrangement used in this conference, so the
  // player opens the way the user left it (requirement 2026-12-09).
  let view = $state<ConferenceView>(loadConferenceView(room))
  let hideCameras = $state(view.hideCameras)
  let hideScreens = $state(view.hideScreens)
  let hideBroadcasts = $state(view.hideBroadcasts)
  let includeChat = $state(view.includeChat)
  // 'sync' = the chat reveals messages as the recording reaches them.
  let chatMode = $state<'sync' | 'all'>('sync')
  let exporting = $state(false)
  let exportError = $state('')
  let exportReady = $state<{ url: string; name: string }>()
  // The download dialog starts from the view last used in this conference.
  let exportDialogOpen = $state(false)
  let exportChoice = $state<ExportChoice>({ layout: exportLayout(view), includeChat: view.includeChat })
  // The grid gives each participant a tile; clicking one pins it full-frame.
  let focused = $state<string>()
  let fullscreen = $state(false)
  let stage = $state<HTMLDivElement>()
  const participants = $derived([...new Map(recording.tracks
    .filter(track => track.kind === 'camera' || track.kind === 'screen' || track.kind === 'broadcast')
    .map(track => [track.username, track.displayName])).entries()])
  const duration = $derived(recording.durationMs / 1000)
  const voices = $derived([...new Map(recording.tracks
    .filter(track => track.kind === 'audio' || track.kind === 'broadcast')
    .map(track => [track.username, track.displayName])).entries()])
  const hasCameras = $derived(recording.tracks.some(track => track.kind === 'camera'))
  const hasScreens = $derived(recording.tracks.some(track => track.kind === 'screen'))
  const obsTracks = $derived(recording.tracks.filter(track => track.kind === 'broadcast'))
  const selected = $derived(recording.tracks.filter(track =>
    track.kind === 'audio' ? !excluded.includes(track.username) :
      track.kind === 'camera' ? !hideCameras : track.kind === 'screen' ? !hideScreens :
        !hideBroadcasts && (track.mime.startsWith('video/') || !excluded.includes(track.username))))
  const video = $derived(selected.some(track => track.mime.startsWith('video/')))

  // Persist the view so the next conference starts from it.
  $effect(() => {
    const next: ConferenceView = {
      layout: view.layout, includeChat, hideCameras, hideScreens, hideBroadcasts,
    }
    view = { ...next }
    saveConferenceView(room, next)
  })

  function setLayout(layout: ConferenceView['layout']) {
    view = { ...view, layout }
    playback?.setLayout(layout)
  }

  // Chat is not stored inside the recording; it is replayed from the
  // conference chat, offset by the recording's own start time.
  let chat = $state<{ id: number; from: string; displayName: string; text: string; offset: number }[]>([])
  let chatError = $state('')

  onMount(() => {
    if (!room) return
    let cancelled = false
    void chatStore.conferenceTranscript(room).then(messages => {
      if (cancelled) return
      const origin = recording.startedAt * 1000
      chat = messages
        .filter(message => message.at >= origin)
        .map(message => ({
          id: message.id,
          from: message.from,
          displayName: message.from,
          text: message.text,
          offset: Math.max(0, (message.at - origin) / 1000),
        }))
    }).catch(() => { if (!cancelled) chatError = 'Не удалось загрузить чат конференции' })
    return () => { cancelled = true }
  })

  onMount(() => {
    try {
      playback = new RecordingPlayback(recording, canvas, trackURL, next => { playState = next }, message => { error = message },
        blob => {
          if (download) URL.revokeObjectURL(download.url)
          const extension = blob.type.endsWith('mp4') ? 'mp4' : 'webm'
          download = { url: URL.createObjectURL(blob), name: `${recording.name}.${extension}`, blob }
        })
      // The stored view must be applied to the player, otherwise it always
      // opened as a grid regardless of what the user last used.
      playback.setLayout(view.layout)
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось открыть проигрыватель'
    }
    return () => {
      playback?.destroy()
      if (download) URL.revokeObjectURL(download.url)
    }
  })

  function pin(username: string | undefined) {
    focused = focused === username ? undefined : username
    playback?.setFocused(focused)
    if (focused && view.layout !== 'solo') setLayout('solo')
  }

  async function toggleFullscreen() {
    if (!stage) return
    try {
      if (document.fullscreenElement) await document.exitFullscreen()
      else await stage.requestFullscreen()
      fullscreen = Boolean(document.fullscreenElement)
    } catch {
      error = 'Браузер не разрешил полноэкранный режим'
    }
  }

  $effect(() => { playback?.select(selected, excluded) })

  function setVoice(username: string, play: boolean) {
    excluded = play ? excluded.filter(name => name !== username) : [...excluded, username]
  }

  async function playPause() {
    if (playState.playing) playback?.pause()
    else await playback?.play()
  }

  /** Keyboard seeking: space toggles playback, arrows move ±5s, Home/End jump. */
  function onKeydown(event: KeyboardEvent) {
    if (!playback || exporting) return
    const target = event.target as HTMLElement | null
    if (target && /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName)) return
    switch (event.key) {
      case ' ':
        event.preventDefault()
        void playPause()
        break
      case 'ArrowLeft':
        event.preventDefault()
        playback.seek(playState.position - 5)
        break
      case 'ArrowRight':
        event.preventDefault()
        playback.seek(playState.position + 5)
        break
      case 'Home':
        event.preventDefault()
        playback.seek(0)
        break
      case 'End':
        event.preventDefault()
        playback.seek(duration)
        break
    }
  }

  async function exportFile(choice: ExportChoice) {
    error = ''
    exportError = ''
    exportDialogOpen = false
    if (exportReady) URL.revokeObjectURL(exportReady.url)
    if (download) URL.revokeObjectURL(download.url)
    download = undefined
    exporting = true
    try {
      // Server-side assembly: the file is produced once and cached, so a 2h
      // recording downloads in seconds instead of replaying for 2h.
      // Chat is sent already decrypted; the server only burns it in.
      const body = {
        layout: choice.layout,
        voices: excluded,
        chat: choice.includeChat
          ? chat.map(message => ({ offsetMs: Math.round(message.offset * 1000), name: message.displayName, text: message.text }))
          : undefined,
      }
      const blob = shared
        ? await conferenceArchive.publicMix(recording.id, body)
        : await conferenceArchive.mix(recording.id, body)
      if (!blob.size) throw new Error('Сервер вернул пустой файл')
      download = { url: URL.createObjectURL(blob), name: `${recording.name}.mp4`, blob }
      // Remember the choice for the next recording of this conference.
      if (room) saveConferenceView(room, { ...view, layout: choice.layout, includeChat: choice.includeChat })
    } catch (failure) {
      exportError = failure instanceof Error ? failure.message : 'Не удалось собрать запись'
    } finally {
      exporting = false
    }
  }
</script>

<section class="recording-viewer" aria-label="Проигрыватель записи" onkeydown={onKeydown} tabindex="0">
  <div class="recording-stage" class:audio-only={!video} bind:this={stage}>
    <canvas bind:this={canvas} width="960" height="540" aria-label="Видео конференции"></canvas>
    {#if !video}<span><Icon name="volume" size={24} /> Только звук</span>{/if}
  </div>
  <div class="view-switch" role="group" aria-label="Вид записи">
    <button type="button" class="ghost" aria-pressed={view.layout === 'grid'} onclick={() => setLayout('grid')}>
      <Icon name="grid" size={15} /> Сетка
    </button>
    <button type="button" class="ghost" aria-pressed={view.layout === 'sidebar'} onclick={() => setLayout('sidebar')}>
      <Icon name="columns" size={15} /> Главный крупно
    </button>
    <button type="button" class="ghost" aria-pressed={view.layout === 'screen'} onclick={() => setLayout('screen')}>
      <Icon name="screen-share" size={15} /> Экран
    </button>
    <button type="button" class="ghost" aria-pressed={view.layout === 'solo'} onclick={() => setLayout('solo')}>
      <Icon name="maximize" size={15} /> Один участник
    </button>
    <button type="button" class="ghost" onclick={() => void toggleFullscreen()} aria-label="На весь экран">
      <Icon name={fullscreen ? 'minimize' : 'maximize'} size={15} /> {fullscreen ? 'Свернуть' : 'На весь экран'}
    </button>
  </div>
  {#if participants.length > 1}
    <div class="participant-pins" role="group" aria-label="Кого показывать крупно">
      <button type="button" class="ghost" aria-pressed={!focused} onclick={() => pin(undefined)}>Все</button>
      {#each participants as [username, name] (username)}
        <button type="button" class="ghost" aria-pressed={focused === username}
          onclick={() => pin(username)}>{name}</button>
      {/each}
    </div>
  {/if}
  <div class="playback-controls">
    <button type="button" class="icon-btn ghost" disabled={!playback || exporting || !selected.length}
      aria-label={playState.playing ? 'Пауза' : 'Воспроизвести запись'} onclick={() => void playPause()}>
      <Icon name={playState.playing ? 'pause' : 'play'} size={20} />
    </button>
    <span>{recordingTime(playState.position)}</span>
    <input type="range" min="0" max={duration} step="0.05" value={playState.position} disabled={!playback || exporting}
      aria-label="Позиция воспроизведения" oninput={(event) => playback?.seek(event.currentTarget.valueAsNumber)} />
    <span>{recordingTime(duration)}</span>
  </div>
  <details>
    <summary>Звук и видео</summary>
    <fieldset disabled={exporting}>
      {#if voices.length}
        <div class="mix-options">
          <button type="button" onclick={() => (excluded = [])}>Все голоса</button>
          {#if voices.some(([username]) => username === recording.ownerUsername)}
            <button type="button" onclick={() => (excluded = voices.map(([username]) => username).filter(username => username !== recording.ownerUsername))}>Только голос организатора</button>
          {/if}
          <button type="button" onclick={() => (excluded = voices.map(([username]) => username))}>Без звука</button>
        </div>
      {/if}
      {#each voices as [username, name] (username)}
        <label><input type="checkbox" checked={!excluded.includes(username)}
          onchange={(event) => setVoice(username, event.currentTarget.checked)} /> Голос {name}</label>
      {/each}
      {#if hasCameras}<label><input type="checkbox" bind:checked={hideCameras} /> Убрать камеры</label>{/if}
      {#if hasScreens}<label><input type="checkbox" bind:checked={hideScreens} /> Убрать демонстрацию экрана</label>{/if}
      {#if obsTracks.length}<label><input type="checkbox" bind:checked={hideBroadcasts} /> Убрать трансляции OBS</label>{/if}
    </fieldset>
  </details>
  <details>
    <summary>Чат конференции</summary>
    <div class="audio-mode" role="group" aria-label="Режим чата">
      <button type="button" class="ghost" aria-pressed={chatMode === 'sync'}
        onclick={() => (chatMode = 'sync')}>По времени записи</button>
      <button type="button" class="ghost" aria-pressed={chatMode === 'all'}
        onclick={() => (chatMode = 'all')}>Весь чат</button>
    </div>
    <p class="hint">
      {chatMode === 'sync'
        ? 'Сообщения появляются по мере записи — как они приходили в конференции.'
        : 'Чат показан целиком, его можно читать независимо от позиции записи.'}
    </p>
    {#if chatError}
      <p class="error" role="alert">{chatError}</p>
    {:else if chat.length}
      <ul class="chat-log">
        {#each (chatMode === 'sync' ? chat.filter(message => message.offset <= playState.position) : chat) as message (message.id)}
          <li><span class="chat-time">{recordingTime(message.offset)}</span>
            <b>{message.displayName}</b> {message.text}</li>
        {/each}
      </ul>
    {:else}
      <p class="hint">В этой конференции не было сообщений чата.</p>
    {/if}
  </details>
  <div class="download-actions">
    {#if exporting}
      <p class="hint" role="status">Сервер собирает файл из сохранённых дорожек. Это не занимает время просмотра.</p>
      <button type="button" onclick={() => (exporting = false)}>Скрыть</button>
    {:else}
      <button class="primary" type="button" disabled={!selected.length} onclick={() => {
        exportChoice = { layout: exportLayout(view), includeChat: includeChat && chat.length > 0 }
        exportDialogOpen = true
      }}>
        Скачать запись
      </button>
      {#if download}
        {#if isAndroidApp}
          <button type="button" onclick={() => {
            if (download) void saveAndroidDocument(download.blob, download.name)
              .catch(() => { exportError = 'Не удалось сохранить запись' })
          }}>Сохранить файл</button>
        {:else}
          <a href={download.url} download={download.name}>Скачать файл</a>
        {/if}
      {/if}
    {/if}
  </div>
  {#if exportError}<p class="error" role="alert">{exportError}</p>{/if}
  {#if recording.tracks.length}
    <!-- Each source is stored as one file on the server, so these links hand
         over the original track without any client-side re-muxing. -->
    <details>
      <summary>Скачать по источникам ({recording.tracks.length})</summary>
      <ul>
        {#each recording.tracks as track (track.id)}
          {@const extension = track.mime.endsWith('mp4') ? 'mp4' : track.mime.startsWith('audio/') ? 'weba' : 'webm'}
          {@const kindLabel = track.kind === 'audio' ? 'голос' : track.kind === 'camera' ? 'камера'
            : track.kind === 'screen' ? 'экран' : 'трансляция'}
          <li>
            <a href={trackURL(track.id)} download={`${recording.name} — ${track.displayName} (${kindLabel}).${extension}`}>
              {track.displayName} · {kindLabel} · {recordingTime(track.offsetMs / 1000)}
            </a>
          </li>
        {/each}
      </ul>
    </details>
  {/if}
  {#if playState.buffering}<p class="hint" role="status">Загрузка дорожек…</p>{/if}
  {#if !selected.length}<p class="hint">Выберите хотя бы одну дорожку</p>{/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
</section>

{#if exportDialogOpen}
  <ExportViewDialog initial={exportChoice}
    hasChat={chat.length > 0}
    hasScreen={hasScreens}
    hasBroadcast={obsTracks.length > 0}
    onConfirm={(choice) => void exportFile(choice)}
    onClose={() => (exportDialogOpen = false)} />
{/if}

<style>
  .recording-viewer { min-width: 0; display: grid; gap: 0.65rem; }
  .recording-stage { overflow: hidden; border-radius: var(--radius-md); background: var(--surface-2); }
  canvas { display: block; width: 100%; max-height: 52dvh; object-fit: contain; }
  .audio-only canvas { display: none; }
  .audio-only span { display: flex; gap: 0.5rem; align-items: center; justify-content: center; min-height: 4rem; }
  .playback-controls { display: flex; align-items: center; gap: 0.55rem; }
  .playback-controls input { flex: 1; min-width: 0; }
  .playback-controls span { font-size: 0.8rem; font-variant-numeric: tabular-nums; }
  details { padding: 0.55rem 0.65rem; background: var(--surface-2); border-radius: var(--radius-md); }
  summary { cursor: pointer; }
  fieldset { display: grid; gap: 0.5rem; min-width: 0; margin: 0; border: 0; padding: 0.6rem 0 0; }
  fieldset label { display: flex; align-items: center; gap: 0.45rem; }
  .mix-options, .download-actions { display: flex; flex-wrap: wrap; gap: 0.45rem; align-items: center; }
  .download-actions a { padding: 0.4rem; }
  .view-switch { display: flex; flex-wrap: wrap; gap: 0.35rem; }
  .view-switch button { display: inline-flex; align-items: center; gap: 0.35rem; font-size: 0.82rem; padding: 0.4rem 0.6rem; }
  .participant-pins { display: flex; flex-wrap: wrap; gap: 0.3rem; }
  .participant-pins button { font-size: 0.8rem; padding: 0.3rem 0.55rem; max-width: 12rem; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .recording-stage:fullscreen { display: grid; place-items: center; background: #000; }
  .recording-stage:fullscreen canvas { max-height: 100dvh; width: 100%; }
  .audio-mode { display: flex; flex-wrap: wrap; gap: 0.35rem; margin-bottom: 0.4rem; }
  .audio-mode button { font-size: 0.82rem; padding: 0.35rem 0.6rem; }
  .toggle-row { display: flex; align-items: center; justify-content: space-between; gap: 0.6rem; }
  .chat-log { margin: 0.4rem 0 0; padding: 0; list-style: none; display: grid; gap: 0.3rem; max-height: 14rem; overflow-y: auto; font-size: 0.86rem; }
  .chat-log li { display: grid; grid-template-columns: auto auto minmax(0, 1fr); gap: 0.4rem; align-items: baseline; }
  .chat-time { font-variant-numeric: tabular-nums; color: var(--text-dim); font-size: 0.78rem; }
  p { margin: 0; }
</style>
