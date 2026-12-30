<script lang="ts">
  import { conferenceFacing, isMobileCamera, openConferenceCamera } from '../lib/media/camera'
  import { mediaSettings } from '../lib/stores/mediaSettings.svelte'
  import { toastStore } from '../lib/stores/toast.svelte'
  import Avatar from './Avatar.svelte'
  import Icon from './Icon.svelte'

  let {
    username,
    initialDisplayName,
    avatar,
    initialMicEnabled = true,
    joining = false,
    creating = false,
    onConfirm,
    onCancel,
  }: {
    username: string
    initialDisplayName: string
    avatar?: string
    initialMicEnabled?: boolean
    joining?: boolean
    creating?: boolean
    onConfirm: (opts: { name: string; micEnabled: boolean; cameraStream?: MediaStream; limited?: boolean; title?: string }) => void
    onCancel: () => void
  } = $props()

  let name = $state(initialDisplayName)
  let micEnabled = $state(initialMicEnabled)
  let cameraOn = $state(false)
  let limited = $state(false)
  let title = $state('')
  let videoEl: HTMLVideoElement | undefined = $state()
  let cameraStream: MediaStream | undefined

  async function toggleCamera() {
    if (cameraOn) {
      cameraStream?.getTracks().forEach((t) => t.stop())
      cameraStream = undefined
      cameraOn = false
      return
    }
    try {
      cameraStream = await openConferenceCamera(mediaSettings.value, { facing: isMobileCamera() ? conferenceFacing() : undefined })
      cameraOn = true
    } catch {
      cameraOn = false
      toastStore.show({ title: 'Не удалось включить камеру' })
    }
  }

  $effect(() => {
    if (videoEl) videoEl.srcObject = cameraOn ? (cameraStream ?? null) : null
  })

  function confirm() {
    onConfirm({ name: name.trim() || initialDisplayName, micEnabled, cameraStream: cameraOn ? cameraStream : undefined,
      limited: creating && limited, title: creating ? title.trim() : undefined })
  }

  function cancel() {
    if (joining) return
    cameraStream?.getTracks().forEach((t) => t.stop())
    onCancel()
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && cancel()} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  class="modal-overlay"
  onclick={(e) => {
    if (e.target === e.currentTarget) cancel()
  }}
>
  <div class="modal prejoin" role="dialog" aria-modal="true" aria-labelledby="prejoin-title">
    <h2 id="prejoin-title">Перед входом</h2>
    <button class="icon-btn close-btn" onclick={cancel} disabled={joining} aria-label="Закрыть">
      <Icon name="x" size={16} />
    </button>
    <div class="preview">
      {#if cameraOn}
        <!-- svelte-ignore a11y_media_has_caption -->
        <video bind:this={videoEl} autoplay playsinline muted></video>
      {:else}
        <Avatar {username} displayName={name || initialDisplayName} src={avatar || undefined} />
      {/if}
      <div class="row toggles">
        <button
          class="icon-btn {micEnabled ? 'primary' : ''}"
          onclick={() => (micEnabled = !micEnabled)}
          aria-label={micEnabled ? 'Выключить микрофон' : 'Включить микрофон'}
        >
          <Icon name={micEnabled ? 'mic' : 'mic-off'} />
        </button>
        <button
          class="icon-btn {cameraOn ? 'primary' : ''}"
          onclick={toggleCamera}
          aria-label={cameraOn ? 'Выключить камеру' : 'Включить камеру'}
        >
          <Icon name={cameraOn ? 'camera' : 'camera-off'} />
        </button>
      </div>
    </div>
    <div class="field">
      <label for="prejoin-name">Ваше имя в этой конференции</label>
      <input id="prejoin-name" type="text" bind:value={name} />
    </div>
    {#if creating}
      <label class="field">
        Название конференции
        <input type="text" bind:value={title} maxlength="100" placeholder="Необязательно" disabled={joining} />
      </label>
      <label class="row limited-toggle">
        <input type="checkbox" bind:checked={limited} disabled={joining} />
        Пользователи присоединяются как участники
      </label>
    {/if}
    <button class="primary" onclick={confirm} disabled={joining}>
      {joining ? 'Подключение…' : 'Войти'}
    </button>
  </div>
</div>

<style>
  .prejoin {
    position: relative;
    width: min(100%, 410px);
    max-height: calc(var(--app-height) - 2 * var(--space-4));
    overflow: auto;
  }
  h2 { margin: 0; padding-right: 2.5rem; font-size: 1.15rem; }
  .close-btn {
    position: absolute;
    top: var(--space-3);
    right: var(--space-3);
    z-index: 1;
  }
  .limited-toggle { justify-content: flex-start; gap: 0.5rem; }
  .preview {
    position: relative;
    display: flex;
    flex: none;
    align-items: center;
    justify-content: center;
    aspect-ratio: 16 / 10;
    background: color-mix(in srgb, var(--accent) 12%, var(--surface-2));
    border-radius: var(--radius-md);
    overflow: hidden;
  }
  .preview :global(.avatar-circle) {
    font-size: 5rem;
  }
  .preview :global(.avatar-letter) {
    font-size: 0.44em;
  }
  .preview video {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .toggles {
    position: absolute;
    inset: auto 0 0.6rem;
    justify-content: center;
    gap: var(--space-3);
  }
  @media (max-height: 540px) {
    .preview { height: 8rem; aspect-ratio: auto; }
    .preview :global(.avatar-circle) { font-size: 3.5rem; transform: translateY(-0.9rem); }
  }
</style>
