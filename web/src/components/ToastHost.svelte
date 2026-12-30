<script lang="ts">
  import { toastStore } from '../lib/stores/toast.svelte'
</script>

<div class="toast-host">
  {#each toastStore.toasts as t (t.id)}
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div
      class="toast"
      onclick={() => {
        if (t.action) return
        t.onClick?.()
        toastStore.dismiss(t.id)
      }}
    >
      <div class="toast-body">
        <span class="toast-title">{t.title}</span>
        {#if t.body}<span class="toast-text">{t.body}</span>{/if}
      </div>
      {#if t.action}
        <button type="button" class="ghost toast-action" onclick={(event) => {
          event.stopPropagation()
          t.onClick?.()
          toastStore.dismiss(t.id)
        }}>{t.action}</button>
      {/if}
      <button
        class="icon-btn ghost"
        onclick={(e) => {
          e.stopPropagation()
          toastStore.dismiss(t.id)
        }}
        aria-label="Закрыть"
      >
        ×
      </button>
    </div>
  {/each}
</div>

<style>
  .toast-host {
    position: fixed;
    top: calc(env(safe-area-inset-top) + var(--space-3));
    right: var(--space-3);
    left: var(--space-3);
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: var(--space-2);
    z-index: 60;
    pointer-events: none;
  }
  .toast {
    pointer-events: auto;
    display: flex;
    align-items: flex-start;
    gap: var(--space-2);
    max-width: 22rem;
    width: 100%;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-lg);
    padding: var(--space-3);
    cursor: pointer;
  }
  .toast-body {
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
    min-width: 0;
  }
  .toast-title {
    font-weight: 600;
  }
  .toast-text {
    font-size: 0.85rem;
    color: var(--text-dim);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .toast .icon-btn {
    width: 1.6rem;
    height: 1.6rem;
    flex-shrink: 0;
    font-size: 1rem;
    line-height: 1;
  }
</style>
