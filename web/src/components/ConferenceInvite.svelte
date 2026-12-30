<script lang="ts">
  import { onMount } from 'svelte'
  import { ApiError } from '../lib/api/client'
  import { conferenceArchive } from '../lib/conference/archive'
  import { router } from '../lib/stores/router.svelte'
  import { setRoomMeta } from '../lib/stores/roomCreation'

  let { token }: { token: string } = $props()
  let locked = $state(false)
  let password = $state('')
  let pending = $state(false)
  let error = $state('')

  async function open(secret?: string) {
    pending = true
    error = ''
    try {
      const { room, ticket } = await conferenceArchive.openInvite(token, secret)
      setRoomMeta(room, { kind: 'conference', returnTo: '#/', invitation: ticket })
      router.navigate(`#/r/${encodeURIComponent(room)}`)
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 403) {
        locked = true
        if (secret !== undefined) error = 'Неверный пароль'
      } else if (failure instanceof ApiError && failure.status === 429) {
        error = failure.message
      } else {
        locked = false
        error = 'Приглашение недействительно или истёк срок его действия'
      }
    } finally {
      pending = false
    }
  }

  onMount(() => { void open() })
</script>

<main class="screen">
  <div class="card stack">
    <h1>Приглашение в конференцию</h1>
    {#if locked}
      <form class="stack" onsubmit={(event) => { event.preventDefault(); void open(password) }}>
        <label class="field">Пароль приглашения
          <input type="password" bind:value={password} autocomplete="current-password" required />
        </label>
        <button type="submit" class="primary" disabled={pending}>Продолжить</button>
      </form>
    {:else if pending}<p role="status" class="hint">Открываем приглашение…</p>{/if}
    {#if error}<p role="alert" class="error">{error}</p>{/if}
  </div>
</main>

<style>
  .card { width: min(100%, 26rem); }
  h1 { margin: 0; font-size: 1.25rem; }
  p { margin: 0; }
</style>
