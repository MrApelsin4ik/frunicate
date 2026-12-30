<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type StorageQuotaSettings, type StorageUsage } from '../lib/api/client'
  import Icon, { type IconName } from './Icon.svelte'

  const categories: Record<StorageUsage['items'][number]['kind'], { label: string; color: string; icon: IconName }> = {
    attachments: { label: 'Вложения', color: '#5c9bff', icon: 'paperclip' },
    recordings: { label: 'Записи конференций', color: '#bc8cff', icon: 'camera' },
    postgres: { label: 'База PostgreSQL', color: '#53d0b5', icon: 'server' },
    sqlite: { label: 'База SQLite', color: '#eab665', icon: 'file' },
    backups: { label: 'Резервные копии', color: '#e984ad', icon: 'archive' },
    cache: { label: 'Кэш карт', color: '#a9c675', icon: 'map-pin' },
    other: { label: 'Служебные файлы', color: '#959eb9', icon: 'settings' },
  }

  const number = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 1 })
  const timestamp = new Intl.DateTimeFormat('ru-RU', { hour: '2-digit', minute: '2-digit' })
  const units = ['Б', 'КиБ', 'МиБ', 'ГиБ', 'ТиБ', 'ПиБ']
  let usage = $state<StorageUsage>()
  let loading = $state(true)
  let failed = $state(false)
  let quota = $state<StorageQuotaSettings>()
  let quotaEnabled = $state(false)
  let quotaLimit = $state<number>()
  let savingQuota = $state(false)
  let quotaError = $state('')
  let quotaSaved = $state(false)
  const usingPostgres = $derived(usage?.items.some(item => item.kind === 'postgres') ?? false)
  const items = $derived(usage?.items
    .filter(item => item.kind !== 'sqlite' || !usingPostgres || item.bytes !== 0)
    .sort((a, b) => (b.bytes ?? -1) - (a.bytes ?? -1)) ?? [])

  function size(bytes: number) {
    const unit = bytes > 0 ? Math.min(Math.floor(Math.log2(bytes) / 10), units.length - 1) : 0
    return { value: number.format(bytes / 1024 ** unit), unit: units[unit] }
  }

  function share(bytes: number) {
    const fraction = usage?.totalBytes ? 100 * bytes / usage.totalBytes : 0
    return fraction > 0 && fraction < 0.1 ? '<0,1 %' : `${number.format(fraction)} %`
  }

  async function refresh() {
    loading = true
    failed = false
    try {
      usage = await api.admin.getStorage()
    } catch {
      failed = true
    } finally {
      loading = false
    }
  }

  function showQuota(settings: StorageQuotaSettings) {
    quota = settings
    quotaEnabled = settings.enabled
    quotaLimit = settings.limitMiB
  }

  async function loadQuota() {
    quotaError = ''
    try {
      showQuota(await api.admin.getStorageQuota())
    } catch {
      quotaError = 'Не удалось загрузить настройки квоты.'
    }
  }

  async function saveQuota(event: SubmitEvent) {
    event.preventDefault()
    if (savingQuota || quotaLimit == null) return
    savingQuota = true
    quotaError = ''
    quotaSaved = false
    try {
      showQuota(await api.admin.saveStorageQuota({ enabled: quotaEnabled, limitMiB: quotaLimit }))
      quotaSaved = true
    } catch (error) {
      quotaError = error instanceof Error ? error.message : 'Не удалось сохранить квоту.'
    } finally {
      savingQuota = false
    }
  }

  onMount(() => { void refresh(); void loadQuota() })
</script>

<section class="card storage" aria-labelledby="storage-heading" aria-busy={loading}>
  <header class="row">
    <div class="storage-heading">
      <span class="heading-icon"><Icon name="server" size={19} /></span>
      <h2 id="storage-heading">Хранилище</h2>
    </div>
    <button class="refresh" type="button" aria-label="Обновить" title="Обновить" onclick={refresh} disabled={loading}>
      <Icon name="refresh" size={15} />
      <span>Обновить</span>
    </button>
  </header>
  {#if failed}<p class="error" role="alert">Не удалось получить данные о хранилище.</p>{/if}
  {#if loading && !usage}<p class="hint" role="status">Загружаем данные хранилища…</p>{/if}
  {#if usage}
    {@const total = size(usage.totalBytes)}
    <div class="summary">
      <div class="row total-row">
        <div>
          <p class="total-caption">{usage.partial ? 'Учтено данных Frunicate' : 'Всего данных Frunicate'}</p>
          <p class="total"><strong>{total.value}</strong> <span>{total.unit}</span></p>
        </div>
        <time datetime={new Date(usage.measuredAt * 1000).toISOString()}>
          Замер в {timestamp.format(usage.measuredAt * 1000)}
        </time>
      </div>
      {#if usage.totalBytes > 0}
        <div class="segments" aria-hidden="true">
          {#each items as item (item.kind)}
            {#if item.bytes}
              <span style:--tone={categories[item.kind].color} style:flex-grow={item.bytes / usage.totalBytes}></span>
            {/if}
          {/each}
        </div>
      {/if}
    </div>
    {#if usage.partial}<p class="hint" role="status">Часть хранилища не удалось измерить.</p>{/if}
    <dl class="categories">
      {#each items as item (item.kind)}
        {@const category = categories[item.kind]}
        {@const legacy = item.kind === 'sqlite' && usingPostgres}
        {@const amount = item.bytes == null ? null : size(item.bytes)}
        <div class="category" style:--tone={category.color}>
          <dt>
            <span class="category-icon"><Icon name={category.icon} size={16} /></span>
            <span>{legacy ? 'Архив SQLite' : category.label}{#if legacy}<small>Снимок до перехода на PostgreSQL</small>{/if}</span>
          </dt>
          <dd>
            <strong>{amount ? `${amount.value} ${amount.unit}` : 'Нет данных'}</strong>
            {#if item.bytes != null && usage.totalBytes > 0}<small>{share(item.bytes)}</small>{/if}
          </dd>
        </div>
      {/each}
    </dl>
  {/if}
  <section class="quota stack" aria-labelledby="quota-heading">
    <h3 id="quota-heading">Квота на аккаунт</h3>
    <p class="hint">Общий лимит на вложения и записи конференций одного аккаунта.</p>
    {#if quota}
      <form class="stack" onsubmit={saveQuota}>
        <label class="row quota-toggle">
          <span>Ограничивать объём</span>
          <input type="checkbox" role="switch" bind:checked={quotaEnabled} disabled={savingQuota} onchange={() => (quotaSaved = false)} />
        </label>
        <div class="quota-actions">
          <label class="field">
            Лимит (МиБ)
            <input type="number" min="1" max="4398046511103" step="1" required bind:value={quotaLimit}
              disabled={savingQuota} oninput={() => (quotaSaved = false)} />
          </label>
          <button type="submit" class="primary"
            disabled={savingQuota || (quotaEnabled === quota.enabled && quotaLimit === quota.limitMiB)}>
            Сохранить квоту
          </button>
        </div>
      </form>
    {:else if quotaError}
      <button type="button" onclick={loadQuota}>Повторить загрузку квоты</button>
    {/if}
    {#if quotaError}<p class="error" role="alert">{quotaError}</p>{/if}
    {#if quotaSaved}<p class="hint" role="status">Квота сохранена.</p>{/if}
  </section>
</section>

<style>
  .storage { display: grid; gap: 0.9rem; }
  .storage-heading, .refresh, dt { display: flex; align-items: center; gap: 0.6rem; }
  h2 { margin: 0; font-size: 1.15rem; }
  p { margin: 0; }
  .heading-icon, .category-icon { display: grid; place-items: center; flex: none; border-radius: var(--radius-md); }
  .heading-icon { width: 2.25rem; height: 2.25rem; color: var(--accent-bright); background: color-mix(in srgb, var(--accent) 15%, var(--surface-2)); }
  .refresh { justify-content: center; }
  .summary { display: grid; gap: 0.75rem; padding: 0.9rem 1rem; background: var(--surface-2); border: 1px solid var(--border); border-radius: var(--radius-md); }
  .total-row { align-items: end; flex-wrap: wrap; gap: 0.35rem 1rem; }
  .total-caption { color: var(--text-dim); font-size: 0.84rem; }
  .total { display: flex; align-items: baseline; gap: 0.4rem; font-variant-numeric: tabular-nums; line-height: 1.1; margin-top: 0.2rem; }
  .total strong { font-size: clamp(1.95rem, 7vw, 2.6rem); font-weight: 650; }
  time, small { color: var(--text-dim); font-size: 0.78rem; }
  .segments { display: flex; height: 0.55rem; overflow: hidden; border-radius: var(--radius-round); }
  .segments span { flex-basis: 0; background: var(--tone); }
  .categories { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0 1.3rem; margin: 0; }
  .category { display: flex; align-items: center; justify-content: space-between; gap: 0.6rem; min-width: 0; padding: 0.55rem 0; border-bottom: 1px solid var(--border); font-size: 0.9rem; }
  dt { min-width: 0; overflow-wrap: anywhere; }
  .category-icon { width: 1.85rem; height: 1.85rem; color: var(--tone); background: color-mix(in srgb, var(--tone) 14%, var(--surface)); }
  dd { margin: 0; text-align: right; white-space: nowrap; font-variant-numeric: tabular-nums; }
  dd strong { font-weight: 600; }
  small { display: block; margin-top: 0.1rem; }
  .quota { padding-top: 0.9rem; border-top: 1px solid var(--border); }
  .quota h3 { margin: 0; font-size: 1rem; }
  .quota-toggle { padding-block: 0.3rem; }
  .quota-actions { display: flex; flex-wrap: wrap; align-items: end; gap: 0.6rem; }
  .quota-actions .field { flex: 0 1 11rem; min-width: 0; }
  .quota-actions input { width: 100%; min-width: 0; }
  @media (max-width: 620px) {
    .categories { grid-template-columns: 1fr; }
  }
  @media (max-width: 370px) {
    .refresh { width: 2.5rem; padding-inline: 0; }
    .refresh span { display: none; }
  }
</style>
