<script lang="ts">
  import { untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import type { Layout } from '../lib/conference/archive'

  export interface ExportChoice {
    layout: Layout
    includeChat: boolean
  }

  let { initial, hasChat, hasScreen, hasBroadcast, onConfirm, onClose }: {
    initial: ExportChoice
    hasChat: boolean
    hasScreen: boolean
    hasBroadcast: boolean
    onConfirm: (choice: ExportChoice) => void
    onClose: () => void
  } = $props()

  const screenLike = $derived(hasScreen || hasBroadcast)
  // The dialog edits its own copy: reading the props once at open time is the
  // intent, so untrack makes that explicit instead of looking like a stale
  // reactive read.
  const start = untrack(() => ({
    // A saved "screen" choice would produce an empty frame in a recording that
    // never had a demonstration, so fall back to the grid in that case.
    layout: (initial.layout === 'screen' && !screenLike ? 'grid' : initial.layout) as Layout,
    includeChat: initial.includeChat && hasChat,
  }))
  let layout = $state<Layout>(start.layout)
  let includeChat = $state(start.includeChat)

  const layouts: { id: Layout; label: string; hint: string; icon: 'grid' | 'columns' | 'screen-share' | 'maximize' }[] = [
    { id: 'grid', label: 'Сетка', hint: 'Всех участников плиткой', icon: 'grid' },
    { id: 'speaker', label: 'Главный крупно', hint: 'Один крупно, остальные столбцом', icon: 'columns' },
    { id: 'screen', label: 'Экран', hint: 'Демонстрация во весь кадр, камеры полосой', icon: 'screen-share' },
    { id: 'solo', label: 'Один участник', hint: 'Только главный источник', icon: 'maximize' },
  ]

  // Hide options that make no sense for this recording. "Screen" needs a
  // demonstration to show; "solo" works for any video source (it falls back to
  // the only camera when there is no screen or broadcast).
  const available = $derived(layouts.filter(option => option.id !== 'screen' || screenLike))
</script>

<svelte:window onkeydown={(event) => { if (event.key === 'Escape') onClose() }} />

<div class="modal-overlay" role="presentation" onclick={(event) => { if (event.target === event.currentTarget) onClose() }}>
  <div class="modal stack export-dialog" role="dialog" aria-modal="true" aria-labelledby="export-title">
    <div class="row">
      <h2 id="export-title">Скачать запись</h2>
      <button type="button" class="icon-btn ghost" aria-label="Закрыть" onclick={onClose}>
        <Icon name="x" size={18} />
      </button>
    </div>

    <fieldset class="stack">
      <legend>Вид</legend>
      {#each available as option (option.id)}
        <label class:active={layout === option.id}>
          <input type="radio" name="export-layout" checked={layout === option.id}
            onchange={() => (layout = option.id)} />
          <span class="layout-label"><Icon name={option.icon} size={15} /> {option.label}</span>
          <span class="hint">{option.hint}</span>
        </label>
      {/each}
    </fieldset>

    {#if hasChat}
      <label class="toggle-row">
        <span>Вжечь чат в видео</span>
        <input type="checkbox" bind:checked={includeChat} />
      </label>
      <p class="hint">
        Сообщения появятся субтитрами в те моменты, когда они приходили в конференции.
        Если выключить — чат в файл не попадёт.
      </p>
    {:else}
      <p class="hint">В этой конференции не было чата, вжигать нечего.</p>
    {/if}

    <p class="hint">По умолчанию подставлен вид, который вы использовали последним.</p>

    <div class="row actions">
      <button type="button" class="ghost" onclick={onClose}>Отмена</button>
      <button type="button" class="primary" onclick={() => onConfirm({ layout, includeChat: includeChat && hasChat })}>
        Собрать файл
      </button>
    </div>
  </div>
</div>

<style>
  .export-dialog { width: min(460px, 100%); max-height: 90dvh; overflow-y: auto; }
  h2 { margin: 0; font-size: 1.15rem; }
  fieldset { border: 1px solid var(--border); border-radius: var(--radius-md); padding: 0.6rem; min-width: 0; }
  legend { padding: 0 0.3rem; font-weight: 600; }
  label { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 0.35rem 0.55rem; align-items: center; padding: 0.35rem; border-radius: var(--radius-sm); }
  label.active { background: var(--surface-2); }
  label .hint { grid-column: 2; }
  .layout-label { display: inline-flex; align-items: center; gap: 0.4rem; }
  .toggle-row { display: flex; align-items: center; justify-content: space-between; gap: 0.6rem; }
  .actions { justify-content: flex-end; }
  p { margin: 0; }
</style>
