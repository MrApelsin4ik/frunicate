<script lang="ts">
  // X: hand-rolled slippy-map tile grid, no mapping library -- matches the
  // rest of this codebase (own router, own everything) and keeps a 30px
  // message-bubble thumbnail from pulling in a full map library. Tiles come
  // from our own /api/map/tile proxy (see server/internal/maptiles), never
  // straight from openstreetmap.org -- see that package's doc comment for
  // why. Math is the standard "slippy map tilenames" projection (Web
  // Mercator): https://en.wikipedia.org/wiki/Tiled_web_map
  import Icon from './Icon.svelte'

  import type { DeviceKind } from '../lib/api/client'

  export type MapLocationMarker = { id: string; lat: number; lng: number; name: string; icon?: string; deviceKind?: DeviceKind; latest?: boolean }

  let {
    lat,
    lng,
    zoom = 15,
    interactive = false,
    fixedCenterPin = false,
    markers = [],
    onCenterChange,
  }: {
    lat: number
    lng: number
    zoom?: number
    interactive?: boolean
    // Telegram-style "drop a pin" picker mode: the pin stays glued to the
    // viewport's visual centre instead of following the (lat, lng) anchor,
    // so panning the map is how the user chooses a point. Off by default --
    // the existing viewer use (LocationViewModal) wants the marker to stay
    // on the message's actual coordinate while the user looks around it.
    fixedCenterPin?: boolean
    markers?: MapLocationMarker[]
    // Fired whenever the geographic point under the viewport centre changes
    // (drag, zoom, or a new lat/lng prop resetting the pan). Optional so
    // both existing call sites (which don't pass it) are unaffected.
    onCenterChange?: (lat: number, lng: number) => void
  } = $props()

  const TILE_SIZE = 256
  const MIN_ZOOM = 2
  const MAX_ZOOM = 19

  let containerEl: HTMLDivElement | undefined = $state()
  let width = $state(0)
  let height = $state(0)
  // undefined = "follow the zoom prop"; set once the user zooms manually so
  // a later prop change (e.g. re-render with the same zoom) doesn't stomp
  // it. Derived rather than `$state(zoom)` so it stays reactive to prop
  // changes instead of only capturing the initial value.
  let zoomOverride = $state<number | undefined>(undefined)
  let zoomState = $derived(zoomOverride ?? zoom)
  // Pan offset in world pixels away from the (lat, lng) anchor, set only by
  // dragging in interactive mode -- the anchor itself is never mutated, so
  // a live-location update (new lat/lng from the caller) can always find
  // its way back to dead centre.
  let panX = $state(0)
  let panY = $state(0)
  let dragging = $state(false)
  let activePointer: number | undefined
  let dragOrigin = { x: 0, y: 0 }
  let panOrigin = { x: 0, y: 0 }

  // A prop coordinate change -- either a live-location tick rewriting the
  // message in place, or the viewer opening on a different message -- means
  // "look here now", so any manual pan is discarded.
  $effect(() => {
    void lat
    void lng
    panX = 0
    panY = 0
  })

  function lonToWorldX(lon: number, z: number): number {
    return ((lon + 180) / 360) * TILE_SIZE * 2 ** z
  }

  function latToWorldY(latitude: number, z: number): number {
    const clamped = Math.max(-85.051128, Math.min(85.051128, latitude))
    const sin = Math.sin((clamped * Math.PI) / 180)
    const y = 0.5 - Math.log((1 + sin) / (1 - sin)) / (4 * Math.PI)
    return y * TILE_SIZE * 2 ** z
  }

  // Inverse of the two above -- world pixel coords back to lat/lng, used to
  // report the point currently under the viewport centre (see fixedCenterPin).
  function worldToLatLng(x: number, y: number, z: number): { lat: number; lng: number } {
    const worldSize = TILE_SIZE * 2 ** z
    const lngOut = (x / worldSize) * 360 - 180
    const latRad = Math.atan(Math.sinh(Math.PI * (1 - (2 * y) / worldSize)))
    return { lat: (latRad * 180) / Math.PI, lng: lngOut }
  }

  let n = $derived(2 ** zoomState)
  let anchorWorldX = $derived(lonToWorldX(lng, zoomState))
  let anchorWorldY = $derived(latToWorldY(lat, zoomState))
  let topLeftWorldX = $derived(anchorWorldX - width / 2 - panX)
  let topLeftWorldY = $derived(anchorWorldY - height / 2 - panY)

  let tiles = $derived.by(() => {
    if (!width || !height) return []
    const list: { key: string; left: number; top: number; x: number; y: number }[] = []
    const firstTx = Math.floor(topLeftWorldX / TILE_SIZE)
    const lastTx = Math.floor((topLeftWorldX + width) / TILE_SIZE)
    const firstTy = Math.max(0, Math.floor(topLeftWorldY / TILE_SIZE))
    const lastTy = Math.min(n - 1, Math.floor((topLeftWorldY + height) / TILE_SIZE))
    for (let ty = firstTy; ty <= lastTy; ty++) {
      for (let tx = firstTx; tx <= lastTx; tx++) {
        // Longitude wraps around the world; latitude (handled above) does not.
        const wrappedX = ((tx % n) + n) % n
        list.push({
          key: `${zoomState}/${wrappedX}/${ty}`,
          x: wrappedX,
          y: ty,
          left: tx * TILE_SIZE - topLeftWorldX,
          top: ty * TILE_SIZE - topLeftWorldY,
        })
      }
    }
    return list
  })

  let markerLeft = $derived(fixedCenterPin ? width / 2 : width / 2 + panX)
  let markerTop = $derived(fixedCenterPin ? height / 2 : height / 2 + panY)
  function markerX(point: number) {
    const worldSize = n * TILE_SIZE
    const raw = lonToWorldX(point, zoomState) - anchorWorldX
    const wrapped = raw - Math.round(raw / worldSize) * worldSize
    return width / 2 + panX + wrapped
  }

  function markerY(point: number) {
    return latToWorldY(point, zoomState) - topLeftWorldY
  }


  // The geo point at the viewport centre: anchor minus pan, since
  // topLeftWorld = anchorWorld - viewport/2 - pan, plus viewport/2 cancels
  // the viewport/2 term. Tracked regardless of fixedCenterPin -- cheap to
  // compute and harmless for callers that don't read it.
  let centerLatLng = $derived(worldToLatLng(anchorWorldX - panX, anchorWorldY - panY, zoomState))

  $effect(() => {
    onCenterChange?.(centerLatLng.lat, centerLatLng.lng)
  })

  function zoomBy(delta: number, x = 0, y = 0) {
    const current = zoomState
    const next = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, current + delta))
    if (next === current) return
    // Rescale the pixel pan so the same geographic point stays under it --
    // world pixel coordinates double with every zoom level.
    const scale = 2 ** (next - current)
    panX = x + (panX - x) * scale
    panY = y + (panY - y) * scale
    zoomOverride = next
  }

  $effect(() => {
    const el = containerEl
    if (!interactive || !el) return
    let lastZoom = -Infinity
    function onWheel(event: WheelEvent) {
      if (!event.deltaY || Math.abs(event.deltaX) > Math.abs(event.deltaY)) return
      event.preventDefault()
      const now = performance.now()
      if (now - lastZoom < 100) return
      lastZoom = now
      const rect = el!.getBoundingClientRect()
      zoomBy(-Math.sign(event.deltaY), event.clientX - rect.left - rect.width / 2, event.clientY - rect.top - rect.height / 2)
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  })

  function onPointerDown(e: PointerEvent) {
    if (!interactive || e.button !== 0 || activePointer != null || (e.target as Element).closest('button')) return
    activePointer = e.pointerId
    dragging = true
    dragOrigin = { x: e.clientX, y: e.clientY }
    panOrigin = { x: panX, y: panY }
    containerEl?.setPointerCapture(e.pointerId)
  }

  function onPointerMove(e: PointerEvent) {
    if (e.pointerId !== activePointer) return
    panX = panOrigin.x + (e.clientX - dragOrigin.x)
    panY = panOrigin.y + (e.clientY - dragOrigin.y)
  }

  function onPointerUp(e: PointerEvent) {
    if (e.pointerId !== activePointer) return
    activePointer = undefined
    dragging = false
  }
</script>

<div
  class="map-view"
  class:interactive
  class:dragging
  bind:this={containerEl}
  bind:clientWidth={width}
  bind:clientHeight={height}
  onpointerdown={onPointerDown}
  onpointermove={onPointerMove}
  onpointerup={onPointerUp}
  onpointercancel={onPointerUp}
  onlostpointercapture={onPointerUp}
  role={interactive ? 'group' : 'img'}
  aria-label="Карта с местоположением"
>
  <div class="map-tiles">
    {#each tiles as t (t.key)}
      <img
        class="map-tile"
        src={`/api/map/tile/${zoomState}/${t.x}/${t.y}`}
        style={`left:${t.left}px; top:${t.top}px;`}
        alt=""
        draggable="false"
        loading="lazy"
      />
    {/each}
  </div>
  {#if markers.length}
    {#each markers as marker (marker.id)}
      <div class="map-marker device-marker" class:latest={marker.latest}
        style:left={markerX(marker.lng) + 'px'} style:top={markerY(marker.lat) + 'px'}
        role="img" aria-label={marker.name + (marker.latest ? ' · последнее обновление' : '')}>
        {#if marker.icon?.startsWith('data:')}<img src={marker.icon} alt="" />
        {:else if marker.icon}{marker.icon}
        {:else if marker.deviceKind}<Icon name={marker.deviceKind} size={17} />
        {:else}<Icon name="map-pin" size={18} />{/if}
      </div>
    {/each}
  {:else}
    <div class="map-marker" style={`left:${markerLeft}px; top:${markerTop}px;`}>
      <Icon name="map-pin" size={interactive ? 34 : 20} />
    </div>
  {/if}
  {#if interactive}
    <div class="map-controls">
      <button type="button" class="map-zoom-btn" onclick={() => zoomBy(1)} disabled={zoomState >= MAX_ZOOM} aria-label="Приблизить">+</button>
      <button type="button" class="map-zoom-btn" onclick={() => zoomBy(-1)} disabled={zoomState <= MIN_ZOOM} aria-label="Отдалить">−</button>
    </div>
  {/if}
</div>

<style>
  .map-view {
    position: relative;
    width: 100%;
    height: 100%;
    overflow: hidden;
    background: var(--surface-2);
  }
  .map-view.interactive {
    cursor: grab;
    touch-action: none;
  }
  .map-view.dragging {
    cursor: grabbing;
  }
  .map-tiles {
    position: absolute;
    inset: 0;
  }
  .map-tile {
    position: absolute;
    width: 256px;
    height: 256px;
    user-select: none;
    pointer-events: none;
  }
  .map-marker {
    position: absolute;
    transform: translate(-50%, -100%);
    pointer-events: none;
    color: #e5484d;
    filter: drop-shadow(0 1px 2px rgba(0, 0, 0, 0.5));
  }
  .device-marker {
    display: grid;
    place-items: center;
    width: 30px;
    height: 30px;
    border-radius: 50%;
    border: 2px solid var(--surface);
    overflow: hidden;
    background: var(--surface);
    color: var(--text);
    transform: translate(-50%, -50%);
    z-index: 1;
  }
  .device-marker.latest { border-color: #35c76a; z-index: 2; }
  .device-marker img { width: 100%; height: 100%; object-fit: cover; }
  .map-controls {
    z-index: 3;
    position: absolute;
    right: 0.5rem;
    bottom: 0.5rem;
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
  }
  .map-zoom-btn {
    width: 2rem;
    height: 2rem;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: var(--radius-sm);
    border: none;
    background: var(--surface-3);
    color: inherit;
    font-size: 1.2rem;
    line-height: 1;
    cursor: pointer;
    padding: 0;
  }
</style>
