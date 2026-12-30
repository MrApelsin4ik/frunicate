<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type DeviceKind, type GeoDevice, type SessionView } from '../lib/api/client'
  import { resizeImageToDataUrl } from '../lib/imageResize'
  import Icon from './Icon.svelte'

  let { devices = $bindable<string[]>([]), all = $bindable(false), show = $bindable(false) }: {
    devices: string[]
    all: boolean
    show: boolean
  } = $props()

  let sessions = $state<SessionView[]>([])
  let profiles = $state<Record<string, GeoDevice>>({})
  let editing = $state<string>()
  let name = $state('')
  let emoji = $state('')
  let photo = $state('')
  let info = $state(false)
  let saving = $state(false)
  let error = $state('')

  onMount(async () => {
    try {
      const [next, saved] = await Promise.all([api.sessions.list(), api.liveGeo.devices()])
      profiles = Object.fromEntries(saved.map(item => [item.id, item]))
      sessions = next
      const current = next.find(session => session.current)
      devices = current ? [current.id] : []
    } catch { error = 'Не удалось загрузить список устройств' }
  })

  function deviceKind(session: SessionView): DeviceKind | undefined {
    if (session.current && session.deviceKind === 'smartphone' && Math.min(screen.width, screen.height) >= 600) return 'tablet'
    return session.deviceKind
  }

  function toggle(id: string, selected: boolean) {
    devices = selected ? [...new Set([...devices, id])] : devices.filter(value => value !== id)
  }

  function edit(session: SessionView) {
    if (editing === session.id) { editing = undefined; return }
    const profile = profiles[session.id]
    editing = session.id
    name = profile?.name ?? ''
    emoji = profile?.icon.startsWith('data:') ? '' : profile?.icon ?? ''
    photo = profile?.icon.startsWith('data:') ? profile.icon : ''
    error = ''
  }

  async function pickPhoto(event: Event) {
    const input = event.currentTarget as HTMLInputElement
    const file = input.files?.[0]
    input.value = ''
    if (!file) return
    try { photo = await resizeImageToDataUrl(file, 96); emoji = '' }
    catch { error = 'Не удалось открыть изображение' }
  }

  async function save(id: string) {
    saving = true
    error = ''
    try {
      profiles[id] = await api.liveGeo.profile({ id, name: name.trim(), icon: emoji.trim() || photo })
      editing = undefined
    } catch (err) { error = err instanceof Error ? err.message : 'Не удалось сохранить устройство' }
    finally { saving = false }
  }
</script>

<details class="device-picker">
  <summary>Делиться с устройств</summary>
  <div class="stack devices">
    <label class="row"><input type="checkbox" bind:checked={all} /> Делиться со всех устройств</label>
    {#each sessions as session (session.id)}
      {@const profile = profiles[session.id]}
      <div class="device">
        <div class="row">
          <input type="checkbox" aria-label={profile?.name || session.device} checked={all || devices.includes(session.id)}
            disabled={all || session.current} onchange={(event) => toggle(session.id, event.currentTarget.checked)} />
          {#if profile?.icon.startsWith('data:')}
            <img src={profile.icon} alt="" />
          {:else if profile?.icon}
            <span>{profile.icon}</span>
          {:else if deviceKind(session)}
            <span class="device-icon"><Icon name={deviceKind(session)!} size={20} /></span>
          {/if}
          <div class="device-summary">
            <strong>{profile?.name || session.device}{session.current ? ' · Это устройство' : ''}</strong>
            <small class="hint">{session.device} · {new Date(session.lastActiveAt).toLocaleString('ru-RU')}</small>
          </div>
          <button type="button" class="icon-btn ghost" aria-label={`Изменить устройство ${profile?.name || session.device}`} onclick={() => edit(session)}><Icon name="pencil" size={16} /></button>
        </div>
        {#if editing === session.id}
          <div class="stack device-edit">
            <input type="text" placeholder="Название устройства" aria-label="Название устройства" bind:value={name} maxlength="64" />
            <div class="device-icon-options">
              <input type="text" placeholder="Эмодзи" aria-label="Эмодзи устройства" bind:value={emoji} maxlength="12" />
              <label class="photo-input">
                <Icon name="image" size={17} /> Фото
                <input type="file" aria-label="Фото устройства" accept="image/png,image/jpeg,image/webp" onchange={pickPhoto} />
              </label>
            </div>
            {#if photo}<div class="row"><img src={photo} alt="Значок устройства" /><button type="button" class="ghost" onclick={() => (photo = '')}>Убрать фото</button></div>{/if}
            <button type="button" disabled={saving} onclick={() => save(session.id)}>Сохранить устройство</button>
          </div>
        {/if}
      </div>
    {/each}
    {#if all || devices.length > 1}
      <div class="row">
        <label class="row"><input type="checkbox" role="switch" bind:checked={show} /> Показывать все устройства</label>
        <button type="button" class="icon-btn ghost" aria-label="Как показываются устройства" aria-expanded={info} onclick={() => (info = !info)}>
          <Icon name="info" size={17} />
        </button>
      </div>
      {#if info}
        <p class="hint">При включении карта покажет последнюю известную точку каждого устройства, включая неактивные. Зелёное кольцо выделит устройство, которое обновило точку последним. При выключении карта покажет аватар в последней обновлённой точке.</p>
      {/if}
    {/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
  </div>
</details>

<style>
  details { border: 1px solid var(--border); border-radius: var(--radius-md); }
  summary { cursor: pointer; padding: 0.55rem 0.65rem; }
  .devices { padding: 0.4rem 0.65rem; }
  .device { border-top: 1px solid var(--border); padding-top: 0.35rem; }
  .device-summary { flex: 1; display: grid; font-size: 0.85rem; min-width: 0; overflow-wrap: anywhere; }
  img { width: 1.85rem; height: 1.85rem; object-fit: cover; border-radius: 50%; }
  p { margin: 0; }
  .device-edit { margin: 0.45rem 0; }
  .device-edit input[type="text"] { width: 100%; min-width: 0; }
  .device-icon-options { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; gap: 0.5rem; }
  .device-icon { display: grid; place-items: center; width: 1.85rem; flex: none; }
  .photo-input {
    position: relative;
    display: flex;
    align-items: center;
    gap: 0.35rem;
    min-height: 44px;
    border-radius: var(--radius-md);
    padding-inline: 0.6rem;
    background: var(--surface-2);
    cursor: pointer;
  }
  .photo-input input { position: absolute; inset: 0; width: 100%; opacity: 0; cursor: pointer; }
  .photo-input:focus-within { outline: 2px solid var(--accent); }
</style>
