<script lang="ts">
  // X: in-app location viewer -- opened by clicking a location message bubble
  // instead of the old behaviour of navigating to openstreetmap.org in a new
  // tab. Pan/zoom happen inside MapView; the OSM link here is an explicit,
  // clearly secondary opt-in for anyone who wants the third-party site, not
  // the default click action anymore.
  import Icon from './Icon.svelte'
  import MapView, { type MapLocationMarker } from './MapView.svelte'
  import { api } from '../lib/api/client'
  import { chatStore } from '../lib/stores/chat.svelte'
  import { liveGeo } from '../lib/stores/liveGeo.svelte'

  let {
    lat,
    lng,
    title,
    chatId, messageId, managed, owner, ownerAvatar, own,
    onClose,
  }: {
    lat: number
    lng: number
    title: string
    chatId?: number
    messageId?: number
    managed?: boolean
    owner?: string
    ownerAvatar?: string
    own?: boolean
    onClose: () => void
  } = $props()

  let markers = $state<MapLocationMarker[]>([])
  let active = $state<boolean>()
  let error = $state('')
  let focusedMarker = $state<string>()
  const focused = $derived(markers.find(marker => marker.id === focusedMarker))
  const center = $derived(focused ?? markers[0] ?? { lat, lng })
  const zoom = $derived.by(() => {
    if (focused || markers.length <= 1) return 16
    const span = Math.max(...markers.map(marker => {
      const delta = Math.abs(marker.lng - center.lng)
      return Math.max(Math.abs(marker.lat - center.lat), Math.min(delta, 360 - delta))
    }))
    return Math.max(2, Math.min(16, Math.floor(Math.log2(110 / Math.max(0.001, span)))))
  })
  const orderedMarkers = $derived(markers.length > 1 ? [...markers].reverse() : markers)
  const osmUrl = $derived(`https://www.openstreetmap.org/?mlat=${center.lat}&mlon=${center.lng}#map=16/${center.lat}/${center.lng}`)

  $effect(() => {
    if (!managed || chatId == null || messageId == null) return
    const currentChat = chatId
    const currentMessage = messageId
    const label = owner ?? 'Пользователь'
    const avatar = ownerAvatar
    const controller = new AbortController()
    let loading = false
    async function refresh() {
      if (loading) return
      loading = true
      try {
        const response = await api.liveGeo.get(currentChat, currentMessage, controller.signal)
        const next = await Promise.all(response.points.map(async (point, index) => {
          try {
            return {
              ...await chatStore.readLocationPayload(currentChat, currentMessage, point),
              id: point.deviceId ?? 'owner',
              name: response.showDevices ? point.name || `Устройство ${index + 1}` : label,
              icon: response.showDevices ? point.icon : avatar || label.trim().slice(0, 1).toUpperCase(),
              deviceKind: response.showDevices ? point.deviceKind : undefined,
              latest: response.showDevices && point.latest,
            }
          } catch {
            return undefined
          }
        }))
        if (!controller.signal.aborted) {
          active = response.active
          markers = next.filter(marker => marker !== undefined)
          error = ''
        }
      } catch {
        if (!controller.signal.aborted) error = 'Не удалось обновить геопозицию'
      } finally { loading = false }
    }
    void refresh()
    const timer = setInterval(() => void refresh(), 4500)
    return () => { controller.abort(); clearInterval(timer) }
  })

  async function stop() {
    if (chatId == null || messageId == null) return
    try {
      await liveGeo.stop(chatId, messageId)
      active = false
    } catch {
      error = 'Не удалось остановить трансляцию'
    }
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && onClose()} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget) onClose() }}>
  <div class="card stack location-view-modal">
    <div class="row">
      <h2>{title}</h2>
      <button type="button" class="icon-btn ghost" onclick={onClose} aria-label="Закрыть">
        <Icon name="x" size={16} />
      </button>
    </div>
    <div class="location-view-map">
      <MapView lat={center.lat} lng={center.lng} {zoom} markers={orderedMarkers} interactive />
    </div>
    {#if markers.length > 1}
      <div class="location-device-list" aria-label="Устройства на карте">
        {#each markers as marker (marker.id)}
          <button type="button" class="ghost" class:latest={marker.latest} aria-pressed={focusedMarker === marker.id}
            onclick={() => (focusedMarker = focusedMarker === marker.id ? undefined : marker.id)}>
            {#if marker.icon?.startsWith('data:')}<img src={marker.icon} alt="" />{:else if marker.icon}<span>{marker.icon}</span>
            {:else if marker.deviceKind}<Icon name={marker.deviceKind} size={16} />{/if}
            {marker.name}{marker.latest ? ' · последнее обновление' : ''}
          </button>
        {/each}
      </div>
    {/if}
    {#if active === false}<p class="hint">Передача геопозиции завершена</p>{/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    {#if own && active}<button type="button" class="danger" onclick={stop}>Остановить трансляцию</button>{/if}
    <a class="location-view-osm-link" href={osmUrl} target="_blank" rel="noopener noreferrer">
      <Icon name="link" size={13} />
      Открыть в OpenStreetMap
    </a>
  </div>
</div>

<style>
  .location-view-modal {
    width: min(520px, 92vw);
    max-height: 90dvh;
    overflow-y: auto;
  }
  .location-view-map {
    width: 100%;
    aspect-ratio: 4 / 3;
    border-radius: var(--radius-md);
    overflow: hidden;
  }
  .location-device-list { display: flex; gap: 0.35rem; flex-wrap: wrap; }
  .location-device-list button { display: flex; align-items: center; gap: 0.25rem; font-size: 0.8rem; }
  .location-device-list button.latest { border-color: #35c76a; }
  .location-device-list img { width: 1.2rem; height: 1.2rem; border-radius: 50%; object-fit: cover; }
  p { margin: 0; }
  .location-view-osm-link {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    justify-content: center;
    font-size: 0.8rem;
    opacity: 0.7;
    text-decoration: none;
    color: inherit;
  }
  .location-view-osm-link:hover {
    opacity: 1;
    text-decoration: underline;
  }
</style>
