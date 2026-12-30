<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type AndroidRelease } from '../lib/api/client'

  let versions = $state<AndroidRelease[]>()
  let error = $state('')
  let loading = $state(false)
  let saving = $state(false)
  const latest = $derived(versions?.find(version => !version.blocked))
  const number = new Intl.NumberFormat('ru', { maximumFractionDigits: 1 })
  const date = new Intl.DateTimeFormat('ru', { dateStyle: 'medium', timeStyle: 'short' })

  async function load() {
    loading = true
    error = ''
    try { versions = await api.admin.androidReleases() }
    catch { error = 'Не удалось загрузить версии Android' }
    finally { loading = false }
  }

  async function toggleVersion(version: AndroidRelease) {
    saving = true
    error = ''
    try {
      await api.admin.setAndroidReleaseBlocked(version.versionCode, !version.blocked)
      await load()
    } catch (failure) {
      error = failure instanceof Error ? failure.message : 'Не удалось изменить статус сборки'
    } finally { saving = false }
  }

  onMount(() => { void load() })
</script>

<section class="card stack" aria-label="Версии Android">
  <div class="section-title">
    <h2>Версии Android</h2>
    <button type="button" onclick={() => void load()} disabled={loading || saving}>Обновить список</button>
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if loading && versions === undefined}
    <p class="hint" role="status">Загрузка…</p>
  {:else if versions?.length}
    <div class="releases">
      {#each versions as version (version.versionCode)}
        <div class="release">
          <div>
            <strong>{version.versionName}</strong> · сборка {version.versionCode}
            {#if version.blocked}
              <span class="blocked">Недопустимая</span>
            {:else if version === latest}
              <span class="active">Актуальная</span>
            {/if}
            <small>{date.format(new Date(version.publishedAt))} · {number.format(version.size / 1048576)} МБ</small>
          </div>
          <div class="actions">
            {#if version !== latest}
              <button type="button" class:danger={!version.blocked} disabled={loading || saving} onclick={() => void toggleVersion(version)}>
                {version.blocked ? 'Разрешить' : 'Пометить недопустимой'}
              </button>
            {/if}
            <a href={version.url} download aria-label={'Скачать APK ' + version.versionName}>Скачать APK</a>
          </div>
        </div>
      {/each}
    </div>
  {:else if !error}
    <p class="hint">Сборки пока не опубликованы.</p>
  {/if}
</section>

<style>
  .section-title, .release, .actions { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .75rem; }
  .section-title h2 { margin: 0; }
  .release { padding: .75rem 0; border-bottom: 1px solid var(--border); }
  .release:last-child { border-bottom: 0; }
  small { display: block; margin-top: .25rem; color: var(--muted); }
  .active, .blocked { margin-left: .4rem; font-size: .85rem; }
  .active { color: var(--accent); }
  .blocked { color: var(--danger); }
</style>
