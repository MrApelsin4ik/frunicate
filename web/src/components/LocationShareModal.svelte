<script lang="ts">
  // X: full location-sharing flow -- an interactive map, centre-pin picking
  // (Telegram-style: the pin stays fixed at the viewport centre, the user
  // pans the map under it), then either a one-shot send or a live-sharing
  // duration picker. Replaces the old static OSM iframe (which could only
  // show the current GPS fix) with the same MapView tile grid the viewer
  // uses, so the user can send an arbitrary point, not just "where I am".
  import { onDestroy, untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import { api, type LiveGeoOptions, type MapPlace } from '../lib/api/client'
  import LocationDevices from './LocationDevices.svelte'
  import MapView from './MapView.svelte'

  let {
    onSendOnce,
    onStartLive,
    onClose,
    initialPoint,
  }: {
    onSendOnce: (lat: number, lng: number) => Promise<boolean>
    initialPoint?: { lat: number; lng: number }
    onStartLive: (lat: number, lng: number, options: LiveGeoOptions) => Promise<boolean>
    onClose: () => void
  } = $props()

  // Fallback view when geolocation is denied/unavailable/slow -- the map
  // must stay usable (panning to a manual point) even with zero GPS access,
  // so it needs *some* starting centre. Moscow is an arbitrary but
  // reasonable default for this app's userbase; it's only ever seen for the
  // instant before a real fix arrives, or not at all if the user denies.
  const DEFAULT_CENTER = { lat: 55.7558, lng: 37.6176 }

  const initialCenter = untrack(() => initialPoint ?? DEFAULT_CENTER)
  let mapCenter = $state({ ...initialCenter })
  // The point the pin is actually over right now -- kept in sync by
  // MapView's onCenterChange as the user pans, and used for the one-shot
  // send. Starts equal to mapCenter since the pin sits dead centre on open.
  let picked = $state({ ...initialCenter })
  // A real GPS fix, distinct from `picked` -- see confirmLive() for why live
  // sharing needs this rather than the panned/picked point.
  let gpsFix = $state<{ lat: number; lng: number } | undefined>(undefined)
  let locating = $state(false)
  let error = $state('')
  let sending = $state(false)
  let step = $state<'map' | 'duration'>('map')

  let mapRevision = $state(0)
  let manualLocation = false
  let query = $state('')
  let results = $state<MapPlace[] | undefined>()
  let searching = $state(false)
  let searchError = $state('')
  let searchRequest: AbortController | undefined

  function clearSearchResults() {
    searchRequest?.abort()
    searchRequest = undefined
    searching = false
    results = undefined
    searchError = ''
  }

  async function searchPlaces(e: SubmitEvent) {
    e.preventDefault()
    const value = query.trim()
    if (value.length < 2 || searching) return
    clearSearchResults()
    const request = new AbortController()
    searchRequest = request
    searching = true
    try {
      const places = await api.searchPlaces(value, request.signal)
      if (searchRequest === request) results = places
    } catch (err) {
      if (searchRequest === request) searchError = err instanceof Error ? err.message : 'Не удалось найти место'
    } finally {
      if (searchRequest === request) {
        searching = false
        searchRequest = undefined
      }
    }
  }

  function centerAt(point: { lat: number; lng: number }) {
    mapCenter = { lat: point.lat, lng: point.lng }
    picked = { ...mapCenter }
    mapRevision += 1
  }

  function selectPlace(place: MapPlace) {
    manualLocation = true
    query = place.name
    clearSearchResults()
    error = ''
    centerAt(place)
  }

  onDestroy(() => searchRequest?.abort())

  // No upper bound on purpose -- the user explicitly wants arbitrarily long
  // durations ("хоть на 100 лет"), so this is a free-form number + unit
  // picker, not a fixed dropdown of presets.
  let always = $state(false)
  let devices = $state<string[]>([])
  let shareAllDevices = $state(false)
  let showDevices = $state(false)
  let durationValue = $state(1)
  let durationUnit = $state<'minutes' | 'hours' | 'days'>('hours')
  const unitMs: Record<typeof durationUnit, number> = { minutes: 60_000, hours: 3_600_000, days: 86_400_000 }

  function locate(explicit = false) {
    if (!navigator.geolocation) {
      error = 'Геолокация недоступна в этом браузере — можно выбрать точку на карте вручную'
      return
    }
    locating = true
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        const fix = { lat: pos.coords.latitude, lng: pos.coords.longitude }
        gpsFix = fix
        error = ''
        locating = false
        if (explicit || !manualLocation) centerAt(fix)
      },
      () => {
        locating = false
        // Not fatal: the map is already usable with the fallback/last
        // centre, the user just picks a point by hand instead.
        if (explicit || !manualLocation) error = 'Не удалось определить местоположение — можно выбрать точку на карте вручную'
      },
      { enableHighAccuracy: true, timeout: 10000 },
    )
  }

  // Try to centre on the real position on open, same as the old behaviour
  // for the common (granted) case -- but unlike before, a denial just falls
  // back to DEFAULT_CENTER instead of leaving the modal unusable.
  if (!untrack(() => initialPoint)) locate()

  function close() {
    if (!sending) onClose()
  }

  async function sendOnce() {
    if (sending) return
    sending = true
    error = ''
    try {
      if (await onSendOnce(picked.lat, picked.lng)) onClose()
    } catch (err) {
      error = err instanceof Error ? err.message : 'Не удалось сохранить геопозицию'
    } finally {
      sending = false
    }
  }

  async function confirmLive(e: Event) {
    e.preventDefault()
    if (!gpsFix || !always && durationValue <= 0 || sending) return
    sending = true
    error = ''
    try {
      const durationMs = always ? undefined : durationValue * unitMs[durationUnit]
      if (await onStartLive(gpsFix.lat, gpsFix.lng, { durationMs, devices, allDevices: shareAllDevices, showDevices })) onClose()
    } catch (err) {
      error = err instanceof Error ? err.message : 'Не удалось начать трансляцию'
    } finally {
      sending = false
    }
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && close()} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget) close() }}>
  <div class="card stack location-modal" class:map-step={step === 'map'}>
    <div class="row location-heading">
      <h2>{step === 'map' ? (initialPoint ? 'Изменить геопозицию' : 'Геопозиция') : 'Делиться местоположением'}</h2>
      <button type="button" class="icon-btn ghost" onclick={close} disabled={sending} aria-label="Закрыть">
        <Icon name="x" size={16} />
      </button>
    </div>

    {#if step === 'map'}
      <div class="place-search">
        <form class="row place-search-form" onsubmit={searchPlaces}>
          <input type="search" aria-label="Название или адрес" placeholder="Название или адрес"
            maxlength="120" bind:value={query} oninput={clearSearchResults} />
          <button type="submit" disabled={searching || query.trim().length < 2}>
            {searching ? 'Ищем…' : 'Найти'}
          </button>
        </form>
        {#if results || searchError}
          <div class="place-search-results">
            {#if searchError}
              <p class="hint" role="alert">{searchError}</p>
            {:else if !results?.length}
              <p class="hint" role="status">Ничего не найдено</p>
            {:else}
              {#each results as place}
                <button type="button" onclick={() => selectPlace(place)}>
                  <span>{place.name}</span>
                  {#if place.address}<small>{place.address}</small>{/if}
                </button>
              {/each}
            {/if}
            <a class="hint" href="https://www.openstreetmap.org/copyright" target="_blank" rel="noreferrer">© OpenStreetMap</a>
          </div>
        {/if}
      </div>
      <div class="location-map">
        {#key mapRevision}
          <MapView
            lat={mapCenter.lat}
            lng={mapCenter.lng}
            zoom={15}
            interactive
            fixedCenterPin
            onCenterChange={(lat, lng) => {
              picked = { lat, lng }
              if (Math.abs(lat - mapCenter.lat) > 1e-6 || Math.abs(lng - mapCenter.lng) > 1e-6) manualLocation = true
            }}
          />
        {/key}
      </div>
      {#if error}
        <p class="hint location-map-note">{error}</p>
      {/if}
      <button type="button" class="location-locate-btn" onclick={() => locate(true)} disabled={locating}>
        <Icon name="crosshair" size={15} />
        {locating ? 'Определяем…' : 'Моё местоположение'}
      </button>
      <button type="button" class="primary" onclick={sendOnce} disabled={sending}>
        <Icon name="map-pin" size={15} />
        {initialPoint ? 'Сохранить точку' : 'Отправить эту точку'}
      </button>
      {#if !initialPoint}
      <button
        type="button"
        disabled={!gpsFix}
        title={!gpsFix ? 'Нужен доступ к геолокации, чтобы делиться реальным перемещением' : undefined}
        onclick={() => (step = 'duration')}
      >
        <Icon name="flame" size={15} />
        Делиться местоположением
      </button>
      {/if}
    {:else}
      <form class="stack" onsubmit={confirmLive}>
        <p class="hint">Координаты обновляются, пока Frunicate открыт и браузер получает геопозицию.</p>
        <label class="row"><input type="checkbox" bind:checked={always} /> Делиться всегда</label>
        {#if !always}<div class="row location-duration-row">
          <input type="number" min="1" bind:value={durationValue} />
          <select bind:value={durationUnit}>
            <option value="minutes">минут</option>
            <option value="hours">часов</option>
            <option value="days">дней</option>
          </select>
        </div>{/if}
        <LocationDevices bind:devices bind:all={shareAllDevices} bind:show={showDevices} />
        {#if error}<p class="error" role="alert">{error}</p>{/if}
        <div class="row modal-actions">
          <button type="button" onclick={() => (step = 'map')} disabled={sending}>Назад</button>
          <button class="primary" type="submit" disabled={!gpsFix || sending}>Начать</button>
        </div>
      </form>
    {/if}
  </div>
</div>

<style>
  .location-modal {
    width: min(460px, 92vw);
    max-height: 90dvh;
    overflow-y: auto;
  }
  .location-map {
    width: 100%;
    flex-shrink: 0;
    aspect-ratio: 4 / 3;
    border-radius: var(--radius-md);
    overflow: hidden;
    background: var(--surface-2);
  }
  .place-search-form {
    align-items: stretch;
    gap: 0.5rem;
  }
  .place-search-form input {
    flex: 1;
    min-width: 0;
  }
  .place-search-results {
    display: grid;
    max-height: min(10rem, 32dvh);
    overflow-y: auto;
    margin-top: 0.35rem;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
  }
  .place-search-results button {
    display: grid;
    gap: 0.15rem;
    justify-items: start;
    text-align: start;
    border: 0;
    border-radius: 0;
    padding: 0.5rem 0.7rem;
  }
  .place-search-results p,
  .place-search-results a {
    margin: 0;
    padding: 0.3rem 0.7rem;
  }
  .place-search-results small {
    opacity: 0.7;
  }
  .location-map-note {
    text-align: center;
  }
  .location-locate-btn {
    align-self: center;
  }
  @media (min-width: 600px) and (max-height: 550px) {
    .location-modal.map-step {
      width: min(680px, 92vw);
      display: grid;
      grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr);
      align-content: start;
    }
    .location-heading,
    .place-search {
      grid-column: 1 / -1;
    }
    .location-map {
      grid-column: 1;
      grid-row: 3 / span 4;
      aspect-ratio: auto;
      height: 100%;
      min-height: 10rem;
      max-height: 55dvh;
    }
    .location-map-note,
    .map-step > button {
      grid-column: 2;
    }
  }
  .location-duration-row {
    align-items: center;
  }
  .location-duration-row input {
    width: 5rem;
  }
  .location-duration-row select {
    flex: 1;
  }
</style>
