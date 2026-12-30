<script lang="ts">
  import { tick } from 'svelte'
  import { appNavigation } from '../lib/stores/appNavigation.svelte'
  import { authStore } from '../lib/stores/auth.svelte'
  import { lockStore } from '../lib/stores/lock.svelte'
  import { router } from '../lib/stores/router.svelte'
  import { settingsOverlay } from '../lib/stores/settingsOverlay.svelte'
  import Avatar from './Avatar.svelte'
  import ConferenceEntry from './ConferenceEntry.svelte'
  import Icon from './Icon.svelte'
  import QrShareModal from './QrShareModal.svelte'

  let dialog = $state<HTMLDialogElement>()
  let busy = $state(false)
  let error = $state('')
  const panel = $derived(appNavigation.panel)

  $effect(() => {
    if (!dialog) return
    if (!panel) {
      if (dialog.open) dialog.close()
      return
    }
    if (!dialog.open) dialog.showModal()
    const current = dialog
    void tick().then(() => {
      if (current.open && appNavigation.panel === panel) current.querySelector<HTMLElement>('[data-initial-focus]')?.focus()
    })
  })

  function close() {
    if (busy) return
    error = ''
    appNavigation.close()
  }

  function leavePanel() {
    close()
    settingsOverlay.hide()
  }

  function go(route: string) {
    leavePanel()
    router.navigate(route)
  }

  function lock() {
    leavePanel()
    lockStore.lockNow()
  }

  async function logout() {
    busy = true
    error = ''
    try {
      await authStore.logout()
      appNavigation.close()
      settingsOverlay.hide()
      router.navigate('#/login')
    } catch {
      error = 'Не удалось выйти. Попробуйте ещё раз.'
    } finally {
      busy = false
    }
  }
</script>

<!-- Native modal keeps the drawer above conference and settings overlays. -->
<!-- svelte-ignore a11y_click_events_have_key_events -->
<dialog bind:this={dialog} id="frunicate-navigation" class:drawer={panel === 'menu'} aria-label={
    panel === 'menu' ? 'Меню Frunicate' : panel === 'conference' ? 'Конференции' : panel === 'qr' ? 'QR-код контакта' : 'Выход из аккаунта'
  }
  oncancel={(event) => { event.preventDefault(); close() }}
  onkeydown={(event) => { if (event.key === 'Escape') event.stopPropagation() }}
  onclick={(event) => { if (event.target === dialog) close() }}>
  {#if panel === 'menu' && authStore.user}
    <div class="drawer-body">
      <div class="drawer-header">
        <Avatar username={authStore.user.username} displayName={authStore.user.displayName} src={authStore.user.avatar || undefined} />
        <button type="button" class="icon-btn ghost dismiss" aria-label="Закрыть меню" onclick={close} data-initial-focus>
          <Icon name="x" size={18} />
        </button>
        <strong>{authStore.user.displayName || authStore.user.username}</strong>
        <span class="hint">@{authStore.user.username}</span>
      </div>
      <nav aria-label="Разделы Frunicate">
        <button type="button" onclick={() => go('#/')}><Icon name="home" size={19} /> Главная</button>
        <button type="button" onclick={() => go('#/chat')}><Icon name="chat" size={19} /> Чаты</button>
        <button type="button" onclick={() => go('#/chat?archive=1')}><Icon name="archive" size={19} /> Архив</button>
        <button type="button" onclick={() => appNavigation.open('conference')}><Icon name="camera" size={19} /> Создать или войти в конференцию</button>
        <button type="button" onclick={() => go('#/conference-history')}><Icon name="clock" size={19} /> История конференций</button>
        <button type="button" onclick={() => appNavigation.open('qr')}><Icon name="qr" size={19} /> QR-код</button>
        <button type="button" onclick={() => { close(); settingsOverlay.show() }}><Icon name="settings" size={19} /> Настройки</button>
        <a class="app-download-link" href="/download"><Icon name="download" size={19} /> Скачать приложение</a>
        {#if authStore.user.isAdmin}
          <button type="button" onclick={() => go('#/admin')}><Icon name="shield" size={19} /> Админка</button>
        {/if}
        {#if lockStore.passcodeSet}
          <button type="button" onclick={lock}><Icon name="lock" size={19} /> Заблокировать</button>
        {/if}
      </nav>
      <div class="drawer-footer">
        <button class="logout-link" type="button" onclick={() => appNavigation.open('logout')}>
          <Icon name="logout" size={19} /> Выйти
        </button>
      </div>
    </div>
  {:else if panel === 'conference'}
    <div class="panel stack">
      <div class="row panel-heading">
        <h2>Конференции</h2>
        <button type="button" class="icon-btn ghost dismiss" aria-label="Закрыть" onclick={close} data-initial-focus><Icon name="x" size={18} /></button>
      </div>
      <ConferenceEntry beforeNavigate={leavePanel} />
    </div>
  {:else if panel === 'qr'}
    <QrShareModal onClose={close} />
  {:else if panel === 'logout'}
    <div class="panel stack">
      <h2>Выйти из аккаунта?</h2>
      <p class="hint">Чтобы вернуться, нужно будет войти снова.</p>
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <div class="row confirm-actions">
        <button type="button" class="ghost" onclick={close} disabled={busy} data-initial-focus>Отмена</button>
        <button type="button" class="danger" onclick={logout} disabled={busy}>Выйти</button>
      </div>
    </div>
  {/if}
</dialog>

<style>
  dialog {
    max-height: min(90dvh, 42rem);
    width: min(26rem, calc(100% - 2rem));
    max-width: none;
    padding: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    color: var(--text);
    background: var(--surface);
    overflow: auto;
    box-shadow: 0 16px 60px #0004;
  }
  dialog::backdrop { background: #08071280; }
  dialog.drawer {
    inset: 0 auto 0 0;
    width: min(21rem, calc(100% - 2.75rem));
    height: 100dvh;
    max-height: none;
    margin: 0;
    border-width: 0 1px 0 0;
    border-radius: 0;
    animation: drawer-in 170ms ease-out;
  }
  @keyframes drawer-in { from { transform: translateX(-100%); } }
  @media (prefers-reduced-motion: reduce) { dialog.drawer { animation: none; } }

  .drawer-body { display: flex; flex-direction: column; min-height: 100%; }
  .drawer-header {
    padding: max(1.15rem, env(safe-area-inset-top)) 1.15rem 1rem;
    position: relative;
    display: grid;
    justify-items: start;
    gap: 0.25rem;
    overflow-wrap: anywhere;
    background: color-mix(in srgb, var(--accent) 10%, var(--surface));
    border-bottom: 1px solid var(--border);
  }
  .drawer-header :global(.avatar-circle) { font-size: 3.25rem; margin-bottom: 0.45rem; }
  .drawer-header .dismiss { position: absolute; top: max(0.55rem, env(safe-area-inset-top)); right: 0.55rem; }
  .dismiss { border-color: transparent; }
  nav { display: grid; gap: 0.2rem; padding: 0.55rem; }
  nav button, .drawer-footer button {
    display: flex;
    align-items: center;
    gap: 0.85rem;
    text-align: left;
    padding: 0.65rem 0.7rem;
    min-height: 44px;
    border-color: transparent;
    background: transparent;
  }
  nav a { gap: .85rem; padding: .65rem .7rem; border-radius: var(--radius-md); text-decoration: none; }
  nav button:hover, nav a:hover, .drawer-footer button:hover { background: var(--surface-2); }
  nav button :global(svg), .drawer-footer button :global(svg) { flex-shrink: 0; }
  .drawer-footer { margin-top: auto; padding: 0.55rem 0.55rem max(0.55rem, env(safe-area-inset-bottom)); border-top: 1px solid var(--border); }
  .drawer-footer .logout-link { width: 100%; color: var(--danger); }
  .panel { padding: 1rem; }
  h2, p { margin: 0; }
  h2 { font-size: 1.13rem; }
  .panel-heading { justify-content: space-between; }
  .confirm-actions { justify-content: flex-end; }
</style>
