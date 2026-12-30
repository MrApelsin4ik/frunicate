<script lang="ts">
  import { onMount } from 'svelte'
  import { SvelteMap, SvelteSet } from 'svelte/reactivity'
  import { authStore } from '../lib/stores/auth.svelte'
  import { androidRequest, isAndroidApp } from '../lib/android'
  import { LocalBroadcast } from '../lib/conference/localBroadcast'
  import { BROADCAST_QUALITIES, broadcastFits, bestBroadcastQuality, type BroadcastQuality } from '../lib/conference/screen'
  import { api } from '../lib/api/client'
  import type { CaptureSource } from '../lib/conference/archive'
  import type { BroadcastPlayer, BroadcastStatus, BroadcastStream } from '../lib/conference/broadcast'
  import { negotiateRelay, releaseRelay } from '../lib/webrtc/relay'
  import { mediaSettings, rnnoiseAppliesTo } from '../lib/stores/mediaSettings.svelte'
  import { listDevices, type DeviceLists } from '../lib/devices/devices'
  import Icon from './Icon.svelte'

  let {
    roomCode,
    capture = false,
    streams = $bindable([]),
    players = $bindable([]),
    sources = $bindable([]),
    receiveVideo = true,
    onReceiveVideo,
  }: {
    roomCode: string
    capture?: boolean
    streams?: BroadcastStream[]
    players?: BroadcastPlayer[]
    sources?: CaptureSource[]
    receiveVideo?: boolean
    onReceiveVideo: (enabled: boolean) => void
  } = $props()

  interface Status { canPublish: boolean; publishing: boolean; publishingElsewhere?: boolean; egressMbps?: number; streams: BroadcastStream[] }
  interface Receiver {
    signal: AbortController
    session: string
    stream?: MediaStream
    tracks: MediaStreamTrack[]
    peer?: RTCPeerConnection
    location?: string
    retryAfter?: number
    error?: string
  }

  let status = $state<Status>()
  const chosen = new SvelteSet<string>()
  const receivers = new SvelteMap<string, Receiver>()
  let credentials = $state<{ key: string; url: string }>()
  let configuring = $state(false)
  let source = $state<'local' | 'obs'>('local')
  let quality = $state<BroadcastQuality>('1080p30')
  // Which audio goes into the broadcast. The conference microphone already
  // travels as its own track, so mixing it in here would make viewers hear it
  // twice -- that is why "microphone" is a separate, explicit option.
  let audioSource = $state<'system' | 'microphone' | 'both'>('system')
  let devices = $state<DeviceLists>({ cameras: [], microphones: [], speakers: [] })
  // Replace the Frunicate window inside the captured frame with a neutral
  // backdrop, so viewers don't watch the app watching them.
  let hideOwnWindow = $state(false)
  let publisher = $state.raw<LocalBroadcast>()
  let localPending = $state(false)
  let nativeAvailable = $state(false)
  let nativeStream = $state<{ pending?: boolean; active?: boolean; error?: string }>({})
  let nativeWatching = false
  const localRunning = $derived(!!publisher || !!nativeStream.active || !!nativeStream.pending)
  const canCapture = $derived(isAndroidApp ? nativeAvailable : !!navigator.mediaDevices?.getDisplayMedia)
  let busy = $state(false)
  let error = $state('')
  let disposed = false
  const endpoint = $derived('/api/conferences/' + encodeURIComponent(roomCode) + '/broadcast')
  // Egress budget from the server: profiles above it cannot be sustained, so
  // they are disabled instead of silently producing a broken stream.
  const egress = $derived(status?.egressMbps ?? 12)

  // An affordable profile may change under the user (admin lowered the cap),
  // so fall back to the best one that still fits rather than starting a
  // stream the server will throttle.
  $effect(() => {
    if (!broadcastFits(quality, egress)) quality = bestBroadcastQuality(egress)
  })

  function disconnect(receiver: Receiver) {
    receiver.signal.abort()
    receiver.peer?.close()
    if (receiver.location) releaseRelay(receiver.location)
  }

  async function connect(next: BroadcastStream, receiver: Receiver) {
    const { signal } = receiver.signal
    try {
      const { iceServers } = await api.ice(roomCode)
      if (signal.aborted) return
      const connection = new RTCPeerConnection({ iceServers, bundlePolicy: 'max-bundle' })
      receiver.peer = connection
      if (next.hasAudio) connection.addTransceiver('audio', { direction: 'recvonly' })
      if (next.hasVideo) connection.addTransceiver('video', { direction: 'recvonly' })
      const media = new MediaStream()
      connection.ontrack = ({track}) => {
        if (signal.aborted) return
        media.addTrack(track)
        receiver.stream = media
        receiver.tracks = media.getTracks()
      }
      connection.onconnectionstatechange = () => {
        if (!signal.aborted && connection.connectionState === 'failed') {
          markFailed(receiver, 'Соединение с трансляцией прервалось')
        }
      }
      await negotiateRelay(connection, endpoint + '/watch?publication=' + encodeURIComponent(next.publication), signal, location => {
        if (signal.aborted) releaseRelay(location)
        else receiver.location = location
      })
    } catch {
      if (!signal.aborted) markFailed(receiver, 'Не удалось открыть трансляцию')
    }
  }

  function markFailed(receiver: Receiver, message: string) {
    disconnect(receiver)
    receiver.error = message
    receiver.tracks = []
    receiver.stream = undefined
    receiver.retryAfter = Date.now() + 3000
  }

  function reconcile(next: BroadcastStream[], recording: boolean) {
    const wanted = new Map(next.filter(item => recording || chosen.has(item.username)).map(item => [item.username, item]))
    for (const [username, receiver] of receivers) {
      if (wanted.get(username)?.session !== receiver.session || (receiver.retryAfter && Date.now() >= receiver.retryAfter)) {
        // Let the recorder stop its previous segment before shutting down its source.
        receivers.delete(username)
        queueMicrotask(() => disconnect(receiver))
      }
    }
    for (const [username, stream] of wanted) {
      if (!receivers.has(username)) {
        const receiver = $state<Receiver>({
          session: stream.session, signal: new AbortController(), tracks: [],
        })
        receivers.set(username, receiver)
        void connect(stream, receiver)
      }
    }
  }

  export function toggle(username: string) {
    if (chosen.has(username)) chosen.delete(username)
    else chosen.add(username)
  }

  $effect(() => {
    const next = status?.streams ?? []
    streams = next
    if (!next.length && !receiveVideo) onReceiveVideo(true)
    const active = new Set(next.map(item => item.username))
    for (const username of chosen) if (!active.has(username)) chosen.delete(username)
  })

  $effect(() => {
    const next = status?.streams ?? []
    const recording = capture
    // Reconcile may replace map entries. Run outside the effect so local RTC callbacks
    // and the receiver map do not become dependencies of the poll.
    for (const item of next) chosen.has(item.username)
    queueMicrotask(() => { if (!disposed) reconcile(next, recording) })
  })

  $effect(() => {
    const next = status?.streams ?? []
    players = next.filter(item => chosen.has(item.username)).map(({username}) => {
      const receiver = receivers.get(username)
      return { username, stream: receiver?.stream, error: receiver?.error }
    })
    sources = capture ? next.flatMap(({username, publication}) => {
      const receiver = receivers.get(username)
      return receiver?.tracks.length ? [{
        key: 'obs/' + publication, username, kind: 'broadcast' as const, tracks: receiver.tracks,
      }] : []
    }) : []
  })

  async function refresh() {
    try {
      const response = await fetch(endpoint, { cache: 'no-store' })
      if (response.ok) {
        const next = await response.json() as Status
        if (!disposed) {
          if (status?.publishing && !next.publishing && !localPending) publisher?.stop()
          status = next
        }
      }
    } catch {
      // The next poll retries transient network failures.
    }
  }

  async function refreshNative() {
    const state = await androidRequest<typeof nativeStream>('screenStreamState', { room: roomCode, mode: 'broadcast' }, 1000)
    if (!disposed && state && typeof state === 'object') nativeStream = state
  }

  async function startLocal() {
    if (!status?.canPublish || busy || localRunning) return
    error = ''
    credentials = undefined
    localPending = true
    if (isAndroidApp) {
      nativeWatching = true
      try {
        await androidRequest('screenStreamStart', { room: roomCode, mode: 'broadcast', quality }, 120_000)
        await refreshNative()
        await refresh()
      } finally {
        if (!disposed) localPending = false
      }
      return
    }
    const session = new LocalBroadcast(failure => {
      if (publisher === session) publisher = undefined
      localPending = false
      if (!disposed) {
        if (failure) error = failure
        void refresh()
      }
    })
    publisher = session
    await session.start(roomCode, quality, {
      mode: audioSource,
      deviceId: mediaSettings.value.micId,
      gain: mediaSettings.value.micGain,
      rnnoise: mediaSettings.value.rnnoiseEnabled,
    }, hideOwnWindow)
    if (!disposed) {
      await refresh()
      localPending = false
    }
  }

  async function stopLocal() {
    publisher?.stop()
    if (isAndroidApp) {
      await androidRequest('screenStreamStop', { room: roomCode, mode: 'broadcast' })
      await refreshNative()
      await refresh()
    }
  }

  // The broadcast audio panel edits the SAME settings the conference uses, so
  // the two never diverge. Changes are pushed to the live publication too.
  function onBroadcastMic(event: Event) {
    const deviceId = (event.currentTarget as HTMLSelectElement).value || undefined
    void mediaSettings.update({ micId: deviceId })
    publisher?.setMicrophone(deviceId, mediaSettings.value.micGain, mediaSettings.value.rnnoiseEnabled)
  }

  function onBroadcastGain(gain: number) {
    mediaSettings.setMicGain(gain)
    publisher?.setGain(gain)
  }

  function onBroadcastRnnoise(enabled: boolean) {
    void mediaSettings.update({ rnnoiseEnabled: enabled })
    publisher?.setRnnoiseEnabled(enabled)
  }

  async function issueKey() {
    if (busy) return
    busy = true
    error = ''
    try {
      const response = await fetch(endpoint + '/key', { method: 'POST' })
      if (!response.ok) throw new Error('Не удалось получить ключ')
      const { key, path } = await response.json()
      credentials = { key, url: new URL(path, location.origin).href }
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось получить ключ'
    } finally {
      busy = false
    }
  }

  async function endBroadcast() {
    if (busy) return
    busy = true
    error = ''
    try {
      const response = await fetch(endpoint, { method: 'DELETE' })
      if (!response.ok) throw new Error('Не удалось остановить трансляцию')
      credentials = undefined
      await refresh()
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось остановить трансляцию'
    } finally {
      busy = false
    }
  }

  onMount(() => {
    // Microphone labels need a granted permission to be readable; the list is
    // only used by the broadcast audio picker, so a failure is harmless.
    void listDevices().then(list => { if (!disposed) devices = list }).catch(() => {})
    let poll: ReturnType<typeof setTimeout>
    async function update() {
      await Promise.all([refresh(), ...(nativeWatching ? [refreshNative()] : [])])
      if (!disposed) poll = setTimeout(update, 1200)
    }
    void update()
    if (isAndroidApp) void androidRequest<boolean>('screenStreamSupported', {}, 1000).then(supported => {
      if (!disposed && supported === true) {
        nativeAvailable = true
        nativeWatching = true
      }
    })
    return () => {
      disposed = true
      clearTimeout(poll)
      publisher?.stop()
      if (nativeWatching) void androidRequest('screenStreamStop', { room: roomCode, mode: 'broadcast' })
      for (const receiver of receivers.values()) disconnect(receiver)
    }
  })
</script>

<svelte:window onkeydown={(event) => { if (event.key === 'Escape') configuring = false }} />

{#if streams.length || status?.canPublish || status?.publishing}
  <div class="broadcast-row" aria-label="Трансляции">
    {#if streams.length === 1}
      {@const username = streams[0].username}
      {@const playbackLabel = chosen.has(username) ? 'Приостановить трансляцию' : 'Смотреть трансляцию'}
      <button class="ghost conference-tool-button broadcast-icon-button" type="button"
        aria-label={playbackLabel} title={playbackLabel} onclick={() => toggle(username)}>
        <Icon name={chosen.has(username) ? 'pause' : 'play'} size={15} />
        <span>{playbackLabel}</span>
      </button>
    {/if}
    {#if streams.length}
      {@const videoLabel = receiveVideo ? 'Отключить видео остальных участников' : 'Получать видео участников'}
      <button class="ghost conference-tool-button broadcast-icon-button" type="button"
        aria-label={videoLabel} title={videoLabel} aria-pressed={!receiveVideo}
        onclick={() => onReceiveVideo(!receiveVideo)}>
        <Icon name={receiveVideo ? 'camera-off' : 'camera'} size={15} />
        <span>{videoLabel}</span>
      </button>
    {/if}
    {#if status?.canPublish || status?.publishing}
      <button class="ghost conference-tool-button" type="button" onclick={() => { error = ''; configuring = true }}>
        <Icon name="screen-share" size={16} /> Трансляция
      </button>
    {/if}
  </div>
{/if}

{#if configuring}
  <div class="modal-overlay">
    <div class="modal broadcast-settings" role="dialog" aria-modal="true" aria-label="Настройки трансляции">
      <header class="row">
        <h2>Трансляция</h2>
        <button class="icon-btn ghost" type="button" onclick={() => (configuring = false)} aria-label="Закрыть">
          <Icon name="x" size={17} />
        </button>
      </header>
      <div class="row broadcast-sources" role="group" aria-label="Источник трансляции">
        <button class={source === 'local' ? 'primary' : 'ghost'} type="button" aria-pressed={source === 'local'}
          onclick={() => { error = ''; source = 'local' }}>Из Frunicate</button>
        <button class={source === 'obs' ? 'primary' : 'ghost'} type="button" aria-pressed={source === 'obs'}
          onclick={() => { error = ''; source = 'obs' }}>Через OBS</button>
      </div>
      {#if status?.publishingElsewhere && !localRunning && !status?.publishing}
        <p class="hint" role="status">
          Трансляция уже идёт с другого устройства этого аккаунта. Остановите её там, чтобы начать здесь.
        </p>
      {/if}
      {#if localRunning}
        <p class="hint">{status?.streams.some(item => item.username === authStore.user?.username) ? 'Трансляция идёт.' : 'Подключаем трансляцию…'}</p>
        <button class="danger" type="button" onclick={stopLocal}>Остановить трансляцию</button>
      {:else if status?.publishing}
        <p class="hint">Трансляция идёт.</p>
        <button class="danger" type="button" onclick={endBroadcast} disabled={busy}>Остановить трансляцию</button>
      {:else if source === 'local'}
        {#if canCapture}
          <label>Качество
            <select bind:value={quality} disabled={localPending}>
              {#each Object.entries(BROADCAST_QUALITIES) as [value, profile]}
                {#if broadcastFits(value as BroadcastQuality, egress)}
                  <option value={value}>{profile.label}</option>
                {/if}
              {/each}
            </select>
          </label>
          <p class="hint">
            Канал сервера — {egress} Мбит/с. Профили выше недоступны: их не выдержит ни канал, ни зрители.
          </p>
          <label class="toggle-row">
            <span>Скрыть окно Frunicate</span>
            <input type="checkbox" bind:checked={hideOwnWindow} disabled={localPending} />
          </label>
          <p class="hint">
            Вместо окна приложения зритель увидит заставку — так он не смотрит на конфу, которая смотрит на него.
            Работает при демонстрации всего экрана; при демонстрации одной вкладки окно и так не попадает в кадр.
          </p>
          {#if !isAndroidApp}
            <details class="audio-sources">
              <summary>Звук трансляции</summary>
              <div class="audio-mode" role="group" aria-label="Источник звука трансляции">
                <button class="ghost" type="button" aria-pressed={audioSource === 'system'} disabled={localPending}
                  onclick={() => (audioSource = 'system')}>Звук системы</button>
                <button class="ghost" type="button" aria-pressed={audioSource === 'microphone'} disabled={localPending}
                  onclick={() => (audioSource = 'microphone')}>Микрофон</button>
                <button class="ghost" type="button" aria-pressed={audioSource === 'both'} disabled={localPending}
                  onclick={() => (audioSource = 'both')}>Система и микрофон</button>
              </div>
              {#if audioSource !== 'system'}
                <p class="hint">
                  Микрофон конференции уже передаётся отдельно — включайте его здесь, только если хотите
                  слышать комментарий внутри самой трансляции.
                </p>
                <label>Микрофон для трансляции
                  <select value={mediaSettings.value.micId ?? ''} onchange={onBroadcastMic}
                    disabled={localPending}>
                    <option value="">По умолчанию</option>
                    {#each devices.microphones.filter(device => device.deviceId) as device (device.deviceId)}
                      <option value={device.deviceId}>{device.label}</option>
                    {/each}
                  </select>
                </label>
                <label>Усиление · {Math.round(mediaSettings.value.micGain * 100)}%
                  <input type="range" min="0" max="2" step="0.05" value={mediaSettings.value.micGain}
                    style:--fill={`${mediaSettings.value.micGain * 50}%`}
                    oninput={(event) => onBroadcastGain(event.currentTarget.valueAsNumber)}
                    disabled={localPending} />
                </label>
                <label class="toggle-row">
                  <span>Шумоподавление</span>
                  <input type="checkbox" checked={rnnoiseAppliesTo('conference')}
                    onchange={(event) => onBroadcastRnnoise(event.currentTarget.checked)}
                    disabled={localPending} />
                </label>
                <p class="hint">
                  Это те же настройки, что в общих настройках конференции — изменение применяется сразу,
                  в том числе к идущей трансляции.
                </p>
              {/if}
            </details>
          {:else}
            <p class="hint">Android передаёт изображение экрана. Для голоса используйте микрофон конференции.</p>
          {/if}
          <button class="primary" type="button" onclick={startLocal}
            disabled={localPending || !status?.canPublish || status?.publishingElsewhere}>
            {localPending ? 'Выбираем экран…' : 'Начать трансляцию'}
          </button>
        {:else}
          <p class="hint">{isAndroidApp ? 'Обновите приложение для захвата экрана Android.' : 'Этот браузер не поддерживает захват экрана.'}</p>
        {/if}
      {:else}
        <p class="hint">Выберите WHIP в OBS и укажите адрес сервера и ключ. Ключ действует 30 минут до подключения.</p>
        {#if credentials}
          <label>Адрес сервера
            <input readonly value={credentials.url} onclick={event => event.currentTarget.select()} />
          </label>
          <label>Ключ трансляции
            <input readonly value={credentials.key} autocomplete="off" onclick={event => event.currentTarget.select()} />
          </label>
          <button class="ghost" type="button" onclick={endBroadcast} disabled={busy}>Отозвать ключ</button>
        {:else if status?.canPublish}
          <button class="primary" type="button" onclick={issueKey} disabled={busy || localPending}>Получить ключ</button>
        {/if}
      {/if}
      {#if error || nativeStream.error}<p class="error" role="alert">{error || nativeStream.error}</p>{/if}
    </div>
  </div>
{/if}

<style>
  .broadcast-row { display: flex; flex-wrap: wrap; gap: 0.35rem; align-items: center; justify-content: center; }
  .broadcast-row button { display: inline-flex; align-items: center; gap: 0.4rem; font-size: 0.85rem; }
  h2 { margin: 0; font-size: 1.08rem; }
  p { margin: 0; }
  .broadcast-settings { width: min(520px, 100%); }
  label { display: grid; gap: 0.4rem; }
  .broadcast-sources { flex-wrap: wrap; }
  .audio-sources { display: grid; gap: 0.45rem; }
  .audio-sources summary { cursor: pointer; }
  .audio-mode { display: flex; flex-wrap: wrap; gap: 0.35rem; }
  .audio-mode button { font-size: 0.82rem; padding: 0.4rem 0.6rem; }
  .toggle-row { display: flex; align-items: center; justify-content: space-between; gap: 0.6rem; }
  .toggle-row input[type='checkbox'] { width: auto; }
</style>
