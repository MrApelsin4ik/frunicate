<script lang="ts">
  import { onMount, tick } from 'svelte'
  import { api, ApiError, type SecurityAction, type SecurityMethod } from '../lib/api/client'

  let { action, onDone }: { action: SecurityAction; onDone: (grant?: string) => void } = $props()
  let dialog: HTMLDialogElement
  let codeInput: HTMLInputElement | undefined = $state()
  let password = $state('')
  let code = $state('')
  let token = $state('')
  let method = $state<SecurityMethod>('password')
  let busy = $state(false)
  let error = $state('')

  onMount(() => { dialog.showModal() })

  async function submit(event: SubmitEvent) {
    event.preventDefault()
    if (busy) return
    busy = true
    error = ''
    try {
      if (token) {
        await api.securityConfirmation.verify(token, code.trim())
        onDone(token)
      } else {
        const result = await api.securityConfirmation.begin(action, password)
        password = ''
        if (result.method === 'password') {
          onDone(result.token)
          return
        }
        token = result.token
        method = result.method
        await tick()
        codeInput?.focus()
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 403 && token) {
        token = ''
        code = ''
      }
      error = err instanceof Error ? err.message : 'Не удалось подтвердить действие'
    } finally {
      busy = false
    }
  }
</script>

<dialog bind:this={dialog} aria-labelledby="security-confirmation-title"
  oncancel={event => { event.preventDefault(); onDone() }}
  onkeydown={event => { if (event.key === 'Escape') event.stopPropagation() }}>
  <form class="stack" onsubmit={submit}>
    <h2 id="security-confirmation-title">Подтвердите изменение</h2>
    {#if token}
      {#if method === 'email'}<p class="hint">Код отправлен на привязанную почту.</p>{/if}
      <label class="field">
        {method === 'totp' ? 'Код из приложения-аутентификатора' : 'Код из письма'}
        <input bind:this={codeInput} type="text" inputmode="numeric" autocomplete="one-time-code"
          bind:value={code} minlength="6" maxlength="6" required />
      </label>
    {:else}
      <label class="field">
        Текущий пароль
        <input type="password" autocomplete="current-password" bind:value={password} required />
      </label>
    {/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="actions">
      <button type="button" onclick={() => onDone()}>Отмена</button>
      <button type="submit" class="primary" disabled={busy}>{token ? 'Подтвердить' : 'Продолжить'}</button>
    </div>
  </form>
</dialog>

<style>
  dialog {
    width: min(26rem, calc(100% - 2rem));
    max-height: calc(var(--app-height) - 2rem);
    padding: 1rem;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
  }
  dialog::backdrop { background: #0009; }
  h2 { font-size: 1.2rem; margin: 0 0 0.35rem; }
  p { margin: 0; }
  .actions { display: flex; flex-wrap: wrap; gap: 0.5rem; justify-content: flex-end; }
</style>
