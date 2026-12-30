<script lang="ts">
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import type { ConferencePolicy } from '../lib/conference/policy'
  import {
    allowedQualityOptions, fitsBandwidth, formatBitrate, recordingSupported, suggestedOption,
    type QualityOption,
  } from '../lib/conference/p2pQuality'

  let {
    policy, measure, serverBudgetMbps, onStart, onClose,
  }: {
    policy: ConferencePolicy
    /** Worst link among the current peers, in bits/s. 0 means "still measuring". */
    measure: () => number
    /** Server egress budget in Mbit/s: above it there is no server recording. */
    serverBudgetMbps: number
    onStart: (option: QualityOption) => void
    onClose: () => void
  } = $props()

  const ceiling = $derived({
    allowed: policy.p2pAllowed,
    maxHeight: policy.p2pLimitHeight,
    maxFps: policy.p2pLimitFps,
  })
  const options = $derived(allowedQualityOptions(ceiling))
  const measured = $state({ bitrate: 0 })
  let choice = $state<QualityOption>()

  onMount(() => {
    // getStats settles a few hundred ms after the link is up.
    const tick = () => {
      measured.bitrate = measure()
      if (!choice) choice = suggestedOption(ceiling, measured.bitrate)
    }
    tick()
    const timer = setInterval(tick, 2000)
    return () => clearInterval(timer)
  })

  const suggested = $derived(suggestedOption(ceiling, measured.bitrate))
  const willRecord = $derived(choice ? recordingSupported(choice, serverBudgetMbps) : false)

  function choose(option: QualityOption) {
    choice = option
  }
</script>

<svelte:window onkeydown={(event) => { if (event.key === 'Escape') onClose() }} />

<div class="modal-overlay" role="presentation" onclick={(event) => { if (event.target === event.currentTarget) onClose() }}>
  <div class="modal stack p2p-quality" role="dialog" aria-modal="true" aria-labelledby="p2p-quality-title">
    <div class="row">
      <h2 id="p2p-quality-title">Демонстрация экрана</h2>
      <button type="button" class="icon-btn ghost" aria-label="Закрыть" onclick={onClose}>
        <Icon name="x" size={18} />
      </button>
    </div>

    {#if !policy.p2pAllowed}
      <p class="hint" role="status">
        В этой конференции владелец не разрешил трансляцию между участниками.
      </p>
    {:else}
      <div class="measure" role="status">
        <Icon name="zap" size={15} />
        <span>
          Скорость до участников: <b>{formatBitrate(measured.bitrate)}</b>
          {#if suggested}
            · подходит <b>{suggested.height}p · {suggested.fps} кадр/с</b>
          {/if}
        </span>
      </div>
      {#if policy.limited}
        <p class="hint">
          Ограничение владельца: до {policy.p2pLimitHeight}p и {policy.p2pLimitFps} кадр/с.
        </p>
      {:else}
        <p class="hint">Конференция равноправная — ограничения по качеству нет.</p>
      {/if}

      <fieldset class="stack">
        <legend>Качество</legend>
        {#each options as option (`${option.height}-${option.fps}`)}
          {@const fits = fitsBandwidth(option, measured.bitrate)}
          <label class:active={choice?.height === option.height && choice?.fps === option.fps}>
            <input type="radio" name="p2p-quality"
              checked={choice?.height === option.height && choice?.fps === option.fps}
              onchange={() => choose(option)} />
            <span>{option.height}p · {option.fps} кадр/с</span>
            <span class="rate">{formatBitrate(option.bitrate)}</span>
            {#if !fits}<span class="warn" title="Может не хватить скорости">тяжеловато</span>{/if}
          </label>
        {/each}
      </fieldset>

      {#if choice && !willRecord}
        <p class="warning" role="alert">
          При этом качестве сервер не сможет записать трансляцию: её потолок — {serverBudgetMbps} Мбит/с.
          Трансляция будет идти, но запись возможна только локальная.
        </p>
      {/if}

      <div class="row actions">
        <button type="button" class="ghost" onclick={onClose}>Отмена</button>
        <button type="button" class="primary" disabled={!choice} onclick={() => choice && onStart(choice)}>
          Начать демонстрацию
        </button>
      </div>
    {/if}
  </div>
</div>

<style>
  .p2p-quality { width: min(480px, 100%); max-height: 90dvh; overflow-y: auto; }
  h2 { margin: 0; font-size: 1.15rem; }
  .measure { display: flex; align-items: center; gap: 0.45rem; font-size: 0.9rem; }
  fieldset { border: 1px solid var(--border); border-radius: var(--radius-md); padding: 0.6rem; min-width: 0; }
  legend { padding: 0 0.3rem; font-weight: 600; }
  label { display: flex; align-items: center; gap: 0.5rem; padding: 0.25rem 0.35rem; border-radius: var(--radius-sm); }
  label.active { background: var(--surface-2); }
  .rate { margin-left: auto; font-variant-numeric: tabular-nums; color: var(--text-dim); font-size: 0.85rem; }
  .warn { color: var(--warning, #d9a441); font-size: 0.78rem; }
  .warning { color: var(--warning, #d9a441); }
  .actions { justify-content: flex-end; }
  p { margin: 0; }
</style>
