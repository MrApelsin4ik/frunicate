<script lang="ts">
  import { onMount } from 'svelte'
  import Avatar from './Avatar.svelte'
  import Icon from './Icon.svelte'
  import RecordingViewer from './RecordingViewer.svelte'
  import { router } from '../lib/stores/router.svelte'
  import { conferenceArchive, recordingTime, type ConferenceEntry, type Recording } from '../lib/conference/archive'
  import { deleteLocalRecording, formatLocalSize, listLocalRecordings, localRecordingSize, type LocalRecording } from '../lib/conference/localRecording'
  import { importLocalRecording } from '../lib/conference/importRecording'

  let { roomInRoute, recordingInRoute }: { roomInRoute?: string; recordingInRoute?: string } = $props()

  let entries = $state<ConferenceEntry[]>([])
  // Recordings captured on this device and not yet uploaded. Shown next to the
  // server recordings of the same conference; importing makes them identical.
  let localRecordings = $state<LocalRecording[]>([])
  let localSizes = $state<Record<string, number>>({})
  let importing = $state('')
  let importProgress = $state(0)
  let query = $state('')
  let room = $state('')
  let item = $derived(entries.find(entry => entry.room === room))
  let rows = $derived(entries.filter(entry => {
    const match = query.trim().toLocaleLowerCase()
    return [entry.name, entry.personalName, entry.room].some(name => name.toLocaleLowerCase().includes(match))
  }))
  let personal = $state('')
  let error = $state('')
  let loading = $state(true)
  let updating = $state(false)
  let notice = $state('')
  let recording = $state<Recording>()
  let shareID = $state('')
  let sharing = $state(false)
  let password = $state('')
  let lifetime = $state(1440)
  let shareURL = $state('')
  let participantURL = $state('')
  let expiresAt = $state(0)
  let deleting = $state(false)
  let deleteID = $state('')

  let inviteOpen = $state(false)
  let invitePassword = $state('')
  let inviteEnds = $state(false)
  let inviteMinutes = $state<number>(1440)
  let inviteURL = $state('')
  let inviteExpiry = $state<number>()
  let invitePending = $state(false)

  async function shareConference(event: SubmitEvent) {
    event.preventDefault()
    const target = item?.room
    if (!target || invitePending) return
    invitePending = true
    error = ''
    inviteURL = ''
    try {
      const link = await conferenceArchive.invite(target, invitePassword, inviteEnds ? inviteMinutes * 60 : undefined)
      if (item?.room !== target) return
      inviteURL = new URL(`#/conference-invite/${link.token}`, location.href).href
      inviteExpiry = link.expiresAt
      invitePassword = ''
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось создать приглашение'
    } finally {
      invitePending = false
    }
  }

  async function load() {
    entries = await conferenceArchive.history()
  }

  /** Refreshes the on-device recordings (they are not on the server yet). */
  async function loadLocal() {
    try {
      localRecordings = (await listLocalRecordings()).filter(recording => recording.status === 'ready')
      const sizes: Record<string, number> = {}
      for (const recording of localRecordings) {
        sizes[recording.id] = await localRecordingSize(recording)
      }
      localSizes = sizes
    } catch {
      localRecordings = []
    }
  }

  /** Local recordings of the conference currently open in the panel. */
  const localForRoom = $derived(localRecordings.filter(recording => recording.room === room))

  async function importLocal(recording: LocalRecording) {
    if (importing) return
    importing = recording.id
    importProgress = 0
    error = ''
    try {
      await importLocalRecording(recording, fraction => { importProgress = fraction })
      // Only drop the local copy once the server has the whole thing, so a
      // failed upload never loses the recording.
      await deleteLocalRecording(recording.id)
      await Promise.all([load(), loadLocal()])
      notice = 'Запись загружена в историю конференций'
      importProgress = 0
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось загрузить запись'
    } finally {
      importing = ''
    }
  }

  async function removeLocal(recording: LocalRecording) {
    try {
      await deleteLocalRecording(recording.id)
      await loadLocal()
    } catch {
      error = 'Не удалось удалить локальную запись'
    }
  }

  onMount(() => {
    void Promise.all([load(), loadLocal()]).then(async () => {
      if (!roomInRoute) return
      const entry = entries.find(candidate => candidate.room === roomInRoute)
      if (!entry) { error = 'Конференция недоступна'; return }
      select(entry)
      if (!recordingInRoute) return
      if (entry.recordings.some(saved => saved.id === recordingInRoute)) await openRecording(recordingInRoute)
      else error = 'Запись недоступна'
    }).catch(failure => { error = failure.message }).finally(() => { loading = false })
  })

  function select(entry: ConferenceEntry) {
    room = entry.room
    personal = entry.personalName
    shareID = ''
    shareURL = ''
    participantURL = ''
    inviteOpen = false
    invitePassword = ''
    inviteEnds = false
    inviteMinutes = 1440
    inviteURL = ''
    inviteExpiry = undefined
    error = ''
    notice = ''
  }

  async function rename() {
    const target = item?.room
    if (!target || updating) return
    updating = true
    error = ''
    notice = ''
    try {
      await conferenceArchive.rename(target, personal)
      await load()
      if (item?.room !== target) return
      personal = item.personalName
      notice = 'Название сохранено'
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось изменить название'
    } finally {
      updating = false
    }
  }

  async function openRecording(id: string) {
    error = ''
    try {
      recording = await conferenceArchive.get(id)
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось открыть запись'
    }
  }

  async function deleteRecording() {
    const id = deleteID
    if (!id || deleting) return
    deleting = true
    confirmError = ''
    try {
      await conferenceArchive.deleteSaved(id)
      entries = entries.map(entry => ({ ...entry, recordings: entry.recordings.filter(saved => saved.id !== id) }))
      if (shareID === id) { shareID = ''; shareURL = '' }
      participantURL = ''
      if (recording?.id === id) recording = undefined
      deleteID = ''
      notice = 'Запись удалена'
    } catch (failure) {
      confirmError = failure instanceof Error ? failure.message : 'Не удалось удалить запись'
    } finally {
      deleting = false
    }
  }

  let confirmError = $state('')

  function startShare(id: string) {
    shareID = id
    password = ''
    lifetime = 1440
    shareURL = ''
    notice = ''
  }

  async function share() {
    if (sharing) return
    sharing = true
    error = ''
    notice = ''
    try {
      const link = await conferenceArchive.share(shareID, password, Math.round(lifetime * 60))
      shareURL = new URL(`#/recording/${link.token}`, location.href).href
      expiresAt = link.expiresAt
      password = ''
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось создать ссылку'
    } finally {
      sharing = false
    }
  }

  function date(timestamp: number) {
    return new Date(timestamp * 1000).toLocaleString('ru', { dateStyle: 'short', timeStyle: 'short' })
  }

  async function copyLink(link: string) {
    try {
      await navigator.clipboard.writeText(link)
      notice = 'Ссылка скопирована'
    } catch {
      notice = 'Выделите ссылку и скопируйте её'
    }
  }

  function copyParticipantLink(id: string) {
    participantURL = new URL(`#/conference-history/${room}/${id}`, location.href).href
    void copyLink(participantURL)
  }
</script>

<main class="history" class:entry-open={!!item}>
  <aside class="history-list">
    <header>
      <button type="button" class="icon-btn ghost" aria-label="К конференциям" onclick={() => router.navigate('#/')}><Icon name="arrow-left" size={19} /></button>
      <h1>История конференций</h1>
    </header>
    <label class="search">
      <Icon name="search" size={18} />
      <input type="search" bind:value={query} placeholder="Поиск по названию" aria-label="Поиск по названию" />
    </label>
    {#if loading}<p class="hint">Загрузка…</p>{/if}
    {#if error && !item}<p class="error" role="alert">{error}</p>{/if}
    {#each rows as entry (entry.room)}
      <button type="button" class="entry-row" class:selected={room === entry.room} onclick={() => select(entry)}>
        <span class="entry-icon"><Icon name="users" size={19} /></span>
        <span>
          <strong>{entry.personalName || entry.name}</strong>
          <small>{date(entry.lastJoinedAt)} · {entry.participants.length} уч.</small>
        </span>
        {#if entry.recordings.length}<Icon name="camera" size={16} />{/if}
      </button>
    {:else}
      {#if !loading && !error}
        <p class="hint">{query.trim() ? 'Ничего не найдено' : 'Здесь появятся конференции, в которых вы участвовали'}</p>
      {/if}
    {/each}
  </aside>

  <section class="history-details" aria-label="Сведения о конференции">
    {#if item}
      <header>
        <button type="button" class="icon-btn ghost detail-back" aria-label="К истории" onclick={() => { room = ''; error = ''; notice = '' }}><Icon name="arrow-left" size={19} /></button>
        <h2>{item.personalName || item.name}</h2>
        {#if item.hasChat}
          <button type="button" class="open-chat"
            onclick={() => router.navigate('#/chat/c/' + encodeURIComponent(item!.room))}><Icon name="chat" size={18} /> Чат конференции</button>
        {/if}
      </header>
      <div class="sections">
        {#if error}<p class="error" role="alert">{error}</p>{/if}
        {#if notice}<p class="hint" role="status">{notice}</p>{/if}
        <section class="details-card">
          <h3>Название</h3>
          <dl class="common-name">
            <dt>Общее название</dt>
            <dd>{item.name}</dd>
          </dl>
          <form class="rename" onsubmit={(event) => { event.preventDefault(); void rename() }}>
            <label class="field">Личное название <input type="text" bind:value={personal} maxlength="100" placeholder={item.name} /></label>
            <button type="submit" disabled={updating}>Сохранить</button>
          </form>
        </section>
        {#if item.canInvite}
          <section class="details-card">
            <h3>Ссылка на конференцию</h3>
            <button type="button" class="ghost conference-invite-button"
              aria-expanded={inviteOpen} onclick={() => (inviteOpen = !inviteOpen)}>
              <Icon name="link" size={17} /> Поделиться конференцией
            </button>
            {#if inviteOpen}
              <form class="stack share-form" onsubmit={shareConference}>
                <label class="field">Пароль приглашения
                  <input type="password" autocomplete="new-password" placeholder="Необязательно" maxlength="72" bind:value={invitePassword} />
                </label>
                <label class="invite-checkbox">
                  <input type="checkbox" bind:checked={inviteEnds} /> Ограничить срок действия
                </label>
                {#if inviteEnds}
                  <label class="field">Срок приглашения в минутах
                    <input type="number" min="1" max="43200" step="1" required bind:value={inviteMinutes} />
                  </label>
                {/if}
                <button type="submit" class="primary" disabled={invitePending}>Создать приглашение</button>
                {#if inviteURL}
                  <label class="field">Ссылка на конференцию <input type="text" value={inviteURL} readonly /></label>
                  <p class="hint">{inviteExpiry ? `Действует до ${date(inviteExpiry)}` : 'Без срока действия'}</p>
                  <button type="button" onclick={() => copyLink(inviteURL)}>Скопировать приглашение</button>
                {/if}
              </form>
            {/if}
          </section>
        {/if}
        <section class="details-card">
          <h3>Записи</h3>
          {#each item.recordings as saved (saved.id)}
            <div class="recording-row">
              <button type="button" class="ghost" onclick={() => openRecording(saved.id)}>
                <Icon name="play" size={17} /> {date(saved.startedAt)} · {recordingTime(saved.durationMs / 1000)}
              </button>
              <button type="button" class="ghost" onclick={() => copyParticipantLink(saved.id)}>
                <Icon name="link" size={16} /> Ссылка для участников
              </button>
              {#if saved.canShare}
                <button type="button" class="ghost" onclick={() => startShare(saved.id)}><Icon name="link" size={16} /> Поделиться</button>
                <button type="button" class="icon-btn ghost danger" aria-label="Удалить запись" title="Удалить запись"
                  onclick={() => { deleteID = saved.id; confirmError = '' }}><Icon name="trash" size={17} /></button>
              {/if}
            </div>
          {:else}
            <p class="hint">Записей нет</p>
          {/each}
          {#if participantURL}<label class="field">Ссылка для участников <input type="text" value={participantURL} readonly /></label>{/if}
          {#if localForRoom.length}
            <div class="local-recordings">
              <h4>Записи на этом устройстве</h4>
              {#each localForRoom as local (local.id)}
                <div class="recording-row">
                  <span class="local-name">
                    <Icon name="download" size={15} />
                    {date(local.startedAt)} · {recordingTime(local.durationMs / 1000)}
                    {#if localSizes[local.id]} · {formatLocalSize(localSizes[local.id])}{/if}
                  </span>
                  <button type="button" class="ghost" disabled={importing === local.id}
                    onclick={() => void importLocal(local)}>
                    {importing === local.id ? 'Загружаем…' : 'Загрузить в историю'}
                  </button>
                  <button type="button" class="icon-btn ghost danger" aria-label="Удалить локальную запись"
                    title="Удалить с устройства" disabled={importing === local.id} onclick={() => void removeLocal(local)}>
                    <Icon name="trash" size={16} />
                  </button>
                </div>
              {/each}
              {#if importProgress > 0 && importProgress < 1}
                <p class="hint" role="status">Загружено {Math.round(importProgress * 100)}%</p>
              {/if}
            </div>
          {/if}
          {#if shareID}
            <form class="stack share-form" onsubmit={(event) => { event.preventDefault(); void share() }}>
              <label class="field">Пароль ссылки <input type="password" autocomplete="new-password" placeholder="Необязательно" bind:value={password} maxlength="72" /></label>
              <label class="field">Срок действия в минутах <input type="number" min="1" max="43200" step="1" bind:value={lifetime} required /></label>
              <button class="primary" disabled={sharing}>Создать публичную ссылку</button>
              {#if shareURL}
                <label class="field">Ссылка <input type="text" value={shareURL} readonly /></label>
                <p class="hint">Действует до {date(expiresAt)}</p>
                <button type="button" onclick={() => copyLink(shareURL)}>Скопировать ссылку</button>
              {/if}
            </form>
          {/if}
        </section>
        <section class="details-card">
          <h3>Участники</h3>
          <ul class="people">
            {#each item.participants as person (person.username)}
              <li>
                <Avatar username={person.username} displayName={person.displayName} />
                <span>{person.displayName}{#if person.owner}<small>Организатор</small>{/if}</span>
              </li>
            {/each}
          </ul>
        </section>
      </div>
    {/if}
  </section>
</main>

{#if deleteID}
  <div class="modal-overlay">
    <div class="modal stack" role="dialog" aria-modal="true" aria-labelledby="delete-recording-title">
      <h2 id="delete-recording-title">Удалить запись?</h2>
      <p>Запись исчезнет из истории участников, а ссылки на неё перестанут работать.</p>
      {#if confirmError}<p class="error" role="alert">{confirmError}</p>{/if}
      <div class="row">
        <button type="button" onclick={() => (deleteID = '')} disabled={deleting}>Отмена</button>
        <button type="button" class="danger" onclick={deleteRecording} disabled={deleting}>Удалить</button>
      </div>
    </div>
  </div>
{:else if recording}
  <div class="modal-overlay">
    <div class="modal recording-dialog" role="dialog" aria-modal="true" aria-label="Запись конференции">
      <header>
        <h2>{recording.name}</h2>
        <button type="button" class="icon-btn ghost" aria-label="Закрыть запись" onclick={() => (recording = undefined)}><Icon name="x" size={18} /></button>
      </header>
      <RecordingViewer {recording} trackURL={(track) => conferenceArchive.trackURL(recording!.id, track)} />
    </div>
  </div>
{/if}

<svelte:window onkeydown={(event) => {
  if (event.key !== 'Escape') return
  if (deleteID && !deleting) deleteID = ''
  else if (!deleteID) recording = undefined
}} />

<style>
  .conference-invite-button, .invite-checkbox { display: flex; align-items: center; gap: 0.55rem; }

  .history { display: grid; grid-template-columns: minmax(17rem, 23rem) minmax(0, 1fr); min-height: 0; flex: 1; }
  .history-list, .history-details { min-width: 0; overflow: auto; }
  .history-list { border-right: 1px solid var(--border); padding: 0.6rem; }
  header { display: flex; align-items: center; gap: 0.55rem; padding: 0.45rem 0.65rem; }
  header h1, header h2 { flex: 1; min-width: 0; margin: 0; font-size: 1.12rem; overflow-wrap: anywhere; }
  .history-details > header { background: var(--surface); border-bottom: 1px solid var(--border); flex-wrap: wrap; }
  .search {
    display: flex; align-items: center; gap: 0.4rem; margin: 0.4rem 0 0.7rem; padding-inline: 0.75rem;
    min-height: 2.4rem; border-radius: var(--radius-round); background: var(--surface-2);
  }
  .search input { min-width: 0; flex: 1; background: transparent; border: 0; font: inherit; color: inherit; }
  .search:focus-within { outline: 1px solid var(--accent); }
  .entry-row {
    display: grid; grid-template-columns: auto 1fr auto; align-items: center; gap: 0.65rem; text-align: left;
    width: 100%; border: 1px solid transparent; background: transparent; border-radius: var(--radius-md); padding: 0.65rem;
  }
  .entry-row:hover, .entry-row.selected { background: var(--surface-2); }
  .entry-icon { display: grid; place-items: center; width: 2.55rem; aspect-ratio: 1; border-radius: 50%; background: var(--surface-3); }
  strong { font-weight: 600; overflow-wrap: anywhere; }
  small { display: block; color: var(--text-dim); margin-top: 0.2rem; }
  .open-chat { display: inline-flex; gap: 0.4rem; align-items: center; min-height: 2.5rem; background: var(--surface-2); }
  .sections { display: grid; gap: 0.65rem; width: min(100%, 55rem); padding: 0.8rem; margin-inline: auto; }
  .details-card { display: grid; gap: 0.65rem; padding: 0.85rem; border: 1px solid var(--border); border-radius: var(--radius-lg); background: var(--surface); }
  h3, p { margin: 0; }
  .common-name { display: grid; gap: 0.25rem; margin: 0; }
  .common-name dt { color: var(--text-dim); font-size: 0.85rem; }
  .common-name dd { margin: 0; overflow-wrap: anywhere; }
  .people { display: flex; flex-wrap: wrap; gap: 0.75rem 1.35rem; padding: 0; margin: 0; list-style: none; }
  .people li { display: flex; align-items: center; gap: 0.45rem; }
  .people :global(.avatar-circle) { font-size: 2rem; }
  .people :global(.avatar-letter) { font-size: 0.43em; }
  .recording-row, .rename { display: flex; align-items: end; gap: 0.5rem; flex-wrap: wrap; }
  .recording-row button { display: inline-flex; align-items: center; gap: 0.35rem; }
  .local-recordings { display: grid; gap: 0.35rem; margin-top: 0.6rem; padding-top: 0.5rem; border-top: 1px dashed var(--border); }
  .local-recordings h4 { margin: 0; font-size: 0.9rem; color: var(--text-dim); }
  .local-name { display: inline-flex; align-items: center; gap: 0.35rem; }
  .rename .field { flex: 1; min-width: min(12rem, 100%); }
  .share-form { border-top: 1px solid var(--border); padding-top: 0.65rem; }
  .recording-dialog { width: min(100%, 59rem); max-height: calc(100dvh - 1rem); overflow-y: auto; }
  .detail-back { display: none; }
  @media (max-width: 760px) {
    .history { grid-template-columns: 1fr; }
    .history:not(.entry-open) .history-details, .history.entry-open .history-list { display: none; }
    .detail-back { display: inline-flex; }
    .history-details > header { display: grid; grid-template-columns: auto minmax(0, 1fr); }
    .open-chat { grid-column: 2; justify-self: start; }
    .history-list { border-right: 0; }
  }
</style>
