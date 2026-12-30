<script lang="ts">
  import AppMenuButton from './AppMenuButton.svelte'
  import { lockStore } from '../lib/stores/lock.svelte'
  import { chatStore } from '../lib/stores/chat.svelte'
  import ProfileMenu from './ProfileMenu.svelte'
  import Icon from './Icon.svelte'

  let { compact = false }: { compact?: boolean } = $props()

  // Ticks once a second only while disconnected, purely to keep the
  // reconnect countdown live -- otherwise idle (K: WS status icon).
  let now = $state(Date.now())
  $effect(() => {
    if (chatStore.wsStatus !== 'disconnected' || chatStore.reconnectAt == null) return
    const id = setInterval(() => (now = Date.now()), 250)
    return () => clearInterval(id)
  })

  const reconnectSecs = $derived(
    chatStore.reconnectAt != null ? Math.max(0, Math.ceil((chatStore.reconnectAt - now) / 1000)) : undefined,
  )

  const wsTitle = $derived(
    chatStore.wsStatus === 'connected'
      ? 'Подключено'
      : chatStore.wsStatus === 'connecting'
        ? 'Подключение…'
        : `Нет соединения${reconnectSecs != null ? ` — переподключение через ${reconnectSecs} с` : ''}`,
  )
</script>

<header class="app-header" class:compact>
  {#if !compact}<AppMenuButton />{/if}
  <div class="row header-actions">
    <span
      class="ws-status"
      class:connecting={chatStore.wsStatus === 'connecting'}
      class:disconnected={chatStore.wsStatus === 'disconnected'}
      title={wsTitle}
      aria-label={wsTitle}
    >
      <Icon name={chatStore.wsStatus === 'disconnected' ? 'wifi-off' : 'wifi'} size={15} />
    </span>
    {#if !compact && lockStore.passcodeSet}
      <button class="icon-btn ghost" onclick={() => lockStore.lockNow()} aria-label="Заблокировать" title="Заблокировать">
        <Icon name="lock" size={16} />
      </button>
    {/if}
    <ProfileMenu {compact} />
  </div>
</header>

<style>
  .app-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0.35rem 0.6rem;
    border-bottom: 1px solid var(--border);
  }
  .header-actions {
    gap: var(--space-2);
  }
  .app-header.compact { border: 0; padding: 0; }
  .compact .header-actions { position: relative; }
  .compact .ws-status {
    position: absolute;
    left: 1.65rem;
    bottom: 0;
    padding: 2px;
    border-radius: 50%;
    background: var(--surface);
    z-index: 1;
    pointer-events: none;
  }
  .compact .ws-status :global(svg) { width: 0.7rem; height: 0.7rem; }
  .ws-status {
    display: inline-flex;
    align-items: center;
    color: var(--accent-bright);
    opacity: 0.85;
  }
  .ws-status.disconnected {
    color: #e5484d;
  }
  .ws-status.connecting {
    animation: ws-pulse 1.2s ease-in-out infinite;
  }
  @keyframes ws-pulse {
    0%, 100% { opacity: 0.4; }
    50% { opacity: 1; }
  }
</style>
