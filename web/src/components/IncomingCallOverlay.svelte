<script lang="ts">
  import { onMount } from 'svelte'
  import { directCallStore } from '../lib/stores/incomingCall.svelte'
  import { getSharedAudioContext } from '../lib/audio/context'
  import { mutedChats } from '../lib/stores/mutedChats.svelte'
  import Avatar from './Avatar.svelte'
  import Icon from './Icon.svelte'

  const call = $derived(directCallStore.active)
  const audible = $derived(call && (call.outgoing || !mutedChats.isMuted(call.chatId)))

  onMount(() => {
    const unlock = () => { try { void getSharedAudioContext() } catch { /* WebAudio is optional. */ } }
    window.addEventListener('click', unlock, { once: true })
    return () => window.removeEventListener('click', unlock)
  })

  $effect(() => {
    if (!audible || !call) return
    const outgoing = call.outgoing
    const playing = new Set<OscillatorNode>()
    function play() {
      try {
        const context = getSharedAudioContext()
        if (context.state !== 'running') return
        const now = context.currentTime
        const tone = context.createOscillator()
        const gain = context.createGain()
        const duration = outgoing ? 0.8 : 1.05
        tone.frequency.value = outgoing ? 425 : 490
        gain.gain.setValueAtTime(0, now)
        gain.gain.linearRampToValueAtTime(0.1, now + 0.045)
        gain.gain.setValueAtTime(0.1, now + duration - 0.07)
        gain.gain.linearRampToValueAtTime(0, now + duration)
        tone.connect(gain).connect(context.destination)
        tone.onended = () => { playing.delete(tone); tone.disconnect(); gain.disconnect() }
        playing.add(tone)
        tone.start(now)
        tone.stop(now + duration)
      } catch { /* WebAudio is optional while ringing. */ }
    }
    play()
    const timer = window.setInterval(play, outgoing ? 4000 : 2600)
    return () => {
      clearInterval(timer)
      for (const tone of playing) tone.stop()
    }
  })
</script>

{#if call}
  <div class="incoming-call-overlay" role="dialog" aria-modal="true" aria-label={call.outgoing ? 'Исходящий звонок' : 'Входящий звонок'}>
    <div class="incoming-call-card">
      <span class="incoming-call-avatar">
        <Avatar username={call.peer} displayName={call.name || call.peer} src={call.avatar || undefined} />
      </span>
      <p class="incoming-call-name">{call.name || call.peer}</p>
      <p class="hint">{call.outgoing ? 'Звоню…' : 'Входящий звонок…'}</p>
      <div class="incoming-call-actions">
        <button class="icon-btn danger" onclick={() => directCallStore.act(call.outgoing ? 'cancel' : 'decline')}
          disabled={directCallStore.busy} aria-label={call.outgoing ? 'Отменить звонок' : 'Отклонить'}>
          <span class="rotate-135"><Icon name="phone" size={22} /></span>
        </button>
        {#if !call.outgoing}
          <button class="icon-btn primary" onclick={() => directCallStore.act('accept')} disabled={directCallStore.busy} aria-label="Ответить">
            <Icon name="phone" size={22} />
          </button>
        {/if}
      </div>
    </div>
  </div>
{/if}

<style>
  .incoming-call-overlay {
    position: fixed;
    inset: 0;
    background: rgba(10, 10, 12, 0.75);
    backdrop-filter: blur(3px);
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 100;
    padding: var(--space-4);
  }
  .incoming-call-card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-lg);
    padding: var(--space-6);
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-2);
    max-width: 320px;
    width: 100%;
    animation: incoming-call-in 0.2s ease-out;
  }
  @keyframes incoming-call-in {
    from {
      opacity: 0;
      transform: scale(0.94);
    }
    to {
      opacity: 1;
      transform: scale(1);
    }
  }
  .incoming-call-avatar {
    font-size: 3rem;
  }
  .incoming-call-name {
    font-size: 1.15rem;
    font-weight: 600;
    margin-top: var(--space-2);
  }
  .incoming-call-actions {
    display: flex;
    gap: var(--space-5);
    margin-top: var(--space-4);
  }
  .incoming-call-actions .icon-btn {
    width: 3.5rem;
    height: 3.5rem;
    animation: incoming-call-pulse 1.4s ease-in-out infinite;
  }
  .incoming-call-actions .icon-btn.primary {
    animation-delay: 0.2s;
  }
  @keyframes incoming-call-pulse {
    0%,
    100% {
      box-shadow: 0 0 0 0 rgba(255, 255, 255, 0.15);
    }
    50% {
      box-shadow: 0 0 0 10px rgba(255, 255, 255, 0);
    }
  }
  .rotate-135 {
    display: inline-flex;
    transform: rotate(135deg);
  }
</style>
