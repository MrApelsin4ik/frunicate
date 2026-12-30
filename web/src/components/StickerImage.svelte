<script lang="ts">
  import type { AnimationItem } from 'lottie-web'
  import { animatedStickerMime, readStickerAnimation } from '../lib/stickerAnimation'

  let { src, mime, label }: { src: string; mime: string; label: string } = $props()
  let container = $state<HTMLSpanElement>()
  let failed = $state(false)

  $effect(() => {
    if (!container || mime !== animatedStickerMime) return
    const target = container
    const url = src
    const task = new AbortController()
    const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)').matches
    let item: AnimationItem | undefined
    let started = false
    let visible = false
    failed = false

    async function load() {
      try {
        const response = await fetch(url, { signal: task.signal })
        if (!response.ok) throw new Error('Стикер недоступен')
        const data = await readStickerAnimation(await response.blob())
        const { default: lottie } = await import('lottie-web/build/player/lottie_light_canvas')
        if (task.signal.aborted) return
        const rendererSettings = { runExpressions: false, preserveAspectRatio: 'xMidYMid meet' }
        item = lottie.loadAnimation({
          container: target, animationData: data, renderer: 'canvas', loop: true,
          autoplay: visible && !reducedMotion,
          rendererSettings,
        })
        item.addEventListener('data_failed', () => { if (!task.signal.aborted) failed = true })
      } catch {
        if (!task.signal.aborted) failed = true
      }
    }
    const observer = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting
      if (visible && !started) {
        started = true
        void load()
      } else if (visible && !reducedMotion) {
        item?.play()
      } else {
        item?.pause()
      }
    })
    observer.observe(target)
    return () => {
      observer.disconnect()
      task.abort()
      item?.destroy()
    }
  })
</script>

{#if mime === animatedStickerMime}
  <span class="sticker-animation" bind:this={container} role="img" aria-label={label}>
    {#if failed}<span class="unavailable">Стикер недоступен</span>{/if}
  </span>
{:else}
  <img {src} alt={label} loading="lazy" />
{/if}

<style>
  img, .sticker-animation { display: block; width: 100%; height: 100%; object-fit: contain; }
  .sticker-animation { position: relative; }
  .sticker-animation :global(canvas) { display: block; }
  .unavailable { position: absolute; inset: 0; display: grid; place-content: center; font-size: 0.7rem; }
</style>
