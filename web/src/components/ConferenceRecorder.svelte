<script lang="ts">
  import { onDestroy } from 'svelte'
  import Icon from './Icon.svelte'
  import { conferenceArchive, type CaptureSource } from '../lib/conference/archive'
  import { ConferenceCapture, maxCaptureMs, recorderMime } from '../lib/conference/capture'
  import { LocalCapture } from '../lib/conference/localCapture'
  import type { LocalRecording } from '../lib/conference/localRecording'

  let { room, sources, capturing = $bindable(false), allowLocal = false, title = '' }: {
    room: string
    sources: CaptureSource[]
    capturing?: boolean
    /** Owner policy: in an owner-run conference local recording may be off. */
    allowLocal?: boolean
    title?: string
  } = $props()

  let active = $state(false)
  let canRecord = $state(false)
  let canStop = $state(false)
  let stopRequested = $state(false)
  let session = $state<ConferenceCapture>()
  // A local capture runs in parallel with the server one (or on its own when
  // the server cannot record); it writes to IndexedDB, not to the server.
  let local = $state<LocalCapture>()
  let localSaved = $state<LocalRecording>()
  let pending = $state(false)
  let saving = $state(false)
  let error = $state('')
  let note = $state('')
  let maxTimer = 0
  let disposed = false
  const supported = !!recorderMime(false) && !!recorderMime(true)

  $effect(() => {
    const code = room
    let subscribed = true
    async function refresh() {
      try {
        const status = await conferenceArchive.status(code)
        if (subscribed) {
          active = status.active
          canRecord = status.canRecord
          canStop = status.canStop
          if (session && status.shouldFinish && !saving && !error) void finish()
        }
      } catch {
        // The first request can run before the conference join is registered.
      }
    }
    void refresh()
    const timer = window.setInterval(refresh, 1250)
    return () => {
      subscribed = false
      clearInterval(timer)
    }
  })

  $effect(() => { session?.update(sources); local?.update(sources) })
  $effect(() => { capturing = !!session || !!local })
  $effect(() => {
    const id = session?.id
    if (!id) return
    const timer = window.setInterval(() => { void conferenceArchive.heartbeat(id).catch(() => {}) }, 15000)
    return () => clearInterval(timer)
  })

  async function startLocal() {
    if (local || pending) return
    pending = true
    error = ''
    note = ''
    try {
      const capture = new LocalCapture(crypto.randomUUID(), room, title || 'Запись конференции')
      await capture.begin()
      if (disposed) { await capture.cancel(); return }
      local = capture
      maxTimer = window.setTimeout(() => void finishLocal(), maxCaptureMs)
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось начать локальную запись'
    } finally {
      pending = false
    }
  }

  async function finishLocal() {
    if (!local || saving) return
    saving = true
    clearTimeout(maxTimer)
    error = ''
    try {
      const result = await local.finish()
      local = undefined
      localSaved = result.recording
      note = result.failed
        ? 'Локальная запись сохранена. Часть дорожек недоступна.'
        : 'Локальная запись сохранена на устройстве. Её можно загрузить в историю конференций.'
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось сохранить локальную запись'
    } finally {
      saving = false
    }
  }

  async function discardLocal() {
    if (!local || saving) return
    saving = true
    try {
      await local.cancel()
      clearTimeout(maxTimer)
      local = undefined
      error = ''
    } catch {
      error = 'Не удалось отменить локальную запись'
    } finally {
      saving = false
    }
  }

  async function start() {
    if (session || pending) return
    pending = true
    error = ''
    note = ''
    try {
      const recording = await conferenceArchive.start(room)
      const capture = new ConferenceCapture(recording.id)
      if (disposed) { await capture.cancel(); return }
      session = capture
      active = true
      maxTimer = window.setTimeout(() => void finish(), maxCaptureMs)
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось начать запись'
    } finally {
      pending = false
    }
  }

  export async function finish(): Promise<boolean> {
    // A local capture is independent of the server one and is saved to the
    // device, so it must be closed here too when leaving the conference.
    if (local) await finishLocal()
    if (!session) return !pending
    if (saving) return false
    saving = true
    clearTimeout(maxTimer)
    error = ''
    try {
      const incomplete = await session.finish()
      session = undefined
      active = false
      note = incomplete ? 'Запись сохранена. Часть дорожек недоступна.' : 'Запись сохранена в истории конференций'
      return true
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось сохранить запись'
      return false
    } finally {
      saving = false
    }
  }

  async function requestStop() {
    if (stopRequested) return
    stopRequested = true
    error = ''
    try {
      await conferenceArchive.stop(room)
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось остановить запись'
    } finally {
      stopRequested = false
    }
  }

  async function discard() {
    if (!session || saving) return
    saving = true
    try {
      await session.cancel()
      clearTimeout(maxTimer)
      session = undefined
      active = false
      error = ''
    } catch {
      error = 'Не удалось отменить запись'
    } finally {
      saving = false
    }
  }

  function beforeUnload(event: BeforeUnloadEvent) {
    if (!session && !local && !pending) return
    event.preventDefault()
    event.returnValue = ''
  }

  onDestroy(() => {
    disposed = true
    clearTimeout(maxTimer)
    void finish()
  })
</script>

<svelte:window onbeforeunload={beforeUnload} />

{#if active || session || local || canRecord || note || allowLocal}
  <div class="archive-capture row">
    {#if active || session}
      <span class="archive-indicator" role="status">
        <span></span>{saving ? 'Сохраняем запись…' : 'Идёт запись'}
      </span>
    {/if}
    {#if local}
      <span class="archive-indicator" role="status">
        <span></span>{saving ? 'Сохраняем локально…' : 'Идёт локальная запись'}
      </span>
    {/if}
    {#if session && (canStop || error)}
      <button type="button" class="ghost conference-tool-button" disabled={saving} onclick={() => void finish()}>
        <Icon name="stop" size={15} /> {error ? 'Повторить сохранение' : 'Сохранить запись'}
      </button>
      {#if error}<button type="button" class="ghost danger" disabled={saving} onclick={discard}>Отменить запись</button>{/if}
    {:else if !session && canStop && active}
      <button type="button" class="ghost conference-tool-button" disabled={stopRequested} onclick={requestStop}>
        <Icon name="stop" size={15} /> Остановить запись
      </button>
    {:else if canRecord && !active && !session && !local}
      <button type="button" class="ghost conference-tool-button" disabled={pending || !supported} onclick={start}>
        <span class="record-action-dot" aria-hidden="true"></span> {pending ? 'Запускаем…' : 'Начать запись'}
      </button>
    {/if}
    {#if local}
      <button type="button" class="ghost conference-tool-button" disabled={saving} onclick={() => void finishLocal()}>
        <Icon name="stop" size={15} /> Сохранить локально
      </button>
      <button type="button" class="ghost danger" disabled={saving} onclick={() => void discardLocal()}>Отменить</button>
    {:else if allowLocal && !session && !active && !local}
      <button type="button" class="ghost conference-tool-button" disabled={pending || !supported} onclick={() => void startLocal()}>
        <Icon name="download" size={15} /> Записать на устройство
      </button>
    {/if}
    {#if note}<span class="hint" role="status">{note}</span>{/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
  </div>
{/if}

<style>
  .archive-capture { flex-wrap: wrap; justify-content: flex-start; gap: 0.4rem; }
  .archive-capture button { display: flex; align-items: center; gap: 0.35rem; }
  .archive-indicator {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.35rem 0.55rem;
    border-radius: var(--radius-round);
    background: var(--surface-2);
    font-size: 0.85rem;
  }
  .archive-indicator span { width: 0.55rem; height: 0.55rem; border-radius: 50%; background: var(--danger); }
  p { margin: 0; }
</style>
