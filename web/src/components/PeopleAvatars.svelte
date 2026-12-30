<script lang="ts">
  import { onDestroy } from 'svelte'
  import type { InteractionPerson } from '../lib/api/client'
  import Avatar from './Avatar.svelte'

  let { people, label }: { people: InteractionPerson[]; label: string } = $props()
  let open = $state(false)
  let element = $state<HTMLDivElement>()
  let timer: ReturnType<typeof setTimeout> | undefined
  let pressX = 0
  let pressY = 0

  function cancelPress() { clearTimeout(timer); timer = undefined }

  function pointerDown(event: PointerEvent) {
    if (event.pointerType !== 'touch') return
    pressX = event.clientX
    pressY = event.clientY
    timer = setTimeout(() => { open = true }, 430)
  }

  function pointerMove(event: PointerEvent) {
    if (timer && Math.hypot(event.clientX - pressX, event.clientY - pressY) > 9) cancelPress()
  }

  function dismiss(event: PointerEvent) {
    if (event.target instanceof Node && !element?.contains(event.target)) open = false
  }

  onDestroy(cancelPress)
</script>

<svelte:window onpointerdown={dismiss} onkeydown={event => { if (event.key === 'Escape') open = false }} />
{#if people.length}
  <div class="people" bind:this={element}>
    <button class="ghost people-trigger" type="button" aria-label={label} aria-expanded={open}
      oncontextmenu={event => { event.preventDefault(); event.stopPropagation(); open = true }}
      onclick={event => { event.stopPropagation(); open = true }}
      onpointerdown={pointerDown} onpointermove={pointerMove} onpointerup={cancelPress} onpointercancel={cancelPress}>
      {#each people.slice(0, 3) as person (person.username)}
        <Avatar username={person.username} displayName={person.name} src={person.avatar} />
      {/each}
      {#if people.length > 3}<small>+{people.length - 3}</small>{/if}
    </button>
    {#if open}
      <div class="people-popover" role="region" aria-label={label}>
        {#each people as person (person.username)}
          <div class="row">
            <Avatar username={person.username} displayName={person.name} src={person.avatar} />
            <span>{person.name || person.username}<small> @{person.username}</small></span>
          </div>
        {/each}
      </div>
    {/if}
  </div>
{/if}

<style>
  .people { position: relative; min-width: 1.4rem; justify-self: end; }
  .people-trigger { display: flex; align-items: center; padding: 0.2rem; border-color: transparent; gap: 0.1rem; }
  .people :global(.avatar-circle) { font-size: 1.45rem; }
  .people-popover {
    position: absolute;
    inset: auto 0 100% auto;
    max-height: 11rem;
    overflow-y: auto;
    min-width: 12rem;
    z-index: 12;
    padding: 0.45rem;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-md);
  }
  .people-popover .row { justify-content: flex-start; min-height: 2rem; }
  .people-popover small { color: var(--text-dim); }
</style>
