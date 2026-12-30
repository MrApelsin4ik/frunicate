<script lang="ts">
  import { onMount } from 'svelte'
  import { ApiError } from '../lib/api/client'
  import { conferenceArchive, type Recording } from '../lib/conference/archive'
  import RecordingViewer from './RecordingViewer.svelte'

  let { token }: { token: string } = $props()
  let recording = $state<Recording>()
  let locked = $state(false)
  let password = $state('')
  let loading = $state(true)
  let error = $state('')

  async function open(secret?: string) {
    loading = true
    error = ''
    try {
      recording = await conferenceArchive.public(token, secret)
      password = ''
    } catch (failure) {
      locked = failure instanceof ApiError && [403, 429].includes(failure.status)
      if (failure instanceof ApiError && failure.status === 429) error = failure.message
      else if (locked && secret !== undefined) error = 'Неверный пароль'
      if (!locked) error = 'Ссылка недействительна или срок её действия истёк'
    } finally {
      loading = false
    }
  }

  onMount(() => { void open() })
</script>

<main>
  <h1>{recording?.name ?? 'Запись конференции'}</h1>
  {#if recording}
    <RecordingViewer {recording} shared trackURL={(track) => conferenceArchive.publicTrackURL(recording!.id, track)} />
  {:else if locked}
    <form class="stack" onsubmit={(event) => { event.preventDefault(); void open(password) }}>
      <label class="field">Пароль записи <input type="password" bind:value={password} required /></label>
      <button class="primary" disabled={loading}>Открыть запись</button>
    </form>
  {:else if loading}
    <p class="hint">Загрузка…</p>
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
</main>

<style>
  main { display: grid; gap: 0.9rem; width: min(100%, 62rem); padding: 1rem; margin: 1rem auto; overflow: auto; }
  h1, p { margin: 0; overflow-wrap: anywhere; }
  h1 { font-size: clamp(1.35rem, 5vw, 1.8rem); }
  form { max-width: 25rem; }
</style>
