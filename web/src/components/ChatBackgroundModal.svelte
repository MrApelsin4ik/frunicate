<script lang="ts">
  // Q built this for per-chat backgrounds; AH reuses the exact same modal
  // for the global default background in Settings -- same preview tiles +
  // custom-image upload, just without the "only for me" scope toggle
  // (there's no "shared" concept for a device-wide default).
  import type { ChatBackground } from '../lib/stores/chatAppearance.svelte'
  import Icon from './Icon.svelte'

  let {
    current,
    customImage,
    scopeToggle,
    onSelectPreset,
    onUploadImage,
    onClose,
  }: {
    current: ChatBackground
    customImage?: string
    scopeToggle?: { checked: boolean; onChange: (value: boolean) => void }
    onSelectPreset: (value: ChatBackground) => void
    onUploadImage: (file: File) => void
    onClose: () => void
  } = $props()

  const PRESETS: { value: ChatBackground; label: string }[] = [
    { value: 'none', label: 'Без фона' },
    { value: 'dots', label: 'Точки' },
    { value: 'grid', label: 'Сетка' },
    { value: 'waves', label: 'Узор' },
  ]

  function onFile(e: Event) {
    const file = (e.target as HTMLInputElement).files?.[0]
    if (file) onUploadImage(file)
  }
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && onClose()} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="modal-overlay" onclick={(e) => { if (e.target === e.currentTarget) onClose() }}>
  <div class="modal">
    <div class="row">
      <h2>Фон чата</h2>
      <button type="button" class="icon-btn ghost" onclick={onClose} aria-label="Закрыть">
        <Icon name="x" size={16} />
      </button>
    </div>
    <div class="background-preset-grid">
      {#each PRESETS as p (p.value)}
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div class="background-preset-tile" class:active={current === p.value} role="button" tabindex="0" onclick={() => onSelectPreset(p.value)}>
          <div class="background-preset-preview chat-bg-{p.value}"></div>
          <span>{p.label}</span>
        </div>
      {/each}
      <div class="background-preset-tile" class:active={current === 'custom'}>
        <label class="background-preset-preview background-preset-upload" style={customImage ? `background-image: url(${customImage})` : undefined}>
          {#if !customImage}<Icon name="upload" size={18} />{/if}
          <input type="file" accept="image/*" onchange={onFile} hidden />
        </label>
        <span>Своё изображение</span>
      </div>
    </div>
    {#if scopeToggle}
      <label class="row background-scope-row">
        <span>Только для меня</span>
        <input type="checkbox" checked={scopeToggle.checked} onchange={(e) => scopeToggle!.onChange((e.target as HTMLInputElement).checked)} />
      </label>
    {/if}
  </div>
</div>

<style>
  .chat-bg-dots {
    background-image: radial-gradient(color-mix(in srgb, var(--accent) 25%, transparent) 1.5px, transparent 1.5px);
    background-size: 22px 22px;
  }
  .chat-bg-grid {
    background-image:
      linear-gradient(color-mix(in srgb, var(--accent) 12%, transparent) 1px, transparent 1px),
      linear-gradient(90deg, color-mix(in srgb, var(--accent) 12%, transparent) 1px, transparent 1px);
    background-size: 28px 28px;
  }
  .chat-bg-waves {
    background-image: repeating-radial-gradient(
      circle at 0 0,
      transparent 0,
      color-mix(in srgb, var(--accent) 8%, transparent) 40px
    );
    background-size: 56px 56px;
  }
  .background-preset-grid {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: var(--space-2);
  }
  .background-preset-tile {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.3rem;
    font-size: 0.75rem;
    color: var(--text-dim);
    cursor: pointer;
  }
  .background-preset-preview {
    width: 100%;
    aspect-ratio: 1;
    border-radius: var(--radius-sm);
    background-color: var(--surface-2);
    border: 2px solid var(--border);
  }
  .background-preset-tile.active .background-preset-preview {
    border-color: var(--accent-bright);
  }
  .background-preset-upload {
    display: flex;
    align-items: center;
    justify-content: center;
    background-size: cover;
    background-position: center;
    cursor: pointer;
  }
</style>
