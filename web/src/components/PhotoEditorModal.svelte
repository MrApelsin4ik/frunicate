<script lang="ts">
  import Icon from './Icon.svelte'

  let { file, onSave, onClose }: { file: File; onSave: (file: File) => void; onClose: () => void } = $props()

  let imgEl: HTMLImageElement | undefined = $state()
  let imgSrc = $state('')
  let rotation = $state(0) // degrees, 0/90/180/270
  let naturalWidth = $state(0)
  let naturalHeight = $state(0)
  let previewCanvas: HTMLCanvasElement | undefined = $state()
  let brightness = $state(100)
  let contrast = $state(100)
  let saturation = $state(100)
  let hue = $state(0)
  let sharpness = $state(0)
  let saving = $state(false)
  let error = $state('')
  const adjustment = $derived(`brightness(${brightness}%) contrast(${contrast}%) saturate(${saturation}%) hue-rotate(${hue}deg)`)
  const sideways = $derived(rotation % 180 !== 0)
  const rotatedWidth = $derived(sideways ? naturalHeight : naturalWidth)
  const rotatedHeight = $derived(sideways ? naturalWidth : naturalHeight)
  const ratio = $derived(rotatedWidth > 0 ? rotatedWidth / rotatedHeight : 4 / 3)

  // Crop rect in *displayed* (post-rotation, on-screen) percentages [0..1]
  // of the preview box -- resolution-independent, converted to actual
  // pixels only at apply time.
  let crop = $state({ x: 0, y: 0, w: 1, h: 1 })
  let dragMode: 'move' | 'nw' | 'ne' | 'sw' | 'se' | undefined
  let dragStart = { x: 0, y: 0, crop: { x: 0, y: 0, w: 0, h: 0 } }
  let previewEl: HTMLDivElement | undefined = $state()

  $effect(() => {
    const url = URL.createObjectURL(file)
    imgSrc = url
    return () => URL.revokeObjectURL(url)
  })

  $effect(() => {
    if (!previewCanvas || !imgEl || !naturalWidth || !naturalHeight) return
    const scale = Math.min(1, 640 / Math.max(rotatedWidth, rotatedHeight))
    previewCanvas.width = Math.max(1, Math.round(rotatedWidth * scale))
    previewCanvas.height = Math.max(1, Math.round(rotatedHeight * scale))
    try {
      draw(previewCanvas, imgEl, { x: 0, y: 0, w: 1, h: 1 })
    } catch (err) {
      error = err instanceof Error ? err.message : 'Не удалось подготовить изображение'
    }
  })

  function onImgLoad() {
    if (!imgEl) return
    naturalWidth = imgEl.naturalWidth
    naturalHeight = imgEl.naturalHeight
  }

  function rotateLeft() {
    rotation = (rotation + 270) % 360
    crop = { x: 0, y: 0, w: 1, h: 1 }
  }
  function rotateRight() {
    rotation = (rotation + 90) % 360
    crop = { x: 0, y: 0, w: 1, h: 1 }
  }

  function onDragStart(e: PointerEvent, mode: typeof dragMode) {
    e.preventDefault()
    e.stopPropagation()
    dragMode = mode
    dragStart = { x: e.clientX, y: e.clientY, crop: { ...crop } }
    ;(e.target as HTMLElement).setPointerCapture(e.pointerId)
  }

  function onDragMove(e: PointerEvent) {
    if (!dragMode || !previewEl) return
    const rect = previewEl.getBoundingClientRect()
    const dx = (e.clientX - dragStart.x) / rect.width
    const dy = (e.clientY - dragStart.y) / rect.height
    const c = dragStart.crop
    let next = { ...c }
    if (dragMode === 'move') {
      next.x = Math.min(1 - c.w, Math.max(0, c.x + dx))
      next.y = Math.min(1 - c.h, Math.max(0, c.y + dy))
    } else {
      if (dragMode.includes('w')) {
        const newX = Math.min(c.x + c.w - 0.05, Math.max(0, c.x + dx))
        next.w = c.w + (c.x - newX)
        next.x = newX
      }
      if (dragMode.includes('e')) {
        next.w = Math.min(1 - c.x, Math.max(0.05, c.w + dx))
      }
      if (dragMode.includes('n')) {
        const newY = Math.min(c.y + c.h - 0.05, Math.max(0, c.y + dy))
        next.h = c.h + (c.y - newY)
        next.y = newY
      }
      if (dragMode.includes('s')) {
        next.h = Math.min(1 - c.y, Math.max(0.05, c.h + dy))
      }
    }
    crop = next
  }

  function onDragEnd() {
    dragMode = undefined
  }

  function draw(canvas: HTMLCanvasElement, image: HTMLImageElement, area: typeof crop) {
    const ctx = canvas.getContext('2d', { willReadFrequently: true })
    if (!ctx) throw new Error('Не удалось открыть редактор изображения')
    if (!('filter' in ctx) && (brightness !== 100 || contrast !== 100 || saturation !== 100 || hue !== 0)) {
      throw new Error('Этот браузер не поддерживает экспорт цветокоррекции')
    }
    ctx.clearRect(0, 0, canvas.width, canvas.height)
    const width = canvas.width / area.w
    const height = canvas.height / area.h
    ctx.save()
    ctx.translate(width * (0.5 - area.x), height * (0.5 - area.y))
    ctx.rotate(rotation * Math.PI / 180)
    const imageWidth = sideways ? height : width
    const imageHeight = sideways ? width : height
    ctx.filter = adjustment
    ctx.drawImage(image, -imageWidth / 2, -imageHeight / 2, imageWidth, imageHeight)
    ctx.restore()

    if (sharpness === 0) return
    const pixels = ctx.getImageData(0, 0, canvas.width, canvas.height)
    const source = pixels.data.slice()
    const stride = canvas.width * 4
    const amount = sharpness / 100
    for (let y = 1; y < canvas.height - 1; y += 1) {
      for (let x = 1; x < canvas.width - 1; x += 1) {
        const pixel = y * stride + x * 4
        for (let channel = pixel; channel < pixel + 3; channel += 1) {
          pixels.data[channel] = source[channel] + amount * (
            4 * source[channel] - source[channel - 4] - source[channel + 4] -
            source[channel - stride] - source[channel + stride]
          )
        }
      }
    }
    ctx.putImageData(pixels, 0, 0)
  }

  function resetAdjustments() {
    brightness = 100
    contrast = 100
    saturation = 100
    hue = 0
    sharpness = 0
  }

  async function apply() {
    if (!imgEl || !naturalWidth || saving) return
    saving = true
    error = ''
    try {
      const canvas = document.createElement('canvas')
      canvas.width = Math.max(1, Math.round(crop.w * rotatedWidth))
      canvas.height = Math.max(1, Math.round(crop.h * rotatedHeight))
      draw(canvas, imgEl, crop)
      const mime = file.type === 'image/jpeg' ? 'image/jpeg' : 'image/png'
      const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, mime, 0.92))
      if (!blob) throw new Error('Не удалось сохранить изображение')
      const ext = mime === 'image/jpeg' ? 'jpg' : 'png'
      onSave(new File([blob], file.name.replace(/\.\w+$/, '') + '-edited.' + ext, { type: mime }))
      onClose()
    } catch (err) {
      error = err instanceof Error ? err.message : 'Не удалось сохранить изображение'
    } finally {
      saving = false
    }
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && onClose()} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget) onClose() }}>
  <div class="photo-editor" role="dialog" aria-modal="true" aria-labelledby="photo-editor-title">
    <div class="row photo-editor-header">
      <h2 id="photo-editor-title">Редактировать фото</h2>
      <button type="button" class="icon-btn ghost" onclick={onClose} aria-label="Закрыть">
        <Icon name="x" size={18} />
      </button>
    </div>
    <img bind:this={imgEl} src={imgSrc} alt="" hidden onload={onImgLoad}
      onerror={() => (error = 'Не удалось открыть изображение')} />
    <div
      class="photo-editor-preview"
      style="--preview-ratio: {ratio}"

      bind:this={previewEl}
      onpointermove={onDragMove}
      onpointerup={onDragEnd}
      onpointercancel={onDragEnd}
    >
      <canvas bind:this={previewCanvas} aria-label="Предпросмотр фото"></canvas>
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div
        class="photo-editor-crop"
        style="left: {crop.x * 100}%; top: {crop.y * 100}%; width: {crop.w * 100}%; height: {crop.h * 100}%"
        onpointerdown={(e) => onDragStart(e, 'move')}
      >
        <span class="photo-editor-handle nw" onpointerdown={(e) => onDragStart(e, 'nw')}></span>
        <span class="photo-editor-handle ne" onpointerdown={(e) => onDragStart(e, 'ne')}></span>
        <span class="photo-editor-handle sw" onpointerdown={(e) => onDragStart(e, 'sw')}></span>
        <span class="photo-editor-handle se" onpointerdown={(e) => onDragStart(e, 'se')}></span>
      </div>
    </div>
    <div class="photo-adjustments">
      <label>Яркость <input type="range" min="25" max="200" bind:value={brightness} /></label>
      <label>Контраст <input type="range" min="25" max="200" bind:value={contrast} /></label>
      <label>Насыщенность <input type="range" min="0" max="200" bind:value={saturation} /></label>
      <label>Оттенок <input type="range" min="-180" max="180" bind:value={hue} /></label>
      <label>Резкость <input type="range" min="0" max="100" bind:value={sharpness} /></label>
      <button type="button" class="ghost" onclick={resetAdjustments}>Сбросить цвет и резкость</button>
    </div>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="row photo-editor-controls">
      <button type="button" class="icon-btn ghost" onclick={rotateLeft} aria-label="Повернуть влево" title="Повернуть влево">
        <Icon name="arrow-left" size={16} />
      </button>
      <button type="button" class="icon-btn ghost flip-x" onclick={rotateRight} aria-label="Повернуть вправо" title="Повернуть вправо">
        <Icon name="arrow-left" size={16} />
      </button>
      <span class="photo-editor-spacer"></span>
      <button type="button" onclick={onClose}>Отмена</button>
      <button type="button" class="primary" onclick={apply} disabled={saving || !naturalWidth}>Применить</button>
    </div>
  </div>
</div>

<style>
  .photo-editor {
    width: min(560px, 94vw);
    background: var(--surface);
    border-radius: var(--radius-lg);
    display: flex;
    flex-direction: column;
    max-height: 94dvh;
    overflow: auto;
  }
  .photo-editor-header {
    padding: 0.6rem 0.9rem;
    background: var(--surface-2);
  }
  .photo-editor-preview {
    position: relative;
    width: min(100%, calc(min(38dvh, 360px) * var(--preview-ratio)));
    aspect-ratio: var(--preview-ratio);
    flex: none;
    align-self: center;
    background: black;
    overflow: hidden;
    touch-action: none;
  }
  .photo-editor-preview canvas {
    display: block;
    width: 100%;
    height: 100%;
  }
  .photo-adjustments {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 0.45rem 0.75rem;
    padding: 0.75rem;
  }
  .photo-adjustments label {
    display: grid;
    gap: 0.2rem;
  }
  .photo-adjustments input { width: 100%; }
  .photo-editor .error { padding-inline: 0.75rem; }
  .photo-editor-crop {
    position: absolute;
    border: 2px solid var(--accent-bright);
    box-shadow: 0 0 0 999px rgba(0, 0, 0, 0.5);
    cursor: move;
  }
  .photo-editor-handle {
    position: absolute;
    width: 14px;
    height: 14px;
    background: var(--accent-bright);
    border-radius: 50%;
    border: 2px solid white;
  }
  .photo-editor-handle.nw {
    top: -7px;
    left: -7px;
    cursor: nwse-resize;
  }
  .photo-editor-handle.ne {
    top: -7px;
    right: -7px;
    cursor: nesw-resize;
  }
  .photo-editor-handle.sw {
    bottom: -7px;
    left: -7px;
    cursor: nesw-resize;
  }
  .photo-editor-handle.se {
    bottom: -7px;
    right: -7px;
    cursor: nwse-resize;
  }
  .photo-editor-controls {
    padding: 0.75rem;
    align-items: center;
  }
  .photo-editor-spacer {
    flex: 1;
  }
  .flip-x {
    transform: scaleX(-1);
  }
</style>
