<script lang="ts">
  import { vaultStore } from '../lib/stores/vault.svelte'
  import Icon from './Icon.svelte'

  let { onClose }: { onClose: () => void } = $props()

  let password = $state('')
  let error = $state('')
  let busy = $state(false)

  async function submit(e: Event) {
    e.preventDefault()
    error = ''
    busy = true
    try {
      const ok = await vaultStore.unlock(password)
      if (ok) onClose()
      else error = 'Неверный пароль'
    } finally {
      busy = false
    }
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && onClose()} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  class="modal-overlay"
  onclick={(e) => {
    if (e.target === e.currentTarget) onClose()
  }}
>
  <form class="card stack vault-modal" onsubmit={submit}>
    <div class="row">
      <h2><Icon name="lock" size={18} /> Пароль для скрытого</h2>
      <button type="button" class="icon-btn ghost" onclick={onClose} aria-label="Закрыть">
        <Icon name="x" size={16} />
      </button>
    </div>
    <div class="field">
      <label for="vault-password">Пароль</label>
      <input id="vault-password" type="password" bind:value={password} autocomplete="off" />
    </div>
    {#if error}<p class="error">{error}</p>{/if}
    <button class="primary" type="submit" disabled={busy}>Показать</button>
  </form>
</div>

<style>
  .vault-modal {
    width: min(320px, 92vw);
  }
  .vault-modal h2 {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    flex: 1;
  }
</style>
