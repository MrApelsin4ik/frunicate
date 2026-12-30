<script lang="ts">
  let { thread = false }: { thread?: boolean } = $props()
</script>

<div class="skeleton" class:thread role="status" aria-label={thread ? 'Загружаем переписку' : 'Загружаем чаты'}>
  {#each Array(thread ? 5 : 7) as _, i}
    <div class="item" class:own={thread && i % 3 === 1} aria-hidden="true">
      {#if !thread}<span class="avatar"></span>{/if}
      <span class="copy" style:--line-width={i % 2 === 0 ? '65%' : '49%'}>
        <span></span>
        <span></span>
      </span>
    </div>
  {/each}
</div>

<style>
  .skeleton { padding: 4px 12px; }
  .item { display: flex; align-items: center; gap: 12px; min-height: 63px; }
  .avatar, .copy > span { display: block; border-radius: 12px; background: var(--surface-2); }
  .avatar { width: 44px; height: 44px; flex: none; border-radius: 50%; }
  .copy { width: min(68%, 240px); }
  .copy > span { height: 13px; width: var(--line-width); }
  .copy > span + span { height: 10px; width: 90%; margin-top: 8px; }
  .thread .item { min-height: 48px; }
  .thread .copy { background: var(--surface); border-radius: 14px; padding: 9px 12px; }
  .thread .own { justify-content: flex-end; }
  .thread .own .copy { width: min(52%, 190px); }
</style>
