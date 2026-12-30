<script lang="ts">
  import { onMount } from 'svelte'
  import AuthShell from './AuthShell.svelte'
  import { authStore } from '../lib/stores/auth.svelte'
  import { router } from '../lib/stores/router.svelte'
  import { api, ApiError, type TwoFactorMethod, type TwoFactorRequired } from '../lib/api/client'
  import { isWebAuthnSupported } from '../lib/webauthn'

  let registrationOpen = $state(false)
  onMount(() => {
    void api.registrationStatus().then(({ open }) => (registrationOpen = open)).catch(() => {})
  })

  let username = $state('')
  let password = $state('')
  let error = $state('')
  let loading = $state(false)
  let passkeyBusy = $state(false)
  let passkeyError = $state('')

  async function submitPasskey() {
    passkeyError = ''
    passkeyBusy = true
    try {
      await authStore.loginPasskey()
    } catch (err) {
      passkeyError = err instanceof ApiError ? err.message : 'Не удалось войти с passkey'
    } finally {
      passkeyBusy = false
    }
  }

  let twoFactor = $state<TwoFactorRequired>()
  let twoFactorMethod = $state<TwoFactorMethod>('totp')
  let deliveryRequested = new Set<TwoFactorMethod>()
  const factorLabels: Record<TwoFactorMethod, string> = {
    totp: 'Код из приложения',
    email: 'Код на почту',
    chat: 'Код в чат Frunicate',
  }
  const factorOptions = $derived.by((): TwoFactorMethod[] => {
    const methods: TwoFactorMethod[] = []
    if (twoFactor?.totp) methods.push('totp')
    if (twoFactor?.emailAvailable) methods.push('email')
    if (twoFactor?.chatAvailable) methods.push('chat')
    return methods
  })
  let twoFactorCode = $state('')
  let twoFactorError = $state('')
  let twoFactorBusy = $state(false)

  async function submit(e: Event) {
    e.preventDefault()
    error = ''
    loading = true
    try {
      const result = await authStore.login(username, password)
      twoFactor = result
      if (result) {
        twoFactorMethod = result.method
        deliveryRequested = new Set(result.method === 'totp' ? [] : [result.method])
        twoFactorError = ''
        twoFactorCode = ''
        password = ''
      }
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Не удалось войти'
    } finally {
      loading = false
    }
  }

  async function submitTwoFactor(e: Event) {
    e.preventDefault()
    if (!twoFactor || twoFactorBusy) return
    twoFactorError = ''
    twoFactorBusy = true
    try {
      await authStore.loginTwoFactor(twoFactor.challenge, twoFactorCode.trim(), twoFactorMethod)
    } catch {
      twoFactorError = 'Неверный или истёкший код'
    } finally {
      twoFactorBusy = false
    }
  }

  async function selectTwoFactorMethod(method: TwoFactorMethod) {
    if (!twoFactor || twoFactorBusy || method === twoFactorMethod) return
    twoFactorBusy = true
    twoFactorError = ''
    try {
      if (method !== 'totp' && !deliveryRequested.has(method)) {
        await api.requestTwoFactorCode(twoFactor.challenge, method)
        deliveryRequested.add(method)
      }
      twoFactorCode = ''
      twoFactorMethod = method
    } catch (err) {
      twoFactorError = err instanceof ApiError && err.status === 401
        ? 'Срок подтверждения истёк. Войдите заново.'
        : 'Не удалось доставить код. Выберите другой доступный способ.'
    } finally {
      twoFactorBusy = false
    }
  }

  // ---- forgot password ----
  let forgotOpen = $state(false)
  let forgotStep = $state<'request' | 'reset'>('request')
  let forgotUsername = $state('')
  let forgotCode = $state('')
  let forgotNewPassword = $state('')
  let forgotError = $state('')
  let forgotDone = $state(false)
  let forgotBusy = $state(false)

  function openForgot() {
    forgotOpen = true
    forgotStep = 'request'
    forgotUsername = username
    forgotError = ''
    forgotDone = false
    forgotCode = ''
    forgotNewPassword = ''
  }

  async function requestReset(e: Event) {
    e.preventDefault()
    forgotError = ''
    forgotBusy = true
    try {
      await api.forgotPassword(forgotUsername.trim())
      forgotStep = 'reset'
    } catch {
      forgotError = 'Не удалось запросить код. Попробуйте ещё раз.'
    } finally {
      forgotBusy = false
    }
  }

  async function confirmReset(e: Event) {
    e.preventDefault()
    forgotError = ''
    forgotBusy = true
    try {
      await api.resetPassword({ username: forgotUsername.trim(), code: forgotCode.trim(), newPassword: forgotNewPassword })
      forgotDone = true
    } catch {
      forgotError = 'Неверный код или слишком короткий пароль'
    } finally {
      forgotBusy = false
    }
  }
</script>

<AuthShell title={twoFactor ? 'Подтверждение входа' : forgotOpen ? 'Восстановление пароля' : 'Вход во Frunicate'}>
  {#if twoFactor}
    <form class="stack" onsubmit={submitTwoFactor}>
      {#if factorOptions.length > 1}
        <div class="stack" role="group" aria-label="Способ подтверждения">
          {#each factorOptions as method (method)}
            <button class="auth-secondary" type="button" aria-pressed={twoFactorMethod === method} disabled={twoFactorBusy}
              onclick={() => selectTwoFactorMethod(method)}>{factorLabels[method]}</button>
          {/each}
        </div>
      {/if}
      <p class="hint">
        {#if twoFactorMethod === 'totp'}
          Введите код из приложения-аутентификатора.
        {:else if twoFactorMethod === 'chat'}
          Проверьте чат Frunicate на устройстве, где уже выполнен вход.
        {:else}
          Проверьте почту.
        {/if}
      </p>
      <div class="field">
        <label for="two-factor-code">Код подтверждения</label>
        <input id="two-factor-code" type="text" inputmode="numeric" autocomplete="one-time-code" bind:value={twoFactorCode} required />
      </div>
      {#if twoFactorError}<p class="error" role="alert">{twoFactorError}</p>{/if}
      <button class="primary" type="submit" disabled={twoFactorBusy}>Войти</button>
      <button class="auth-secondary" type="button" disabled={twoFactorBusy} onclick={() => (twoFactor = undefined)}>Назад</button>
    </form>
  {:else if !forgotOpen}
    <form class="stack" onsubmit={submit}>
      <div class="field">
        <label for="username">Логин</label>
        <input id="username" type="text" bind:value={username} autocomplete="username" required />
      </div>
      <div class="field">
        <label for="password">Пароль</label>
        <input id="password" type="password" bind:value={password} autocomplete="current-password" required />
      </div>
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <button class="primary" type="submit" disabled={loading}>Войти</button>
      <button class="auth-secondary" type="button" onclick={openForgot}>Забыли пароль?</button>
    </form>
    {#if isWebAuthnSupported()}
      <button class="auth-secondary" type="button" onclick={submitPasskey} disabled={passkeyBusy}>
        {passkeyBusy ? 'Ожидание passkey…' : 'Войти с passkey'}
      </button>
      {#if passkeyError}<p class="error" role="alert">{passkeyError}</p>{/if}
    {/if}
    {#if registrationOpen}
      <button class="auth-secondary" type="button" onclick={() => router.navigate('#/register')}>Зарегистрироваться</button>
    {/if}
  {:else if forgotDone}
    <div class="stack">
      <p class="hint">Пароль изменён. Теперь можно войти с новым паролем.</p>
      <button class="primary" type="button" onclick={() => (forgotOpen = false)}>К входу</button>
    </div>
  {:else if forgotStep === 'request'}
    <form class="stack" onsubmit={requestReset}>
      <p class="hint">
        Если к аккаунту привязана и подтверждена почта, на неё придёт код для сброса пароля.
      </p>
      <div class="field">
        <label for="forgot-username">Логин</label>
        <input id="forgot-username" type="text" bind:value={forgotUsername} autocomplete="username" required />
      </div>
      {#if forgotError}<p class="error" role="alert">{forgotError}</p>{/if}
      <button class="primary" type="submit" disabled={forgotBusy}>Отправить код</button>
      <button class="auth-secondary" type="button" onclick={() => (forgotOpen = false)}>Назад ко входу</button>
    </form>
  {:else}
    <form class="stack" onsubmit={confirmReset}>
      <div class="field">
        <label for="forgot-code">Код из письма</label>
        <input id="forgot-code" type="text" spellcheck="false" autocomplete="one-time-code" bind:value={forgotCode} required />
      </div>
      <div class="field">
        <label for="forgot-new-password">Новый пароль</label>
        <input id="forgot-new-password" type="password" bind:value={forgotNewPassword} autocomplete="new-password" required />
      </div>
      {#if forgotError}<p class="error" role="alert">{forgotError}</p>{/if}
      <button class="primary" type="submit" disabled={forgotBusy}>Сбросить пароль</button>
      <button class="auth-secondary" type="button" onclick={() => (forgotOpen = false)}>Назад ко входу</button>
    </form>
  {/if}
</AuthShell>
