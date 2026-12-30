<script lang="ts">
  import Icon from './Icon.svelte'
  import type { InteractionKind } from '../lib/api/client'

  let { kind, allowOthers = $bindable(true), allowForward = $bindable(false), disabled = false }: {
    kind: InteractionKind
    allowOthers: boolean
    allowForward: boolean
    disabled?: boolean
  } = $props()
  let expanded = $state(false)
</script>

<div class="options">
  <div class="row">
    <label class="row"><input type="checkbox" role="switch" bind:checked={allowOthers} {disabled} />
      {kind === 'checklist' ? 'Разрешить другим изменять чеклист' : 'Разрешить другим голосовать'}
    </label>
    <button type="button" class="icon-btn ghost" aria-expanded={expanded}
      aria-label="Доступ после пересылки" onclick={() => (expanded = !expanded)}>
      <Icon name="chevron-down" size={16} />
    </button>
  </div>
  {#if expanded}
    <label class="row after-forward">
      <input type="checkbox" bind:checked={allowForward} disabled={!allowOthers || disabled} />
      {kind === 'checklist' ? 'Разрешить изменять чеклист после пересылки' : 'Разрешить голосовать после пересылки'}
    </label>
  {/if}
</div>

<style>
  .options > div { justify-content: space-between; }
  label { gap: 0.55rem; font-size: 0.89rem; }
  .after-forward { padding: 0.3rem 0 0.4rem 0.35rem; }
</style>
