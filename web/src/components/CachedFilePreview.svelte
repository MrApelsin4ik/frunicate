<script lang="ts">
  import { androidChatCache, type CachedFile } from '../lib/androidChatCache'
  import Icon from './Icon.svelte'

  let { file }: { file: CachedFile } = $props()
  let url = $state<string>()

  $effect(() => {
    const { id, kind } = file
    if (kind !== 'photo' && kind !== 'video') return
    let objectUrl: string | undefined
    let active = true
    void androidChatCache.preview(id).then(blob => {
      if (blob && active) url = objectUrl = URL.createObjectURL(blob)
    })
    return () => {
      active = false
      if (objectUrl) URL.revokeObjectURL(objectUrl)
      url = undefined
    }
  })
</script>

<span class="preview" aria-hidden="true">
  {#if url && file.kind === 'photo'}
    <img src={url} alt="" loading="lazy" />
  {:else if url && file.kind === 'video'}
    <!-- svelte-ignore a11y_media_has_caption (Silent thumbnail.) -->
    <video src={url + '#t=0.1'} preload="metadata" muted playsinline></video>
  {:else}
    <Icon name={file.kind === 'video' ? 'camera' : file.kind === 'audio' ? 'volume' :
      file.kind === 'photo' || file.kind === 'sticker' ? 'image' : 'file'} size={20} />
  {/if}
</span>

<style>
  .preview {
    flex: none;
    display: grid;
    place-items: center;
    overflow: hidden;
    width: 42px;
    height: 42px;
    border-radius: 9px;
    background: var(--surface-2);
    color: var(--accent);
  }
  img, video { width: 100%; height: 100%; object-fit: cover; }
</style>
