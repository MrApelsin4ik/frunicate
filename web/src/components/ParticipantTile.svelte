<script lang="ts">
  import { onDestroy, type Snippet } from 'svelte'
  import { getSharedAudioContext } from '../lib/audio/context'
  import { applySinkId } from '../lib/devices/devices'
  import { mediaSettings } from '../lib/stores/mediaSettings.svelte'
  import { watchSpeaking } from '../lib/audio/speaking'
  import { audioUnblock } from '../lib/stores/audioUnblock.svelte'
  import Avatar from './Avatar.svelte'

  let {
    username,
    displayName,
    avatar,
    audioTrack,
    cameraTrack,
    screenTrack,
    connectionState,
    onSpeakingChange,
    audioEnabled = true,
    titleAction,
  }: {
    username: string
    displayName: string
    avatar?: string
    audioTrack?: MediaStreamTrack
    cameraTrack?: MediaStreamTrack
    screenTrack?: MediaStreamTrack
    connectionState: RTCPeerConnectionState
    onSpeakingChange?: (speaking: boolean) => void
    // False when this same participant is already playing audio through
    // another mounted instance elsewhere (sidebar mode duplicates the main
    // tile into the side strip as a thumbnail). Still decodes/plays
    // normally, just forced to gain 0 -- toggling this is then an instant
    // silent<->audible flip instead of a re-wire.
    audioEnabled?: boolean
    titleAction?: Snippet<[string]>
  } = $props()

  let audioEl: HTMLAudioElement | undefined = $state()
  let cameraEl: HTMLVideoElement | undefined = $state()
  let screenEl: HTMLVideoElement | undefined = $state()

  // Analysis-only tap for the speaking indicator -- deliberately NOT in the
  // playback path (a raw WebRTC track routed through Web Audio before ever
  // reaching an element is what silently broke decode entirely, see the
  // audio graph note below).
  let analyserSource: MediaStreamAudioSourceNode | undefined
  let wiredTrackId: string | undefined
  let stopSpeaking: (() => void) | undefined
  let speaking = $state(false)

  let gainNode = $state.raw<GainNode>()
  let elementSource: MediaElementAudioSourceNode | undefined

  const volume = $derived(mediaSettings.volumeFor(username))
  const connectionLabel: Record<RTCPeerConnectionState, string> = {
    new: 'Подключение…',
    connecting: 'Подключение…',
    connected: 'В сети',
    disconnected: 'Переподключение…',
    failed: 'Связь потеряна',
    closed: 'Отключён',
  }

  $effect(() => {
    if (!audioTrack || audioTrack.id === wiredTrackId) return
    wiredTrackId = audioTrack.id

    analyserSource?.disconnect()
    stopSpeaking?.()

    const ctx = getSharedAudioContext()

    if (audioEl) {
      audioEl.srcObject = new MediaStream([audioTrack])
      // The bare `autoplay` attribute swallows a block silently -- calling
      // play() ourselves is the only way to find out (see audioUnblock.svelte.ts).
      audioEl.play().catch(() => {
        audioUnblock.blocked = true
      })

      // Volume boost past 100% needs a GainNode, but routing the raw
      // WebRTC track through Web Audio before it ever reaches an element
      // is exactly what silently broke decode entirely (confirmed via
      // getStats(): bytes kept arriving, totalSamplesDuration stayed at 0,
      // in headless testing and on a real call). This taps the ELEMENT's
      // already-decoded output instead -- decode happens the normal way
      // via play() above, Web Audio only sees PCM that already exists.
      // Created once per element (throws if called twice on the same
      // one), not per track -- later track swaps just update srcObject.
      if (!elementSource) {
        elementSource = ctx.createMediaElementSource(audioEl)
        const gain = ctx.createGain()
        gain.gain.value = audioEnabled ? volume : 0
        elementSource.connect(gain).connect(ctx.destination)
        gainNode = gain
      }
    }

    analyserSource = ctx.createMediaStreamSource(new MediaStream([audioTrack]))
    stopSpeaking = watchSpeaking(ctx, analyserSource, (v) => {
      speaking = v
      onSpeakingChange?.(v)
    })
  })

  // A muted duplicate (audioEnabled=false) still decodes normally -- it's
  // just forced silent via gain, so switching which instance is "the" main
  // one is an instant gain flip, not a re-wire/replay dance.
  $effect(() => {
    if (gainNode) gainNode.gain.value = audioEnabled ? volume : 0
  })

  $effect(() => {
    if (!cameraEl) return
    if (!cameraTrack) {
      cameraEl.srcObject = null
      return
    }
    cameraEl.srcObject = new MediaStream([cameraTrack])
    cameraEl.play().catch(() => {
      audioUnblock.blocked = true
    })
  })

  $effect(() => {
    if (!screenEl) return
    if (!screenTrack) {
      screenEl.srcObject = null
      return
    }
    screenEl.srcObject = new MediaStream([screenTrack])
    screenEl.play().catch(() => {
      audioUnblock.blocked = true
    })
  })

  $effect(() => {
    if (audioEl && mediaSettings.value.speakerId) void applySinkId(audioEl, mediaSettings.value.speakerId)
  })

  onDestroy(() => {
    elementSource?.disconnect()
    gainNode?.disconnect()
    analyserSource?.disconnect()
    stopSpeaking?.()
  })

</script>

<div class="tile" class:speaking>
  <!-- svelte-ignore a11y_media_has_caption -->
  <audio bind:this={audioEl}></audio>
  {#if screenTrack}
    <!-- svelte-ignore a11y_media_has_caption -->
    <video bind:this={screenEl} playsinline class="primary"></video>
    {#if cameraTrack}
      <!-- svelte-ignore a11y_media_has_caption -->
      <video bind:this={cameraEl} playsinline class="pip"></video>
    {/if}
  {:else if cameraTrack}
    <!-- svelte-ignore a11y_media_has_caption -->
    <video bind:this={cameraEl} playsinline class="primary"></video>
  {:else}
    <div class="avatar-wrap">
      <Avatar {username} {displayName} src={avatar || undefined} />
    </div>
  {/if}
  <div class="meta">
    <div class="name-row"><span class="name">{displayName}</span>{@render titleAction?.(username)}</div>
    {#if connectionState !== 'connected'}
      <span class="state">{connectionLabel[connectionState]}</span>
    {/if}
  </div>

</div>

<style>
  .tile {
    position: relative;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 0.75rem;
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    align-items: center;
  }
  video.primary {
    width: 100%;
    aspect-ratio: 4 / 3;
    background: black;
    border-radius: 8px;
    object-fit: cover;
  }
  video.pip {
    position: absolute;
    width: 30%;
    aspect-ratio: 4 / 3;
    right: 0.75rem;
    bottom: 2.25rem;
    border-radius: 6px;
    border: 1px solid var(--border);
    object-fit: cover;
  }
  .avatar-wrap {
    width: 100%;
    aspect-ratio: 4 / 3;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--surface-2);
    border-radius: 8px;
  }
  .avatar-wrap :global(.avatar-circle) { font-size: clamp(3rem, 8vw, 5rem); }
  .avatar-wrap :global(.avatar-letter) { font-size: 0.44em; }
  .meta {
    display: flex;
    justify-content: space-between;
    gap: 0.4rem;
    width: 100%;
    font-size: 0.85rem;
    color: var(--text-dim);
  }
  .name-row { display: flex; align-items: center; gap: 0.25rem; min-width: 0; }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .state { flex-shrink: 0; }
</style>
