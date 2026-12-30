<script lang="ts">
  import { chatStore, type FileEnvelope } from '../lib/stores/chat.svelte'
  import Icon from './Icon.svelte'
  import { contourClipPath } from '../lib/media/videoContour'

  let { chatId, file }: { chatId: number; file: FileEnvelope | undefined } = $props()
  let src = $state<string>()
  let loaded = $state(false)
  const clip = $derived(contourClipPath(file?.contour))

  $effect(() => {
    if (!file || chatId < 0) return
    const pending = chatStore.downloadFile(chatId, file)
    let disposed = false
    let url: string | undefined
    src = undefined
    loaded = false
    void pending.then((blob) => {
      if (disposed) return
      url = URL.createObjectURL(blob)
      src = url
    }).catch(() => {})
    return () => {
      disposed = true
      if (url) URL.revokeObjectURL(url)
    }
  })
</script>

<span class="video-thumbnail" style:clip-path={clip} class:custom-contour={!!clip} aria-hidden="true">
  {#if !loaded}<Icon name="camera" size={16} />{/if}
  {#if src}
    <!-- svelte-ignore a11y_media_has_caption -->
    <video {src} muted playsinline preload="auto" class:loaded onloadeddata={() => (loaded = true)}></video>
  {/if}
</span>

<style>
  .video-thumbnail {
    position: relative;
    display: grid;
    place-items: center;
    flex: none;
    width: 2.25rem;
    aspect-ratio: 1;
    overflow: hidden;
    border-radius: 50%;
    background: var(--surface-3);
  }
  .custom-contour { border-radius: 0; }
  video {
    position: absolute;
    width: 100%;
    height: 100%;
    object-fit: cover;
    visibility: hidden;
  }
  video.loaded { visibility: visible; }
</style>
