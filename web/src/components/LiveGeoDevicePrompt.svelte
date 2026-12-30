<script lang="ts">
  import { liveGeo } from '../lib/stores/liveGeo.svelte'
  import Icon from './Icon.svelte'
  import { chatStore } from '../lib/stores/chat.svelte'
</script>

{#each liveGeo.pending.slice(0, 3) as share (share.messageId)}
  {@const chat = chatStore.chats.find(item => item.id === share.chatId)}
  <div class="geo-device-prompt row" role="region" aria-label="Геопозиция на этом устройстве">
    <Icon name="map-pin" size={18} />
    <span>{liveGeo.error || (chat?.title || chat?.peer?.displayName
      ? `Передача геопозиции в «${chat.title || chat.peer?.displayName}»`
      : 'Это устройство выбрано для передачи геопозиции.')}</span>
    <button class="ghost" type="button" onclick={() => liveGeo.allow(share)}>Разрешить на этом устройстве</button>
  </div>
{/each}

<style>
  .geo-device-prompt {
    background: var(--surface);
    border-bottom: 1px solid var(--border);
    padding: 0.35rem 0.65rem;
    font-size: 0.82rem;
    flex-wrap: wrap;
  }
  .geo-device-prompt span { flex: 1; }
</style>
