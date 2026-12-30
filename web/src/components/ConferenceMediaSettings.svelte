<script lang="ts">
  import { onMount, onDestroy, tick, untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import { createLocalAudioPipeline, type LocalAudioPipeline } from '../lib/audio/localPipeline'
  import { mediaSettings, type MediaSettings } from '../lib/stores/mediaSettings.svelte'
  import { CAMERA_FRAME_RATES, CAMERA_RESOLUTIONS, cameraPermission, conferenceFacing, isMobileCamera, openConferenceCamera,
    type CameraBackground, type CameraPreferences } from '../lib/media/camera'
  import { resizeImageToDataUrl } from '../lib/imageResize'
  import { listDevices, type DeviceLists } from '../lib/devices/devices'

  type Preferences = CameraPreferences & Pick<MediaSettings, 'micId' | 'rnnoiseEnabled' | 'micGain'>
  let { initialBackground, liveCamera, rnnoiseEnabled, onApply, onClose }: {
    initialBackground: CameraBackground
    liveCamera?: MediaStream
    rnnoiseEnabled: boolean
    onApply: (settings: Preferences, background: CameraBackground) => Promise<void>
    onClose: () => void
  } = $props()

  function settings(): Preferences {
    const { micId, cameraId, cameraResolution, cameraFrameRate, micGain } = mediaSettings.value
    return { micId, cameraId, cameraResolution, cameraFrameRate, rnnoiseEnabled, micGain }
  }

  const initial = settings()
  let draft = $state<Preferences>({ ...initial })
  let background = $state<CameraBackground>(untrack(() => initialBackground))
  let tab = $state<'camera' | 'microphone'>('camera')
  let devices = $state<DeviceLists>({ cameras: [], microphones: [], speakers: [] })
  let video = $state<HTMLVideoElement>()
  let cameraVisible = $state(false)
  let loadingCamera = $state(false)
  let cameraError = $state('')
  let micError = $state('')
  let saving = $state(false)
  let saveError = $state('')
  let disposed = false
  let previewRequest = 0
  let stopPreview: (() => void) | undefined
  let recordPipeline: LocalAudioPipeline | undefined
  let micLevel = $state(0)
  let recorder: MediaRecorder | undefined
  let recording = $state(false)
  let acquiringMic = $state(false)
  let audioUrl = $state('')
  let micTimer: number | undefined
  let dialog = $state<HTMLDialogElement>()

  async function refreshDevices() {
    const inputs = await listDevices().catch(() => undefined)
    if (!disposed && inputs) devices = inputs
  }

  function releaseCamera() {
    previewRequest++
    stopPreview?.()
    stopPreview = undefined
    if (video) video.srcObject = null
    loadingCamera = false
  }

  async function previewCamera() {
    releaseCamera()
    cameraVisible = true
    loadingCamera = true
    cameraError = ''
    const request = previewRequest
    let input: MediaStream | undefined
    let ownStream = false
    let stopEffect: (() => void) | undefined
    const cleanup = () => {
      stopEffect?.()
      if (ownStream) input?.getTracks().forEach(track => track.stop())
    }
    try {
      const useLive = liveCamera?.getVideoTracks().some(track => track.readyState === 'live')
        && draft.cameraId === initial.cameraId && draft.cameraResolution === initial.cameraResolution
        && draft.cameraFrameRate === initial.cameraFrameRate && background === initialBackground
      if (useLive) {
        input = liveCamera
      } else {
        input = await openConferenceCamera(draft, {
          facing: isMobileCamera() ? conferenceFacing() : undefined,
          fallback: draft.cameraId === initial.cameraId,
        })
        ownStream = true
      }
      if (!input || request !== previewRequest) return
      let stream = input
      if (!useLive && background.mode !== 'off') {
        const { startCameraBackground } = await import('../lib/media/cameraBackground')
        const effect = await startCameraBackground(input, background, () => {
          if (request !== previewRequest) return
          releaseCamera()
          cameraError = 'Не удалось применить виртуальный фон'
        })
        stopEffect = effect.stop
        stream = effect.stream
      }
      await tick()
      if (request !== previewRequest || !video) return
      video.srcObject = stream
      await video.play()
      if (request !== previewRequest) return
      stopPreview = cleanup
      void refreshDevices()
    } catch (error) {
      if (request === previewRequest) cameraError = error instanceof DOMException && error.name === 'NotAllowedError'
        ? 'Разрешите камеру в настройках сайта' : 'Не удалось открыть предпросмотр'
    } finally {
      if (stopPreview !== cleanup) cleanup()
      if (request === previewRequest) loadingCamera = false
    }
  }

  function changeCamera() {
    if (cameraVisible) void previewCamera()
  }

  async function selectPhoto(event: Event) {
    const input = event.currentTarget as HTMLInputElement
    const file = input.files?.[0]
    input.value = ''
    if (!file) return
    try {
      const image = await resizeImageToDataUrl(file, 1280)
      if (disposed) return
      background = { mode: 'image', image }
      changeCamera()
    } catch {
      cameraError = 'Не удалось открыть это изображение'
    }
  }

  function stopMicTest() {
    clearTimeout(micTimer)
    if (recorder?.state === 'recording') recorder.stop()
  }

  async function recordMicTest() {
    if (recording || acquiringMic) return
    micError = ''
    acquiringMic = true
    try {
      const pipeline = await createLocalAudioPipeline(draft.micId,
        draft.rnnoiseEnabled, draft.micGain, draft.micId === initial.micId)
      if (disposed) {
        pipeline.close()
        return
      }
      recordPipeline = pipeline
      const test = new MediaRecorder(pipeline.stream)
      recorder = test
      const chunks: BlobPart[] = []
      test.ondataavailable = event => { if (event.data.size) chunks.push(event.data) }
      test.onstop = () => {
        pipeline.close()
        micLevel = 0
        if (recordPipeline === pipeline) recordPipeline = undefined
        recorder = undefined
        if (disposed) return
        recording = false
        if (!chunks.length) return
        if (audioUrl) URL.revokeObjectURL(audioUrl)
        audioUrl = URL.createObjectURL(new Blob(chunks, { type: test.mimeType }))
      }
      test.onerror = () => { if (!disposed) micError = 'Не удалось записать звук' }
      test.start()
      pipeline.watchLevel(level => { micLevel = level })
      recording = true
      micTimer = window.setTimeout(stopMicTest, 15000)
      void refreshDevices()
    } catch {
      recordPipeline?.close()
      recordPipeline = undefined
      micError = 'Не удалось открыть микрофон. Проверьте разрешение браузера.'
    } finally {
      acquiringMic = false
    }
  }

  function switchTab(next: 'camera' | 'microphone') {
    if (next === tab) return
    tab = next
    if (next === 'microphone') releaseCamera()
    else if (cameraVisible) void previewCamera()
  }

  async function apply() {
    saving = true
    saveError = ''
    releaseCamera()
    stopMicTest()
    recordPipeline?.close()
    try {
      await onApply({ ...draft }, background)
      onClose()
    } catch {
      saveError = 'Не удалось применить настройки. Проверьте выбранные устройства.'
    } finally {
      saving = false
    }
  }

  onMount(() => {
    dialog?.showModal()
    void refreshDevices()
    void cameraPermission().then(permission => {
      if (!disposed && tab === 'camera' && !cameraVisible && (liveCamera || permission === 'granted')) void previewCamera()
    })
    navigator.mediaDevices?.addEventListener('devicechange', refreshDevices)
  })

  onDestroy(() => {
    disposed = true
    releaseCamera()
    stopMicTest()
    recordPipeline?.close()
    if (audioUrl) URL.revokeObjectURL(audioUrl)
    navigator.mediaDevices?.removeEventListener('devicechange', refreshDevices)
  })
</script>

<dialog class="media-settings" bind:this={dialog} aria-labelledby="conference-media-settings-title"
  oncancel={(event) => { event.preventDefault(); if (!saving) onClose() }}>
  <header>
    <h2 id="conference-media-settings-title">Настройки конференции</h2>
    <button type="button" class="icon-btn ghost" aria-label="Закрыть настройки" disabled={saving} onclick={onClose}>
      <Icon name="x" size={18} />
    </button>
  </header>
  <div class="tabs" role="group" aria-label="Устройства">
    <button type="button" class="ghost" aria-pressed={tab === 'camera'} onclick={() => switchTab('camera')}><Icon name="camera" size={16} /> Камера</button>
    <button type="button" class="ghost" aria-pressed={tab === 'microphone'} onclick={() => switchTab('microphone')}><Icon name="mic" size={16} /> Микрофон</button>
  </div>
  <div class="settings-content">
    {#if tab === 'camera'}
      <div class="camera-preview">
        {#if cameraVisible}
          <!-- svelte-ignore a11y_media_has_caption -->
          <video bind:this={video} autoplay playsinline muted></video>
        {/if}
        {#if !cameraVisible || cameraError}
          <button type="button" class="ghost" disabled={loadingCamera} onclick={previewCamera}>Включить предпросмотр</button>
        {:else if loadingCamera}
          <span role="status">Открываем камеру…</span>
        {/if}
      </div>
      {#if cameraError}<p class="error" role="status">{cameraError}</p>{/if}
      <label class="field">
        <span>Камера</span>
        <select bind:value={draft.cameraId} onchange={changeCamera}>
          <option value={undefined}>По умолчанию</option>
          {#each devices.cameras.filter(device => device.deviceId) as device (device.deviceId)}
            <option value={device.deviceId}>{device.label}</option>
          {/each}
        </select>
      </label>
      <div class="quality">
        <label class="field">
          <span>Разрешение до</span>
          <select bind:value={draft.cameraResolution} onchange={changeCamera}>
            {#each CAMERA_RESOLUTIONS as resolution (resolution)}
              <option value={resolution}>{resolution}p</option>
            {/each}
          </select>
        </label>
        <label class="field">
          <span>Частота кадров до</span>
          <select bind:value={draft.cameraFrameRate} onchange={changeCamera}>
            {#each CAMERA_FRAME_RATES as fps (fps)}
              <option value={fps}>{fps} кадр/с</option>
            {/each}
          </select>
        </label>
      </div>
      <div class="background-controls">
        <span>Виртуальный фон</span>
        <div role="group" aria-label="Виртуальный фон">
          <button type="button" class="ghost" aria-pressed={background.mode === 'off'}
            onclick={() => { background = { mode: 'off' }; changeCamera() }}>Без фона</button>
          <button type="button" class="ghost" aria-pressed={background.mode === 'blur'}
            onclick={() => { background = { mode: 'blur' }; changeCamera() }}>Размытие</button>
          <label class="image-picker" class:active={background.mode === 'image'}>
            {background.mode === 'image' ? 'Заменить изображение' : 'Изображение'}
            <input type="file" accept="image/*" onchange={selectPhoto} />
          </label>
        </div>
      </div>
    {:else}
      <label class="field">
        <span>Микрофон</span>
        <select bind:value={draft.micId} disabled={recording || acquiringMic}>
          <option value={undefined}>По умолчанию</option>
          {#each devices.microphones.filter(device => device.deviceId) as device (device.deviceId)}
            <option value={device.deviceId}>{device.label}</option>
          {/each}
        </select>
      </label>
      <label class="toggle">
        <span>Шумоподавление RNNoise</span>
        <input type="checkbox" bind:checked={draft.rnnoiseEnabled} disabled={recording || acquiringMic} />
      </label>
      <label class="field">
        <span>Усиление микрофона · {Math.round(draft.micGain * 100)}%</span>
        <input type="range" min="0" max="2" step="0.05" bind:value={draft.micGain} style:--fill={`${draft.micGain * 50}%`} disabled={recording || acquiringMic} />
      </label>
      <div class="mic-test">
        <button type="button" class="ghost" disabled={acquiringMic} onclick={recording ? stopMicTest : recordMicTest}>
          <Icon name={recording ? 'stop' : 'mic'} size={16} /> {recording ? 'Остановить пробную запись' : 'Записать пробу'}
        </button>
        {#if audioUrl && !recording}
          <!-- svelte-ignore a11y_media_has_caption -->
          <audio src={audioUrl} controls aria-label="Прослушать пробную запись"></audio>
        {/if}
      </div>
      {#if recording}
        <div class="meter" role="meter" aria-label="Уровень микрофона" aria-valuenow={micLevel} aria-valuemin="0" aria-valuemax="100">
          <div class="meter-fill" style="width: {micLevel}%"></div>
        </div>
      {/if}
      {#if micError}<p class="error" role="status">{micError}</p>{/if}
    {/if}
    {#if saveError}<p class="error" role="alert">{saveError}</p>{/if}
  </div>
  <footer>
    <button type="button" class="ghost" disabled={saving} onclick={onClose}>Отмена</button>
    <button type="button" class="primary" disabled={saving} onclick={apply}>{saving ? 'Сохраняем…' : 'Применить'}</button>
  </footer>
</dialog>

<style>
  .media-settings {
    width: min(34rem, calc(100% - 1rem));
    max-height: min(85dvh, 52rem);
    padding: 0;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-lg);
  }
  .media-settings[open] { display: flex; flex-direction: column; }
  .media-settings::backdrop { background: #0009; }
  header, footer, .tabs { display: flex; align-items: center; gap: 0.45rem; padding: 0.65rem 1rem; }
  header { justify-content: space-between; }
  h2 { margin: 0; font-size: 1.1rem; }
  footer { justify-content: flex-end; border-top: 1px solid var(--border); }
  .tabs { border-bottom: 1px solid var(--border); padding-block: 0 0.4rem; }
  .tabs button, .mic-test button { display: inline-flex; align-items: center; gap: 0.35rem; }
  button[aria-pressed='true'], .image-picker.active, .image-picker:focus-within { border-color: var(--accent); }
  .settings-content { padding: 0.75rem 1rem 1rem; display: grid; gap: 0.85rem; overflow-y: auto; }
  .settings-content p { margin: 0; }
  .field span, .background-controls > span { font-size: 0.86rem; color: var(--text-dim); }
  .quality { display: grid; grid-template-columns: 1fr 1fr; gap: 0.75rem; }
  .toggle { display: flex; align-items: center; justify-content: space-between; gap: 0.6rem; }
  .camera-preview { aspect-ratio: 16 / 9; display: grid; place-items: center; background: var(--surface-2); border-radius: var(--radius-md); overflow: hidden; }
  .camera-preview > * { grid-area: 1 / 1; }
  .camera-preview video { width: 100%; height: 100%; object-fit: contain; }
  .background-controls { display: grid; gap: 0.4rem; }
  .background-controls > div { display: flex; flex-wrap: wrap; gap: 0.35rem; }
  .background-controls button, .image-picker { padding: 0.45rem 0.65rem; font-size: 0.82rem; }
  .image-picker { position: relative; border: 1px solid var(--border); border-radius: var(--radius-sm); cursor: pointer; }
  .image-picker input { position: absolute; inset: 0; width: 100%; opacity: 0; cursor: pointer; }
  .mic-test { display: grid; justify-items: start; gap: 0.5rem; }
  .mic-test audio { width: min(100%, 24rem); }
</style>
