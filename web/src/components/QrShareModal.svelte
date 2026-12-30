<script lang="ts">
  import { MAX_CAMERA_FPS } from '../lib/media/camera'
  import { onDestroy } from 'svelte'
  import jsQR from 'jsqr'
  import { authStore } from '../lib/stores/auth.svelte'
  import { chatStore } from '../lib/stores/chat.svelte'
  import { toastStore } from '../lib/stores/toast.svelte'
  import { profileShareLink, toDataUrl, parseShareLink } from '../lib/qr'
  import { router } from '../lib/stores/router.svelte'
  import Icon from './Icon.svelte'

  let { onClose }: { onClose: () => void } = $props()

  let tab = $state<'show' | 'scan'>('show')
  let qrDataUrl = $state('')

  $effect(() => {
    if (tab === 'show' && authStore.user) {
      void toDataUrl(profileShareLink(authStore.user.username)).then((url) => (qrDataUrl = url))
    }
  })

  // Camera access (getUserMedia) is broadly supported, but the native
  // BarcodeDetector decoder isn't -- Chrome/Edge only as of writing, and
  // TS's DOM lib doesn't know it yet either, hence the `any`. Everywhere
  // else (Firefox, Safari, most mobile browsers) this used to just show
  // "not supported" despite the camera working fine -- jsQR below decodes
  // frames in pure JS instead, so scanning works anywhere getUserMedia does.
  const hasBarcodeDetector = typeof (window as any).BarcodeDetector !== 'undefined'
  const scannerSupported = typeof navigator.mediaDevices?.getUserMedia === 'function'

  let videoEl: HTMLVideoElement | undefined = $state()
  let canvasEl: HTMLCanvasElement | undefined
  let stream: MediaStream | undefined
  let scanError = $state('')
  let scanning = $state(false)
  let rafId = 0

  async function startScan() {
    scanError = ''
    if (!scannerSupported) return
    try {
      const camera = await navigator.mediaDevices.getUserMedia({ video: { facingMode: 'environment', frameRate: { max: MAX_CAMERA_FPS } } })
      if (!videoEl || tab !== 'scan' || !videoEl.isConnected) {
        camera.getTracks().forEach((track) => track.stop())
        return
      }
      stream = camera
      videoEl.srcObject = stream
      await videoEl.play()
      scanning = true
      if (hasBarcodeDetector) {
        const detector = new (window as any).BarcodeDetector({ formats: ['qr_code'] })
        const tick = async () => {
          if (!scanning || !videoEl) return
          try {
            const codes = await detector.detect(videoEl)
            if (codes.length > 0) {
              handleScanned(codes[0].rawValue)
              return
            }
          } catch {
            // transient decode errors are normal mid-scan, keep trying
          }
          rafId = requestAnimationFrame(() => void tick())
        }
        void tick()
      } else {
        if (!canvasEl) canvasEl = document.createElement('canvas')
        const ctx = canvasEl.getContext('2d', { willReadFrequently: true })
        const tick = () => {
          if (!scanning || !videoEl || !canvasEl || !ctx) return
          if (videoEl.videoWidth > 0) {
            canvasEl.width = videoEl.videoWidth
            canvasEl.height = videoEl.videoHeight
            ctx.drawImage(videoEl, 0, 0, canvasEl.width, canvasEl.height)
            const frame = ctx.getImageData(0, 0, canvasEl.width, canvasEl.height)
            const code = jsQR(frame.data, frame.width, frame.height)
            if (code) {
              handleScanned(code.data)
              return
            }
          }
          rafId = requestAnimationFrame(tick)
        }
        tick()
      }
    } catch {
      scanError = 'Не удалось получить доступ к камере'
    }
  }

  function stopScan() {
    scanning = false
    cancelAnimationFrame(rafId)
    stream?.getTracks().forEach((t) => t.stop())
    stream = undefined
  }

  async function handleScanned(raw: string) {
    stopScan()
    const uname = parseShareLink(raw)
    if (!uname) {
      scanError = 'Не удалось распознать ссылку контакта'
      return
    }
    await addByUsername(uname)
  }

  let manualInput = $state('')
  let manualError = $state('')
  let manualBusy = $state(false)

  async function addByUsername(uname: string) {
    if (uname === authStore.user?.username) {
      manualError = 'Это ваш собственный код'
      return
    }
    manualBusy = true
    manualError = ''
    try {
      await chatStore.addContact(uname)
      toastStore.show({ title: 'Контакт добавлен', body: uname })
      onClose()
      router.navigate(`#/chat/${uname}`)
    } catch {
      manualError = 'Пользователь не найден'
    } finally {
      manualBusy = false
    }
  }

  function submitManual(e: Event) {
    e.preventDefault()
    const uname = parseShareLink(manualInput)
    if (!uname) {
      manualError = 'Введите логин или ссылку'
      return
    }
    void addByUsername(uname)
  }

  function selectTab(next: 'show' | 'scan') {
    if (tab === 'scan' && next !== 'scan') stopScan()
    tab = next
  }

  onDestroy(stopScan)
</script>

  <div class="card stack qr-modal">
    <div class="row">
      <h2>QR-код контакта</h2>
      <button class="icon-btn ghost" onclick={onClose} aria-label="Закрыть" data-initial-focus>
        <Icon name="x" size={16} />
      </button>
    </div>
    <div class="row qr-tabs">
      <button type="button" class:active={tab === 'show'} onclick={() => selectTab('show')}>Мой код</button>
      <button type="button" class:active={tab === 'scan'} onclick={() => selectTab('scan')}>Сканировать</button>
    </div>

    {#if tab === 'show'}
      <div class="qr-show">
        {#if qrDataUrl}
          <img src={qrDataUrl} alt="QR-код профиля" width="240" height="240" />
        {/if}
        <p class="hint">Покажите этот код собеседнику, чтобы он мог быстро добавить вас в контакты.</p>
      </div>
    {:else}
      <div class="qr-scan">
        {#if scannerSupported}
          {#if !scanning}
            <button class="primary" type="button" onclick={startScan}>Включить камеру</button>
          {/if}
          <!-- svelte-ignore a11y_media_has_caption -->
          <video bind:this={videoEl} class="qr-video" class:hidden={!scanning} muted playsinline></video>
          {#if scanError}<p class="error">{scanError}</p>{/if}
        {:else}
          <p class="hint">Сканирование камерой не поддерживается в этом браузере -- вставьте ссылку или логин вручную.</p>
        {/if}
        <form class="stack" onsubmit={submitManual}>
          <div class="field">
            <label for="qr-manual">Ссылка или логин</label>
            <input id="qr-manual" type="text" bind:value={manualInput} placeholder="https://… или username" />
          </div>
          {#if manualError}<p class="error">{manualError}</p>{/if}
          <button class="primary" type="submit" disabled={manualBusy}>Добавить</button>
        </form>
      </div>
    {/if}
  </div>
<style>
  .qr-modal {
    width: 100%;
    border: 0;
    box-shadow: none;
  }
  .qr-tabs {
    gap: var(--space-2);
  }
  .qr-tabs button {
    flex: 1;
  }
  .qr-tabs button.active {
    background: var(--surface-3);
    border-color: var(--accent);
  }
  .qr-show {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-3);
  }
  .qr-show img {
    border-radius: var(--radius-md);
    background: white;
    padding: var(--space-2);
  }
  .qr-scan {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
  }
  .qr-video {
    width: 100%;
    border-radius: var(--radius-md);
    background: black;
  }
  .qr-video.hidden {
    display: none;
  }
</style>
