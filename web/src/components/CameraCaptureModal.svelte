<script lang="ts">
  import { MAX_CAMERA_FPS } from '../lib/media/camera'
  // AC: snap a photo or record a video clip straight from the chat, instead
  // of only being able to pick an already-existing file. Captured media
  // lands in the same pendingFiles tray a picked file would (via onCapture),
  // so it gets the normal caption/reorder/send flow, not the immediate-send
  // behavior voice/video-circle messages have.
  import { onDestroy, onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import { listDevices, type DeviceOption } from '../lib/devices/devices'

  let { onCapture, onClose }: { onCapture: (file: File) => void; onClose: () => void } = $props()

  let mode = $state<'photo' | 'video'>('photo')
  let facingMode = $state<'user' | 'environment'>('user')
  const mobile = matchMedia('(pointer: coarse)').matches
  let cameraId = $state('')
  let cameraChoices = $state<DeviceOption[]>([])
  let cameraMenuOpen = $state(false)
  let mirrored = $state(false)
  let pending = $state(false)
  let request = 0
  let disposed = false
  let videoEl: HTMLVideoElement | undefined = $state()
  let stream: MediaStream | undefined
  let error = $state('')
  let recording = $state(false)
  let recorder: MediaRecorder | undefined
  let chunks: BlobPart[] = []

  async function openCamera() {
    const current = ++request
    error = ''
    pending = true
    stream?.getTracks().forEach((track) => track.stop())
    stream = undefined
    try {
      const video: MediaTrackConstraints = { frameRate: { max: MAX_CAMERA_FPS } }
      if (mobile) video.facingMode = { ideal: facingMode }
      else if (cameraId) video.deviceId = { exact: cameraId }
      const next = await navigator.mediaDevices.getUserMedia({ video, audio: mode === 'video' })
      if (disposed || current !== request) {
        next.getTracks().forEach((track) => track.stop())
        return
      }
      stream = next
      if (videoEl) videoEl.srcObject = stream
      if (!mobile) {
        const devices = await listDevices().catch(() => undefined)
        if (!disposed && current === request) cameraChoices = devices?.cameras.filter((device) => device.deviceId) ?? []
      }
    } catch {
      if (!disposed && current === request) error = 'Не удалось открыть камеру. Проверьте разрешение браузера.'
    } finally {
      if (!disposed && current === request) pending = false
    }
  }

  onMount(() => void openCamera())
  onDestroy(() => {
    disposed = true
    stream?.getTracks().forEach((track) => track.stop())
  })

  function switchCamera() {
    if (!mobile) {
      cameraMenuOpen = !cameraMenuOpen
      return
    }
    facingMode = facingMode === 'user' ? 'environment' : 'user'
    void openCamera()
  }

  function selectCamera(next: string) {
    cameraMenuOpen = false
    if (next === cameraId) return
    cameraId = next
    void openCamera()
  }

  function setMode(next: 'photo' | 'video') {
    if (mode === next || recording) return
    mode = next
    void openCamera()
  }

  function capturePhoto() {
    if (!videoEl || !stream) return
    const canvas = document.createElement('canvas')
    canvas.width = videoEl.videoWidth
    canvas.height = videoEl.videoHeight
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    ctx.drawImage(videoEl, 0, 0)
    canvas.toBlob(
      (blob) => {
        if (!blob || disposed) return
        onCapture(new File([blob], `photo-${Date.now()}.jpg`, { type: 'image/jpeg' }))
        onClose()
      },
      'image/jpeg',
      0.9,
    )
  }

  function toggleVideoRecording() {
    if (!stream) return
    if (recording) {
      recorder?.stop()
      return
    }
    chunks = []
    const mimeType = MediaRecorder.isTypeSupported('video/webm;codecs=vp9,opus')
      ? 'video/webm;codecs=vp9,opus'
      : MediaRecorder.isTypeSupported('video/webm')
        ? 'video/webm'
        : undefined
    recorder = new MediaRecorder(stream, mimeType ? { mimeType } : undefined)
    recorder.ondataavailable = (e) => {
      if (e.data.size > 0) chunks.push(e.data)
    }
    recorder.onstop = () => {
      if (disposed) return
      recording = false
      const blob = new Blob(chunks, { type: recorder?.mimeType || 'video/webm' })
      onCapture(new File([blob], `video-${Date.now()}.webm`, { type: blob.type }))
      onClose()
    }
    recorder.start()
    recording = true
  }

  function cancel() {
    recorder?.stop()
    onClose()
  }
</script>

<svelte:window onkeydown={(event) => {
  if (event.key !== 'Escape') return
  if (cameraMenuOpen) cameraMenuOpen = false
  else if (!recording) cancel()
}} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget && !recording) cancel() }}>
  <div class="camera-modal">
    <div class="row camera-modal-header">
      <div class="camera-mode-tabs">
        <button type="button" class:active={mode === 'photo'} onclick={() => setMode('photo')}>Фото</button>
        <button type="button" class:active={mode === 'video'} onclick={() => setMode('video')}>Видео</button>
      </div>
      <button type="button" class="icon-btn ghost" onclick={cancel} aria-label="Закрыть" disabled={recording}>
        <Icon name="x" size={18} />
      </button>
    </div>
    <div class="camera-preview">
      <!-- svelte-ignore a11y_media_has_caption -->
      <video bind:this={videoEl} class:mirrored autoplay muted playsinline></video>
      {#if error}<p class="error camera-error">{error}</p>{/if}
      {#if recording}<span class="camera-recording-badge">● Запись</span>{/if}
    </div>
    <div class="row camera-controls">
      <div class="dropdown">
        <button type="button" class="icon-btn ghost" onclick={switchCamera} disabled={recording || pending}
          aria-label={mobile ? 'Сменить камеру' : 'Выбрать камеру'} aria-expanded={mobile ? undefined : cameraMenuOpen}>
          <Icon name="camera-switch" size={18} />
        </button>
        {#if cameraMenuOpen}
          <div class="dropdown-menu capture-camera-menu">
            <button type="button" class:active={!cameraId} onclick={() => selectCamera('')}>Камера по умолчанию</button>
            {#each cameraChoices as camera (camera.deviceId)}
              <button type="button" class:active={cameraId === camera.deviceId} onclick={() => selectCamera(camera.deviceId)}>{camera.label}</button>
            {/each}
          </div>
        {/if}
      </div>
      {#if mode === 'photo'}
        <button type="button" class="camera-shutter" onclick={capturePhoto} disabled={pending || !!error} aria-label="Снять фото"></button>
      {:else}
        <button type="button" class="camera-shutter" class:recording onclick={toggleVideoRecording} disabled={pending || !!error} aria-label={recording ? 'Остановить запись' : 'Начать запись'}></button>
      {/if}
      <button type="button" class="icon-btn ghost" onclick={() => (mirrored = !mirrored)}
        aria-label="Зеркальный предпросмотр" aria-pressed={mirrored}>
        <Icon name="mirror" size={18} />
      </button>
    </div>
  </div>
</div>

<style>
  .camera-modal {
    width: min(480px, 94vw);
    background: var(--surface);
    border-radius: var(--radius-lg);
    overflow: hidden;
    display: flex;
    flex-direction: column;
  }
  .camera-modal-header {
    padding: 0.6rem 0.75rem;
    background: var(--surface-2);
  }
  .camera-mode-tabs {
    display: flex;
    gap: var(--space-1);
    flex: 1;
  }
  .camera-mode-tabs button {
    background: transparent;
    border: 1px solid transparent;
    border-radius: var(--radius-round);
    padding: 0.35em 0.9em;
    color: var(--text-dim);
  }
  .camera-mode-tabs button.active {
    background: var(--surface-3);
    color: var(--text);
  }
  .camera-preview {
    position: relative;
    width: 100%;
    aspect-ratio: 4 / 3;
    background: black;
  }
  .camera-preview video {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .camera-error {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    text-align: center;
    padding: 1rem;
  }
  .camera-recording-badge {
    position: absolute;
    top: 0.6rem;
    left: 0.6rem;
    background: rgba(0, 0, 0, 0.5);
    color: #e5484d;
    font-size: 0.75rem;
    padding: 0.2rem 0.5rem;
    border-radius: var(--radius-round);
  }
  .camera-controls {
    align-items: center;
    justify-content: space-between;
    padding: 1rem;
    background: var(--surface-2);
  }
  .camera-preview video.mirrored { transform: scaleX(-1); }
  .capture-camera-menu {
    top: auto;
    bottom: calc(100% + var(--space-2));
    left: 0;
    right: auto;
    max-height: min(15rem, 40dvh);
    overflow: auto;
  }
  @media (max-height: 520px) and (orientation: landscape) {
    .camera-preview { max-height: 55dvh; }
    .camera-controls { padding-block: 0.4rem; }
  }
  .camera-shutter {
    width: 60px;
    height: 60px;
    border-radius: 50%;
    background: white;
    border: 4px solid var(--surface-3);
    margin: 0 auto;
  }
  .camera-shutter.recording {
    background: #e5484d;
    border-radius: var(--radius-sm);
    width: 32px;
    height: 32px;
  }
</style>
