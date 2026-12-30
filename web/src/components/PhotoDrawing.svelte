<script lang="ts">
  import Icon from './Icon.svelte'

  let { url, name, rotation, mirrored, onSend, onClose }: {
    url: string
    name: string
    rotation: number
    mirrored: boolean
    onSend: (file: File) => Promise<void>
    onClose: () => void
  } = $props()

  type Point = { x: number; y: number }
  type Stroke = { points: Point[]; color: string; width: number; erasing: boolean }
  let tools = $state<HTMLElement>()
  let photo = $state<HTMLImageElement>()
  let marks = $state<HTMLCanvasElement>()
  let stageWidth = $state(0)
  let stageHeight = $state(0)
  let originalWidth = $state(0)
  let originalHeight = $state(0)
  let color = $state('#ff544d')
  let brushWidth = $state(5)
  let erase = $state(false)
  let history = $state<Stroke[]>([])
  let current: Stroke | undefined
  let pointer: number | undefined
  let sending = $state(false)
  let error = $state('')
  const palette = ['#ffffff', '#151515', '#ff544d', '#ffca45', '#46d799', '#5c9dff']
  const sideways = $derived(rotation % 180 !== 0)
  const fitWidth = $derived(sideways ? originalHeight : originalWidth)
  const fitHeight = $derived(sideways ? originalWidth : originalHeight)
  const scale = $derived(Math.min(stageWidth / (fitWidth || 1), stageHeight / (fitHeight || 1)))
  const width = $derived(fitWidth * scale)
  const height = $derived(fitHeight * scale)

  $effect(() => {
    tools?.querySelector('button')?.focus()
  })

  function loadPhoto() {
    originalWidth = photo?.naturalWidth ?? 0
    originalHeight = photo?.naturalHeight ?? 0
  }

  function drawStroke(ctx: CanvasRenderingContext2D, stroke: Stroke, from: Point, to: Point) {
    const { width, height } = ctx.canvas
    ctx.globalCompositeOperation = stroke.erasing ? 'destination-out' : 'source-over'
    ctx.strokeStyle = stroke.color
    ctx.fillStyle = stroke.color
    ctx.lineWidth = stroke.width * Math.min(width, height)
    ctx.lineCap = 'round'
    ctx.lineJoin = 'round'
    ctx.beginPath()
    if (from === to) {
      ctx.arc(from.x * width, from.y * height, ctx.lineWidth / 2, 0, 2 * Math.PI)
      ctx.fill()
    } else {
      ctx.moveTo(from.x * width, from.y * height)
      ctx.lineTo(to.x * width, to.y * height)
      ctx.stroke()
    }
  }

  function paint(ctx: CanvasRenderingContext2D, strokes: Stroke[]) {
    ctx.clearRect(0, 0, ctx.canvas.width, ctx.canvas.height)
    for (const stroke of strokes) {
      drawStroke(ctx, stroke, stroke.points[0], stroke.points[0])
      for (let index = 1; index < stroke.points.length; index++) {
        drawStroke(ctx, stroke, stroke.points[index - 1], stroke.points[index])
      }
    }
  }

  $effect(() => {
    const ctx = marks?.getContext('2d')
    if (ctx && width && height) {
      const pixels = Math.min(window.devicePixelRatio || 1, 2)
      ctx.canvas.width = Math.round(width * pixels)
      ctx.canvas.height = Math.round(height * pixels)
      paint(ctx, history)
    }
  })

  function point(event: PointerEvent): Point {
    const rect = marks!.getBoundingClientRect()
    return { x: (event.clientX - rect.left) / rect.width, y: (event.clientY - rect.top) / rect.height }
  }

  function start(event: PointerEvent) {
    if (sending || !marks || !width || !height || event.button !== 0 || pointer != null) return
    const ctx = marks.getContext('2d')
    if (!ctx) return
    const first = point(event)
    pointer = event.pointerId
    marks.setPointerCapture(pointer)
    current = { points: [first], color, width: brushWidth / Math.min(width, height), erasing: erase }
    drawStroke(ctx, current, first, first)
  }

  function move(event: PointerEvent) {
    if (event.pointerId !== pointer || !current) return
    const ctx = marks?.getContext('2d')
    if (!ctx) return
    const next = point(event)
    drawStroke(ctx, current, current.points.at(-1)!, next)
    current.points.push(next)
  }

  function finish(event: PointerEvent) {
    if (event.pointerId !== pointer || !current) return
    history = [...history, current]
    pointer = undefined
    current = undefined
  }

  async function send() {
    if (sending || !photo || !fitWidth || !fitHeight || !history.some(stroke => !stroke.erasing)) return
    sending = true
    error = ''
    try {
      const output = document.createElement('canvas')
      const drawing = document.createElement('canvas')
      const ratio = Math.min(1, 4096 / Math.max(fitWidth, fitHeight))
      output.width = drawing.width = Math.max(1, Math.round(fitWidth * ratio))
      output.height = drawing.height = Math.max(1, Math.round(fitHeight * ratio))
      const ctx = output.getContext('2d')
      const layer = drawing.getContext('2d')
      if (!ctx || !layer) throw new Error('Не удалось создать фото')
      ctx.save()
      ctx.translate(output.width / 2, output.height / 2)
      ctx.scale(mirrored ? -1 : 1, 1)
      ctx.rotate(rotation * Math.PI / 180)
      const w = sideways ? output.height : output.width
      const h = sideways ? output.width : output.height
      ctx.drawImage(photo, -w / 2, -h / 2, w, h)
      ctx.restore()
      paint(layer, history)
      ctx.drawImage(drawing, 0, 0)
      const blob = await new Promise<Blob | null>((resolve) => output.toBlob(resolve, 'image/png'))
      if (!blob) throw new Error('Не удалось сохранить фото')
      await onSend(new File([blob], name.replace(/\.\w+$/, '') + '-drawing.png', { type: blob.type }))
    } catch (err) {
      error = err instanceof Error ? err.message : 'Не удалось отправить фото'
    } finally {
      sending = false
    }
  }

  function keydown(event: KeyboardEvent) {
    if (event.key === 'Escape' && !sending) onClose()
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'z') {
      event.preventDefault()
      if (!sending) history = history.slice(0, -1)
    }
  }
</script>

<svelte:window onkeydown={keydown} />

<div class="drawing-editor" role="dialog" aria-modal="true" aria-labelledby="drawing-title">
  <header bind:this={tools}>
    <button class="icon-btn ghost" type="button" onclick={onClose} disabled={sending} aria-label="Назад">
      <Icon name="arrow-left" size={18} />
    </button>
    <h2 id="drawing-title">Рисунок на фото</h2>
    <button class="primary" type="button" onclick={send} disabled={sending || !history.some(stroke => !stroke.erasing)}>
      {sending ? 'Отправка…' : 'Отправить фото'}
    </button>
  </header>
  <div class="drawing-stage" bind:clientWidth={stageWidth} bind:clientHeight={stageHeight}>
    <img bind:this={photo} src={url} alt="" style:width={originalWidth * scale + 'px'}
      style:height={originalHeight * scale + 'px'} style:transform={`scaleX(${mirrored ? -1 : 1}) rotate(${rotation}deg)`}
      onload={loadPhoto} onerror={() => (error = 'Не удалось открыть фото')} />
    <canvas bind:this={marks} style:width={width + 'px'} style:height={height + 'px'}
      aria-label="Область рисования" onpointerdown={start} onpointermove={move}
      onpointerup={finish} onpointercancel={finish} onlostpointercapture={finish}></canvas>
  </div>
  {#if error}<p role="alert">{error}</p>{/if}
  <div class="drawing-controls">
    <div class="drawing-tools">
      <button class="ghost" type="button" aria-pressed={!erase} onclick={() => (erase = false)}>Кисть</button>
      <button class="ghost" type="button" aria-pressed={erase} onclick={() => (erase = true)}>Ластик</button>
      <button class="ghost" type="button" onclick={() => (history = history.slice(0, -1))}
        disabled={sending || !history.length} aria-label="Отменить штрих">
        <Icon name="rotate" size={18} />
      </button>
    </div>
    <div class="drawing-colors">
      {#each palette as swatch (swatch)}
        <button type="button" class="drawing-color" style:--swatch={swatch}
          aria-label={swatch} aria-pressed={!erase && color === swatch}
          onclick={() => { color = swatch; erase = false }}></button>
      {/each}
    </div>
    <label class="drawing-size">
      <span>Толщина</span> <input type="range" min="2" max="30" bind:value={brushWidth} />
    </label>
  </div>
</div>

<style>
  .drawing-editor {
    display: grid;
    grid-template-rows: auto minmax(0, 1fr) auto auto;
    position: fixed;
    inset: 0;
    z-index: 210;
    background: #131419;
    color: #f3f4f7;
  }
  header, .drawing-controls {
    display: flex;
    align-items: center;
    gap: 0.6rem;
    padding: 0.65rem max(0.75rem, env(safe-area-inset-right)) 0.65rem max(0.75rem, env(safe-area-inset-left));
    background: #1d1f27;
  }
  header { padding-top: max(0.65rem, env(safe-area-inset-top)); }
  header h2 { margin: 0; flex: 1; font-size: 1rem; }
  .drawing-stage {
    min-height: 0;
    margin: 0.5rem;
    position: relative;
    overflow: hidden;
  }
  .drawing-stage img, canvas {
    position: absolute;
    top: 50%;
    left: 50%;
    translate: -50% -50%;
    display: block;
    max-width: none;
  }
  img { pointer-events: none; }
  canvas { touch-action: none; cursor: crosshair; }
  .drawing-controls { grid-row: 4; justify-content: center; flex-wrap: wrap; padding-bottom: max(0.65rem, env(safe-area-inset-bottom)); }
  .drawing-tools, .drawing-colors { display: flex; align-items: center; gap: 0.3rem; }
  .drawing-tools button[aria-pressed="true"] { background: #3a4052; }
  .drawing-color { width: 1.7rem; height: 1.7rem; padding: 0; border-radius: 50%; background: var(--swatch); }
  .drawing-color[aria-pressed="true"] { outline: 2px solid white; outline-offset: 1px; }
  .drawing-size { display: flex; gap: 0.4rem; align-items: center; font-size: 0.82rem; }
  .drawing-size input { width: 6rem; }
  p { margin: 0; color: #ffaaa5; padding: 0.4rem 0.75rem; }
</style>
