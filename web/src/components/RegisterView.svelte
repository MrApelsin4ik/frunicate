<script lang="ts">
  import { onMount } from 'svelte'
  import { authStore } from '../lib/stores/auth.svelte'
  import { router } from '../lib/stores/router.svelte'
  import { api, ApiError } from '../lib/api/client'
  import AuthShell from './AuthShell.svelte'

  let { inviteToken }: { inviteToken?: string } = $props()

  let username = $state('')
  let password = $state('')
  let displayName = $state('')
  let error = $state('')
  let loading = $state(false)
  let registrationOpen = $state<boolean | null>(null)

  onMount(async () => {
    if (inviteToken) return
    try {
      const status = await api.registrationStatus()
      registrationOpen = status.open
    } catch {
      registrationOpen = false
    }
  })

  async function submit(e: Event) {
    e.preventDefault()
    error = ''
    loading = true
    try {
      if (inviteToken) {
        await authStore.registerWithToken(inviteToken, username, password, displayName || undefined)
      } else {
        await authStore.register(username, password, displayName || undefined)
      }
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Не удалось зарегистрироваться'
    } finally {
      loading = false
    }
  }
</script>

<AuthShell title="Регистрация">

  {#if !inviteToken && registrationOpen === false}
    <p class="hint">Для регистрации нужна ссылка-приглашение от администратора.</p>
    <button class="auth-secondary" type="button" onclick={() => router.navigate('#/login')}>Назад ко входу</button>
  {:else if !inviteToken && registrationOpen === null}
    <p class="hint">Проверяем доступность регистрации…</p>
  {:else}
    <form class="stack" onsubmit={submit}>
      <div class="field">
        <label for="username">Логин</label>
        <input id="username" type="text" bind:value={username} autocomplete="username" required minlength="3" />
      </div>
      <div class="field">
        <label for="displayName">Имя (необязательно)</label>
        <input id="displayName" type="text" bind:value={displayName} autocomplete="nickname" />
      </div>
      <div class="field">
        <label for="password">Пароль</label>
        <input
          id="password"
          type="password"
          bind:value={password}
          autocomplete="new-password"
          required
          minlength="8"
        />
      </div>
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <button class="primary" type="submit" disabled={loading}>Создать аккаунт</button>
    </form>
    <button class="auth-secondary" type="button" onclick={() => router.navigate('#/login')}>Уже есть аккаунт</button>
  {/if}
</AuthShell>
