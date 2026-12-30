<script lang="ts">
  import type { BroadcastPlayer } from '../lib/conference/broadcast'
  import { mediaSettings } from '../lib/stores/mediaSettings.svelte'
  import { getSharedAudioContext } from '../lib/audio/context'
  import Icon from './Icon.svelte'

  let { player, name, onPause }: { player: BroadcastPlayer; name: string; onPause: () => void } = $props()
  let element = $state<HTMLVideoElement>()
  let gainNode = $state.raw<GainNode>()
  let elementSource: MediaElementAudioSourceNode | undefined

  // The broadcast's sound used to bypass the per-participant volume entirely:
  // it plays through this <video>, not through the tile's audio element, so the
  // slider in the participant menu had nothing to act on. Tapping the element's
  // decoded output (not the raw track) also allows boosting past 100%, and
  // keeps decoding on the normal path.
  const volume = $derived(mediaSettings.volumeFor(player.username))

  $effect(() => {
    if (!element) return
    element.srcObject = player.stream ?? null
    if (player.stream) void element.play().catch(() => {})
    if (!elementSource) {
      const ctx = getSharedAudioContext()
      elementSource = ctx.createMediaElementSource(element)
      const gain = ctx.createGain()
      elementSource.connect(gain).connect(ctx.destination)
      gainNode = gain
    }
  })

  $effect(() => {
    if (gainNode) gainNode.gain.value = volume
  })
</script>

<article class="broadcast-player">
  <div class="row">
    <span>{name}</span>
    <button type="button" class="icon-btn ghost" onclick={onPause} aria-label={`Приостановить трансляцию: ${name}`}>
      <Icon name="pause" size={15} />
    </button>
  </div>
  <!-- svelte-ignore a11y_media_has_caption -->
  <video bind:this={element} controls playsinline autoplay aria-label={`Трансляция: ${name}`}></video>
  {#if !player.stream}<p class="hint" role="status">{player.error ?? 'Подключаем трансляцию…'}</p>{/if}
</article>

<style>
  .broadcast-player { min-width: 0; display: grid; gap: 0.2rem; }
  .row { padding-inline: 0.3rem; }
  span { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  video { width: 100%; height: clamp(90px, 25dvh, 230px); background: #0e0f12; border-radius: var(--radius-md); }
  p { margin: 0; }
</style>
