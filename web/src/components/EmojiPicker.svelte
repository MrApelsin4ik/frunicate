<script lang="ts">
  // Full emoji picker (P): categories, an "Все" tab, and search -- unlike
  // the composer's `:keyword` autocomplete (emojiSuggestions.ts, a small
  // hand-picked ~70-entry dictionary for typing shortcuts), this covers the
  // full Unicode emoji set (see emojiPickerData.ts) and is reused as-is for
  // both the composer's emoji button and the quick-reaction picker in
  // settings -- same component, caller just supplies onPick/onClose.
  import { EMOJI_PICKER_GROUPS, type EmojiPickerEntry } from '../lib/emojiPickerData'
  import { onMount } from 'svelte'
  import { emojiTerms, loadEmojiAnnotations, mediaSearchScore, normalizeMediaSearch, type EmojiAnnotations } from '../lib/mediaSearch'
  import Icon from './Icon.svelte'
  import { animatedEmojiUrl } from '../lib/animatedEmoji'

  let { onPick, onClose, embedded = false }: { onPick: (emoji: string) => void; onClose?: () => void; embedded?: boolean } = $props()

  let query = $state('')
  let activeGroupId = $state(EMOJI_PICKER_GROUPS[0]?.id ?? '')

  let annotations = $state.raw<EmojiAnnotations>({})
  onMount(() => { void loadEmojiAnnotations().then(data => { annotations = data }) })

  const searchResults = $derived.by((): EmojiPickerEntry[] => {
    const q = normalizeMediaSearch(query)
    if (!q) return []
    return EMOJI_PICKER_GROUPS.flatMap(group => group.items.flatMap(item => {
      const score = mediaSearchScore(q, emojiTerms(item.emoji, annotations))
      return score ? [{ item, score }] : []
    })).sort((a, b) => b.score - a.score).map(({ item }) => item)
  })

  const activeItems = $derived.by((): EmojiPickerEntry[] => {
    if (query.trim()) return searchResults
    if (activeGroupId === 'all') return EMOJI_PICKER_GROUPS.flatMap((g) => g.items)
    return EMOJI_PICKER_GROUPS.find((g) => g.id === activeGroupId)?.items ?? []
  })

  function pick(emoji: string) {
    onPick(emoji)
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="emoji-picker" class:embedded onclick={(e) => e.stopPropagation()}>
  <div class="row emoji-picker-search">
    <Icon name="search" size={14} />
    <input type="search" bind:value={query} aria-label="Поиск эмодзи" placeholder="Поиск эмодзи…" />
    {#if onClose}<button type="button" class="icon-btn ghost" onclick={onClose} aria-label="Закрыть">
      <Icon name="x" size={14} />
    </button>{/if}
  </div>
  {#if !query.trim()}
    <div class="emoji-picker-tabs">
      <button type="button" class:active={activeGroupId === 'all'} onclick={() => (activeGroupId = 'all')} title="Все">
        <Icon name="grid" size={15} />
      </button>
      {#each EMOJI_PICKER_GROUPS as g (g.id)}
        <button type="button" class:active={activeGroupId === g.id} onclick={() => (activeGroupId = g.id)} title={g.label}>
          {g.items[0]?.emoji}
        </button>
      {/each}
    </div>
  {/if}
  <div class="emoji-picker-grid">
    {#each activeItems as item (item.emoji)}
      {@const animation = animatedEmojiUrl(item.emoji)}
      <button type="button" class="emoji-picker-cell" class:animated={!!animation} aria-label={item.emoji}
        title={annotations[normalizeMediaSearch(item.emoji)]?.[0] ?? item.name} onclick={() => pick(item.emoji)}>
        {#if animation}<img src={animation} alt="" loading="lazy" width="25" height="25" />{/if}
        <span>{item.emoji}</span>
      </button>
    {/each}
    {#if query.trim() && searchResults.length === 0}
      <p class="hint">Ничего не найдено</p>
    {/if}
  </div>
</div>

<style>
  .emoji-picker {
    display: flex;
    flex-direction: column;
    width: 20rem;
    max-width: 90vw;
    height: 20rem;
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-lg);
    overflow: hidden;
  }
  .emoji-picker.embedded { width: 100%; max-width: none; height: 100%; min-height: 0; border: 0; box-shadow: none; border-radius: 0; }
  .emoji-picker-search {
    align-items: center;
    gap: var(--space-2);
    padding: 0.5rem;
    border-bottom: 1px solid var(--border);
    flex-shrink: 0;
  }
  .emoji-picker-search input {
    flex: 1;
    background: none;
    border: none;
    font-size: 0.85rem;
  }
  .emoji-picker-search input:focus {
    outline: none;
  }
  .emoji-picker-tabs {
    display: flex;
    overflow-x: auto;
    border-bottom: 1px solid var(--border);
    flex-shrink: 0;
  }
  .emoji-picker-tabs button {
    flex-shrink: 0;
    padding: 0.4rem 0.6rem;
    background: none;
    border: none;
    border-bottom: 2px solid transparent;
    font-size: 1.1rem;
    color: var(--text-dim);
    cursor: pointer;
  }
  .emoji-picker-tabs button.active {
    color: var(--accent);
    border-bottom-color: var(--accent);
  }
  .emoji-picker-grid {
    flex: 1;
    overflow-y: auto;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(2.2rem, 1fr));
    gap: 0.15rem;
    padding: 0.4rem;
    align-content: start;
  }
  .emoji-picker-cell {
    display: flex;
    align-items: center;
    justify-content: center;
    aspect-ratio: 1;
    background: none;
    border: none;
    border-radius: var(--radius-sm);
    font-size: 1.3rem;
    cursor: pointer;
  }
  .emoji-picker-cell img { display: none; object-fit: contain; }
  @media (prefers-reduced-motion: no-preference) {
    .emoji-picker-cell.animated img { display: block; }
    .emoji-picker-cell.animated span { display: none; }
  }
  .emoji-picker-cell:hover {
    background: var(--surface-3);
  }
</style>
