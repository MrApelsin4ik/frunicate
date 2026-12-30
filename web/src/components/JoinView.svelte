<script lang="ts">
  import { onMount } from 'svelte'
  import { router } from '../lib/stores/router.svelte'
  import { consumeJoinError } from '../lib/stores/joinError'
  import { chatStore } from '../lib/stores/chat.svelte'
  import ConferenceEntry from './ConferenceEntry.svelte'
  import Icon from './Icon.svelte'

  let joinError = $state(consumeJoinError() ?? '')

  onMount(() => {
    void chatStore.loadChats()
  })

  const unreadTotal = $derived(chatStore.chats.reduce((sum, c) => sum + c.unreadCount, 0))

  function onWindowKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' && joinError) joinError = ''
  }
</script>

<svelte:window onkeydown={onWindowKeydown} />

{#if joinError}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="modal-overlay"
    onclick={(e) => {
      if (e.target === e.currentTarget) joinError = ''
    }}
  >
    <div class="modal error-modal">
      <div class="error-icon"><Icon name="x" size={22} /></div>
      <p>{joinError}</p>
      <button class="primary" onclick={() => (joinError = '')}>Понятно</button>
    </div>
  </div>
{/if}

<div class="screen">
  <div class="card stack conference-entry">
    <div class="row">
      <h1 class="mode-title"><Icon name="users" size={19} /> Конференции</h1>
    </div>
    <ConferenceEntry beforeNavigate={() => (joinError = '')} />
    <button type="button" class="history-link" onclick={() => router.navigate('#/conference-history')}>
      <Icon name="clock" size={17} /> История конференций
    </button>
  </div>

  <button class="card stack chat-mode" onclick={() => router.navigate('#/chat')}>
    <div class="row">
      <span class="mode-title"><Icon name="chat" size={18} /> Чаты</span>
      {#if unreadTotal > 0}<span class="badge success unread-badge">{unreadTotal}</span>{/if}
    </div>
  </button>
  <a class="app-download-link android-home" href="/download">
    <Icon name="download" size={18} /> Скачать приложение
  </a>
</div>

<style>
  .android-home { justify-content: center; padding: .6rem; }
  .history-link { display: flex; align-items: center; justify-content: center; gap: 0.4rem; }
  .conference-entry .row { gap: 0.55rem; }
  .mode-title {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-weight: 600;
    font-size: 1rem;
    margin: 0;
  }
  .chat-mode {
    width: 100%;
    text-align: left;
    align-items: stretch;
  }
  .chat-mode .row {
    justify-content: flex-start;
    gap: var(--space-2);
  }
  .unread-badge {
    min-width: 1.4em;
    justify-content: center;
  }
  .error-modal {
    align-items: center;
    text-align: center;
  }
  .error-icon {
    width: 3rem;
    height: 3rem;
    border-radius: 50%;
    display: flex;
    align-items: center;
    justify-content: center;
    background: color-mix(in srgb, var(--danger) 18%, var(--surface-2));
    color: var(--danger);
  }
</style>
