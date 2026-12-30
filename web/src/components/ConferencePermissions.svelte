<script lang="ts">
  import { untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import { conferencePermissions, P2P_FPS, P2P_HEIGHTS, type ConferenceSettings, type ConferencePolicy } from '../lib/conference/policy'

  let { policy, names, save, rename, setParticipant, onClose }: {
    policy: ConferencePolicy
    names: Record<string, string>
    save: (settings: ConferenceSettings) => Promise<void>
    rename: (title: string) => Promise<string>
    setParticipant: (username: string, rights: number | null) => Promise<void>
    onClose: () => void
  } = $props()

  let draft = $state<ConferenceSettings>(untrack(() => ({
    defaultRights: policy.defaultRights,
    broadcastLimit: policy.broadcastLimit,
    suppressOtherVideo: policy.suppressOtherVideo,
    p2pBroadcast: policy.p2pBroadcast,
    p2pMaxHeight: policy.p2pMaxHeight || 720,
    p2pMaxFps: policy.p2pMaxFps || 30,
    localRecording: policy.localRecording,
  })))
  let participant = $state('')
  let title = $state(untrack(() => policy.title))
  let saving = $state(false)
  let error = $state('')
  let member = $derived(policy.members?.[participant])

  async function apply(task: () => Promise<void>, permitted = policy.canManage) {
    if (saving || !permitted) return
    saving = true
    error = ''
    try {
      await task()
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось изменить настройки'
    } finally {
      saving = false
    }
  }
</script>

<svelte:window onkeydown={(e) => { if (e.key === 'Escape') onClose() }} />

<div class="modal-overlay" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) onClose() }}>
  <div class="modal stack permissions-dialog" role="dialog" aria-modal="true" aria-labelledby="conference-permissions">
    <div class="row">
      <h2 id="conference-permissions">Управление конференцией</h2>
      <button type="button" class="icon-btn ghost" aria-label="Закрыть" onclick={onClose}>
        <Icon name="x" size={18} />
      </button>
    </div>
    <form class="stack" onsubmit={(e) => {
      e.preventDefault()
      void apply(async () => { title = await rename(title) }, policy.canManage || !policy.limited)
    }}>
      <label class="stack">
        Общее название
        <input type="text" maxlength="100" bind:value={title} />
      </label>
      <button type="submit" disabled={saving || title.trim() === policy.title}>Сохранить название</button>
    </form>
    {#if policy.canManage}
    <form class="stack" onsubmit={(e) => {
      e.preventDefault()
      void apply(async () => { await save($state.snapshot(draft)); onClose() })
    }}>
      {#if policy.limited}
        <fieldset class="stack">
          <legend>Права участников по умолчанию</legend>
          {#each conferencePermissions as permission (permission.right)}
            <label>
              <input type="checkbox" checked={!!(draft.defaultRights & permission.right)}
                onchange={() => (draft.defaultRights ^= permission.right)} />
              {permission.label}
            </label>
          {/each}
        </fieldset>
        <label class="row">
          <input type="checkbox" bind:checked={draft.suppressOtherVideo} />
          Отключать видео других участников при активной трансляции
        </label>
        <fieldset class="stack">
          <legend>P2P-трансляция</legend>
          <label class="row">
            <input type="checkbox" bind:checked={draft.p2pBroadcast} />
            Разрешить трансляцию между участниками
          </label>
          {#if draft.p2pBroadcast}
            <p class="hint">
              Участники смогут выбрать качество не выше указанного. Для равноправной конференции
              ограничения нет — там эти настройки не применяются.
            </p>
            <label class="row">
              Максимальное разрешение
              <select bind:value={draft.p2pMaxHeight}>
                {#each P2P_HEIGHTS as height (height)}
                  <option value={height}>{height}p</option>
                {/each}
              </select>
            </label>
            <label class="row">
              Максимальная частота кадров
              <select bind:value={draft.p2pMaxFps}>
                {#each P2P_FPS as fps (fps)}
                  <option value={fps}>{fps} кадр/с</option>
                {/each}
              </select>
            </label>
          {/if}
        </fieldset>
        <fieldset class="stack">
          <legend>Запись</legend>
          <label class="row">
            <input type="checkbox" bind:checked={draft.localRecording} />
            Разрешить участникам записывать на своё устройство
          </label>
          <p class="hint">
            Запись сохраняется на устройстве участника. Её можно загрузить в историю конференций и
            работать как с обычной записью. В равноправной конференции это разрешено всегда.
          </p>
        </fieldset>
      {/if}
      <label class="row">
        Одновременных трансляций
        <input class="stream-count" type="number" min="1" max="8" step="1" required bind:value={draft.broadcastLimit} />
      </label>
      <button type="submit" class="primary" disabled={saving}>Сохранить настройки</button>
    </form>
    {/if}
    {#if policy.canManage && policy.limited && Object.keys(policy.members ?? {}).length}
      <fieldset class="stack">
        <legend>Права участника</legend>
        <label class="stack">
          Участник
          <select bind:value={participant}>
            <option value="">Выберите участника</option>
            {#each Object.keys(policy.members ?? {}) as username (username)}
              <option value={username}>{names[username] || username} · @{username}</option>
            {/each}
          </select>
        </label>
        {#if member}
          {#each conferencePermissions as permission (permission.right)}
            <label>
              <input type="checkbox" checked={!!(member.rights & permission.right)} disabled={saving}
                onchange={() => apply(() => setParticipant(participant, member!.rights ^ permission.right))} />
              {permission.label}
            </label>
          {/each}
          <button type="button" disabled={!member.custom || saving}
            onclick={() => apply(() => setParticipant(participant, null))}>Использовать права по умолчанию</button>
        {/if}
      </fieldset>
    {/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
  </div>
</div>

<style>
  .permissions-dialog { width: min(470px, 100%); max-height: 90dvh; overflow-y: auto; }
  h2 { margin: 0; font-size: 1.15rem; }
  fieldset { border: 1px solid var(--border); border-radius: var(--radius-md); padding: 0.65rem; min-width: 0; }
  legend { padding: 0 0.3rem; font-weight: 600; }
  label { display: flex; align-items: center; gap: 0.55rem; }
  label.stack { align-items: stretch; }
  .stream-count { width: 5rem; }
</style>
