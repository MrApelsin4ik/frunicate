<script lang="ts">
  import { router } from '../lib/stores/router.svelte'
  import { markRoomCreated } from '../lib/stores/roomCreation'
  import { randomRoomCode } from '../lib/roomCode'

  let { beforeNavigate }: { beforeNavigate: () => void } = $props()
  let roomCode = $state('')

  function joinRoom(e: SubmitEvent) {
    e.preventDefault()
    const code = roomCode.trim().toUpperCase()
    if (!/^[A-Z0-9]+$/.test(code)) return
    beforeNavigate()
    router.navigate(`#/r/${code}`)
  }

  function createRoom() {
    const code = randomRoomCode()
    markRoomCreated(code)
    beforeNavigate()
    router.navigate(`#/r/${code}`)
  }
</script>

<button class="primary" type="button" onclick={createRoom}>Создать конференцию</button>
<form class="row" onsubmit={joinRoom}>
  <input type="text" bind:value={roomCode} placeholder="Код конференции" aria-label="Код конференции"
    autocomplete="off" spellcheck="false" pattern="[a-zA-Z0-9 ]+" required />
  <button type="submit">Войти</button>
</form>

<style>
  form { gap: 0.55rem; }
  input { min-width: 0; flex: 1; }
</style>
