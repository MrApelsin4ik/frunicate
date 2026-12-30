<script lang="ts">
  import { audioPlayerStore } from '../lib/stores/audioPlayer.svelte'
  import Icon from './Icon.svelte'

  function formatTime(sec: number): string {
    const s = Math.max(0, Math.floor(sec))
    return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
  }

  function onSeek(e: Event) {
    audioPlayerStore.seek(Number((e.target as HTMLInputElement).value))
  }

  // item 4 (still desynced after the first --fill pass): a plain
  // value/max-ratio percentage for --fill is NOT the same position the
  // native thumb renders at. The browser insets the thumb's travel range by
  // its own width (so the thumb's edge never overflows the track), but a
  // CSS gradient positioned by percentage spans the FULL track width with
  // no such inset -- so the two only agree exactly in the middle of the
  // range, and visibly drift apart near both ends (the classic "custom
  // range-slider fill" bug). Fixed by computing the fill in real pixels
  // against the track's own measured width, replicating the same inset the
  // browser applies to the thumb, instead of a naive percentage.
  const THUMB_PX = 16
  let trackWidth = $state(0)
  const fillPercent = $derived.by(() => {
    const duration = audioPlayerStore.duration
    if (duration <= 0) return 0
    const ratio = Math.min(1, Math.max(0, audioPlayerStore.currentTime / duration))
    if (trackWidth <= THUMB_PX) return ratio * 100
    const px = THUMB_PX / 2 + ratio * (trackWidth - THUMB_PX)
    return (px / trackWidth) * 100
  })
</script>

{#if audioPlayerStore.track}
  <div class="mini-player">
    <button type="button" class="icon-btn ghost" onclick={() => audioPlayerStore.toggle()} aria-label={audioPlayerStore.playing ? 'Пауза' : 'Воспроизвести'}>
      {#if audioPlayerStore.loading}
        <span class="spinner small"></span>
      {:else}
        <Icon name={audioPlayerStore.playing ? 'pause' : 'play'} size={16} />
      {/if}
    </button>
    <div class="mini-player-info">
      <span class="mini-player-title">{audioPlayerStore.track.title}</span>
      {#if audioPlayerStore.track.subtitle}<span class="mini-player-subtitle">{audioPlayerStore.track.subtitle}</span>{/if}
    </div>
    <input
      type="range"
      min="0"
      max={audioPlayerStore.duration || 0}
      value={audioPlayerStore.currentTime}
      oninput={onSeek}
      bind:clientWidth={trackWidth}
      class="mini-player-seek"
      aria-label="Перемотка"
      style="--fill: {fillPercent}%"
    />
    <span class="mini-player-time">{formatTime(audioPlayerStore.currentTime)} / {formatTime(audioPlayerStore.duration)}</span>
    <button type="button" class="icon-btn ghost" onclick={() => audioPlayerStore.close()} aria-label="Закрыть плеер">
      <Icon name="x" size={14} />
    </button>
  </div>
{/if}

<style>
  .mini-player {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: 60;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
    background: var(--surface-2);
    border-top: 1px solid var(--border);
  }
  .mini-player-info {
    display: flex;
    flex-direction: column;
    min-width: 6rem;
    line-height: 1.2;
  }
  .mini-player-title {
    font-weight: 500;
    font-size: 0.85rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 12rem;
  }
  .mini-player-subtitle {
    font-size: 0.7rem;
    opacity: 0.7;
  }
  .mini-player-seek {
    flex: 1;
    min-width: 4rem;
  }
  .mini-player-time {
    font-size: 0.75rem;
    font-variant-numeric: tabular-nums;
    opacity: 0.75;
    flex-shrink: 0;
  }
  @media (max-width: 640px) {
    .mini-player-info {
      display: none;
    }
  }
</style>
