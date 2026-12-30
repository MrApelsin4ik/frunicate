<script lang="ts">
  import { authStore } from '../lib/stores/auth.svelte'
  import { router } from '../lib/stores/router.svelte'
  import { settingsOverlay } from '../lib/stores/settingsOverlay.svelte'
  import Avatar from './Avatar.svelte'
  import Icon from './Icon.svelte'
  import { appNavigation } from '../lib/stores/appNavigation.svelte'
  import { lockStore } from '../lib/stores/lock.svelte'

  let { compact = false }: { compact?: boolean } = $props()

  let open = $state(false)
  let root: HTMLDivElement | undefined
  // The menu is aligned by available space instead of a fixed side: in the call
  // header the button sits at the right edge, and a menu opening to the right
  // ran off the screen there.
  let align = $state<'left' | 'right' | undefined>(undefined)

  // Minimum menu width from the shared .dropdown-menu rule (12rem), used for a
  // synchronous first guess so the menu does not flash on the wrong side before
  // the effect can measure the real width.
  const MENU_MIN_WIDTH = 192

  function toggle() {
    open = !open
    if (open && root) {
      align = window.innerWidth - root.getBoundingClientRect().left >= MENU_MIN_WIDTH + 8 ? 'left' : 'right'
    }
  }

  $effect(() => {
    if (!open || !root) {
      align = undefined
      return
    }
    const menu = root.querySelector<HTMLElement>('.dropdown-menu')
    if (!menu) return
    const button = root.getBoundingClientRect()
    const width = menu.getBoundingClientRect().width
    const next = window.innerWidth - button.left >= width + 8 ? 'left' : 'right'
    if (align !== next) align = next
  })

  function onWindowClick(e: MouseEvent) {
    if (root && !root.contains(e.target as Node)) open = false
  }

  function onWindowKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') open = false
  }

</script>

<svelte:window onclick={onWindowClick} onkeydown={onWindowKeydown} />

<div class="dropdown" class:compact bind:this={root}>
  <button class="icon-btn ghost" onclick={toggle} aria-label="Профиль" aria-expanded={open}>
    {#if authStore.user}
      <Avatar
        username={authStore.user.username}
        displayName={authStore.user.displayName}
        src={authStore.user.avatar || undefined}
      />
    {/if}
  </button>
  {#if open}
    <div class="dropdown-menu" class:align-left={align === 'left'} class:align-right={align === 'right'}>
      {#if compact}
        <button onclick={() => { open = false; router.navigate('#/') }}>
          <Icon name="arrow-left" size={16} /> На главную
        </button>
        <button onclick={() => { open = false; router.navigate('#/conference-history') }}>
          <Icon name="clock" size={16} /> История конференций
        </button>
      {/if}
      <button
        onclick={() => {
          open = false
          settingsOverlay.show()
        }}
      >
        <Icon name="settings" size={16} />
        Настройки
      </button>
      <button
        onclick={() => {
          open = false
          appNavigation.open('qr')
        }}
      >
        <Icon name="qr" size={16} />
        QR-код
      </button>
      {#if authStore.user?.isAdmin}
        <button
          onclick={() => {
            open = false
            router.navigate('#/admin')
          }}
        >
          <Icon name="shield" size={16} />
          Админка
        </button>
      {/if}
      {#if compact && lockStore.passcodeSet}
        <button onclick={() => { open = false; lockStore.lockNow() }}>
          <Icon name="lock" size={16} /> Заблокировать
        </button>
      {/if}
      <button class="logout-link" onclick={() => { open = false; appNavigation.open('logout') }}>
        <Icon name="logout" size={16} />
        Выйти
      </button>
    </div>
  {/if}
</div>

<style>
  .dropdown-menu .logout-link { color: var(--danger); }
  .icon-btn.ghost :global(.avatar-circle) {
    font-size: 2.6rem;
  }
  .compact .icon-btn.ghost { border: 0; width: 2.5rem; height: 2.5rem; }
  .compact .icon-btn.ghost :global(.avatar-circle) { font-size: 2.1rem; }
  .dropdown-menu.align-left { left: 0; right: auto; }
  .dropdown-menu.align-right { left: auto; right: 0; }
</style>
