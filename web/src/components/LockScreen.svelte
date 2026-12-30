<script lang="ts">
  import { lockStore } from '../lib/stores/lock.svelte'
  import Icon from './Icon.svelte'

  let code = $state('')
  let error = $state('')
  let inputEl: HTMLInputElement | undefined = $state()

  $effect(() => {
    inputEl?.focus()
  })

  async function onSubmit(e: Event) {
    e.preventDefault()
    error = ''
    const ok = await lockStore.tryUnlock(code)
    if (!ok) {
      error = 'Неверный код'
      code = ''
    }
  }
</script>

<div class="lock-overlay">
  <form class="lock-card" onsubmit={onSubmit}>
    <div class="lock-icon">
      <Icon name="lock" size={28} />
    </div>
    <h2>Введите код</h2>
    <input
      bind:this={inputEl}
      bind:value={code}
      type="password"
      inputmode="numeric"
      autocomplete="off"
      placeholder="Код доступа"
    />
    {#if error}<p class="error">{error}</p>{/if}
    <button class="primary" type="submit" disabled={!code}>Разблокировать</button>
  </form>
</div>

<style>
  .lock-overlay {
    position: fixed;
    inset: 0;
    background: var(--bg);
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 500;
  }
  .lock-card {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-3);
    width: min(320px, 90vw);
    text-align: center;
  }
  .lock-icon {
    width: 56px;
    height: 56px;
    border-radius: var(--radius-round);
    background: var(--surface-2);
    color: var(--accent-bright);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .lock-card input {
    width: 100%;
    text-align: center;
    font-size: 1.2rem;
    letter-spacing: 0.2em;
    padding: 0.7em 0.9em;
  }
  .lock-card button {
    width: 100%;
  }
</style>
