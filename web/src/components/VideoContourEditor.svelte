<script lang="ts">
  import Icon, { type IconName } from './Icon.svelte'
  import {
    CONTOUR_SIZE, MAX_CONTOUR_POINTS, closeContourGap, closedContour, edgeDistance, edgesForPath,
    eraseContourSegment, pointDistance, shapeEdges, splitContourEdges,
    type ContourEdge, type ContourPoint, type ContourShape,
  } from '../lib/media/videoContour'

  let { onRecord, onClose }: { onRecord: (contour: ContourPoint[]) => void; onClose: () => void } = $props()

  type Tool = 'draw' | ContourShape | 'eraser' | 'cut'
  const tools: { id: Tool; label: string; icon: IconName }[] = [
    { id: 'draw', label: 'Рисовать', icon: 'pencil' },
    { id: 'circle', label: 'Круг', icon: 'shape-circle' },
    { id: 'rectangle', label: 'Прямоугольник', icon: 'shape-rectangle' },
    { id: 'triangle', label: 'Треугольник', icon: 'shape-triangle' },
    { id: 'eraser', label: 'Ластик', icon: 'eraser' },
    { id: 'cut', label: 'Удалить участок', icon: 'scissors' },
  ]
  let tool = $state<Tool>('draw')
  let edges = $state<ContourEdge[]>([])
  let history = $state<ContourEdge[][]>([])
  let sketch = $state<ContourPoint[]>([])
  let erasing = $state(false)
  let warning = $state('')
  let board = $state<SVGSVGElement>()
  let gesture: { pointer: number; tool: Tool; before: ContourEdge[]; last: ContourPoint } | undefined

  const outline = $derived(closedContour(edges))
  const preview = $derived.by(() => {
    if (sketch.length < 2 || tool === 'draw' || tool === 'eraser' || tool === 'cut') return []
    return shapeEdges(tool, sketch[0], sketch[1])
  })

  function linePath(segments: ContourEdge[]) {
    return segments.map(([[x, y], [endX, endY]]) => `M${x},${y}L${endX},${endY}`).join('')
  }

  function toPoint(event: PointerEvent): ContourPoint {
    const box = board!.getBoundingClientRect()
    const clamp = (value: number) => Math.min(CONTOUR_SIZE, Math.max(0, value))
    return [clamp((event.clientX - box.left) * CONTOUR_SIZE / box.width),
      clamp((event.clientY - box.top) * CONTOUR_SIZE / box.height)]
  }

  function change(next: ContourEdge[], before = edges) {
    if (next === before) return
    if (next.length > MAX_CONTOUR_POINTS) {
      warning = 'Контур слишком сложный. Удалите лишние линии.'
      return
    }
    history = [...history.slice(-31), before]
    edges = next
    warning = ''
  }

  function closeGap() {
    const closed = closeContourGap(edges)
    if (closed) change(closed)
    else warning = 'Не удалось замкнуть контур. Оставьте два конца одной фигуры.'
  }

  function undo() {
    if (!history.length || gesture) return
    edges = history.at(-1)!
    history = history.slice(0, -1)
    warning = ''
  }

  function snap(point: ContourPoint, others: ContourPoint[]): ContourPoint {
    let closest = point
    let range = 10
    for (const candidate of others) {
      const distance = pointDistance(point, candidate)
      if (distance >= range) continue
      closest = candidate
      range = distance
    }
    return closest
  }

  function erase(from: ContourPoint, to: ContourPoint) {
    const distance = pointDistance(from, to)
    const count = Math.max(1, Math.ceil(distance / 5))
    let remaining = edges
    for (let index = 0; index <= count; index++) {
      const point: ContourPoint = [from[0] + (to[0] - from[0]) * index / count,
        from[1] + (to[1] - from[1]) * index / count]
      remaining = remaining.filter(edge => edgeDistance(edge, point) > 7)
    }
    if (remaining.length !== edges.length) edges = remaining
  }

  function down(event: PointerEvent) {
    if (!board || event.button !== 0 || gesture) return
    const point = toPoint(event)
    if (tool === 'cut') {
      change(eraseContourSegment(edges, point, 12))
      return
    }
    gesture = { pointer: event.pointerId, tool, before: edges, last: point }
    board.setPointerCapture(event.pointerId)
    if (tool === 'eraser') {
      erasing = true
      erase(point, point)
    } else if (tool === 'draw') {
      sketch = [snap(point, edges.flat())]
    } else {
      sketch = [point, point]
    }
  }

  function move(event: PointerEvent) {
    if (!gesture || event.pointerId !== gesture.pointer) return
    const point = toPoint(event)
    if (gesture.tool === 'eraser') {
      erase(gesture.last, point)
      gesture.last = point
    } else if (gesture.tool === 'draw') {
      if (pointDistance(sketch.at(-1)!, point) >= 3 && sketch.length < MAX_CONTOUR_POINTS) sketch = [...sketch, point]
    } else {
      sketch = [sketch[0], point]
    }
  }

  function up(event: PointerEvent, canceled = false) {
    if (!gesture || event.pointerId !== gesture.pointer) return
    const current = gesture
    gesture = undefined
    const initial = current.before
    const points = sketch
    sketch = []
    erasing = false
    if (canceled) {
      edges = initial
      return
    }
    if (current.tool === 'eraser') {
      change(edges, initial)
      return
    }
    if (current.tool === 'cut') return
    const end = toPoint(event)
    const added = current.tool === 'draw'
      ? edgesForPath([...points, snap(end, [points[0], ...edges.flat()])])
      : shapeEdges(current.tool, points[0], end)
    if (added.length) change(splitContourEdges([...edges, ...added]))
  }

  function keydown(event: KeyboardEvent) {
    if (event.key === 'Escape') onClose()
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'z') {
      event.preventDefault()
      undo()
    }
  }
</script>

<svelte:window onkeydown={keydown} />

<div class="modal-overlay">
  <div class="card contour-editor" role="dialog" aria-modal="true" aria-labelledby="contour-title">
    <header class="row">
      <h2 id="contour-title">Форма видеосообщения</h2>
      <button class="ghost icon-btn" type="button" onclick={onClose} aria-label="Закрыть">
        <Icon name="x" size={18} />
      </button>
    </header>
    <svg bind:this={board} class="contour-board" class:eraser={tool === 'eraser' || tool === 'cut'}
      viewBox="0 0 300 300" role="img" aria-label="Поле контура"
      onpointerdown={down} onpointermove={move} onpointerup={up}
      onpointercancel={event => up(event, true)} onlostpointercapture={event => up(event, true)}>
      {#if outline && !sketch.length && !erasing}
        <polygon class="contour-fill" points={outline.map(([x, y]) => `${x * CONTOUR_SIZE},${y * CONTOUR_SIZE}`).join(' ')} />
      {/if}
      <path class="contour-edges" d={linePath(edges)} />
      {#if tool === 'draw' && sketch.length}
        <polyline class="contour-sketch" points={sketch.map(point => point.join(',')).join(' ')} />
      {:else}
        <path class="contour-sketch" d={linePath(preview)} />
      {/if}
    </svg>
    <div class="contour-tools" role="group" aria-label="Инструменты">
      {#each tools as item (item.id)}
        <button class="icon-btn ghost" type="button" aria-pressed={tool === item.id} aria-label={item.label} title={item.label}
          onclick={() => (tool = item.id)}><Icon name={item.icon} size={20} /></button>
      {/each}
    </div>
    <p class="hint" role="status">{warning || (
      outline ? 'Контур замкнут. Можно записывать.'
        : tool === 'cut' ? 'Нажмите на линию между пересечениями, чтобы удалить участок.'
        : 'Для записи оставьте одну замкнутую область. Свободные концы будут отброшены.'
    )}</p>
    <footer class="row">
      <button class="ghost icon-btn" type="button" disabled={!history.length} onclick={undo} aria-label="Отменить" title="Отменить">
        <Icon name="rotate" size={18} />
      </button>
      <button class="ghost icon-btn" type="button" disabled={!edges.length} onclick={() => change([])} aria-label="Очистить" title="Очистить">
        <Icon name="trash" size={18} />
      </button>
      <button class="ghost icon-btn" type="button" disabled={!!outline || !edges.length || erasing || sketch.length > 0}
        onclick={closeGap} aria-label="Замкнуть контур" title="Замкнуть контур">
        <Icon name="link" size={18} />
      </button>
      <button type="button" class="primary" disabled={!outline || erasing || sketch.length > 0}
        onclick={() => { if (outline) onRecord(outline) }}>Записать</button>
    </footer>
  </div>
</div>

<style>
  .contour-editor {
    display: grid;
    gap: 0.65rem;
    width: min(440px, 94vw);
    max-height: calc(100dvh - 1rem);
    overflow-y: auto;
    padding: clamp(0.6rem, 3vw, 1.2rem);
  }
  h2 { margin: 0; font-size: 1.1rem; }
  .contour-board {
    width: min(100%, 300px, 43dvh);
    aspect-ratio: 1;
    justify-self: center;
    touch-action: none;
    cursor: crosshair;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface-2);
  }
  .contour-board.eraser { cursor: cell; }
  .contour-edges, .contour-sketch {
    stroke: var(--accent-bright);
    stroke-width: 2;
    stroke-linecap: round;
    stroke-linejoin: round;
    fill: none;
  }
  .contour-sketch { opacity: 0.65; }
  .contour-fill { fill: var(--accent-dim); }
  .contour-tools { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 0.25rem; }
  .contour-tools button { width: 100%; min-width: 0; min-height: 44px; padding: 0; }
  .contour-tools button[aria-pressed="true"] { background: var(--accent-dim); border-color: var(--accent); }
  p { margin: 0; min-height: 3em; }
</style>
