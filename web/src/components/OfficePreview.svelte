<script lang="ts">
  import { onDestroy, onMount } from 'svelte'
  import { renderMarkdown } from '../lib/markdown'

  let { blob, kind }: { blob: Blob; kind: 'pdf' | 'text' | 'markdown' | 'docx' } = $props()

  let textContent = $state('')
  let htmlContent = $state('')
  let pdfUrl = $state('')
  let loading = $state(true)
  let error = $state('')

  onMount(async () => {
    try {
      if (kind === 'pdf') {
        if (!/^%PDF-[0-9]\.[0-9]/.test(await blob.slice(0, 8).text())) throw new Error('Invalid PDF')
        pdfUrl = URL.createObjectURL(blob.slice(0, blob.size, 'application/pdf'))
      } else if (kind === 'text') {
        textContent = await blob.text()
      } else if (kind === 'markdown') {
        htmlContent = renderMarkdown(await blob.text())
      } else if (kind === 'docx') {
        const mammoth = await import('mammoth')
        const arrayBuffer = await blob.arrayBuffer()
        const result = await mammoth.extractRawText({ arrayBuffer })
        textContent = result.value
      }
    } catch {
      error = 'Не удалось открыть предпросмотр'
    } finally {
      loading = false
    }
  })

  onDestroy(() => {
    if (pdfUrl) URL.revokeObjectURL(pdfUrl)
  })
</script>

<div class="office-preview" class:pdf={kind === 'pdf'}>
  {#if loading}
    <p class="hint">Открываем документ…</p>
  {:else if error}
    <p class="error">{error}</p>
  {:else if kind === 'pdf'}
    <iframe src={pdfUrl} title="Просмотр PDF" sandbox=""></iframe>
  {:else if kind === 'text' || kind === 'docx'}
    <pre class="office-text">{textContent}</pre>
  {:else if kind === 'markdown'}
    <div class="office-doc">{@html htmlContent}</div>
  {/if}
</div>

<style>
  .office-preview {
    width: min(28rem, 80vw);
    max-height: 22rem;
    overflow: auto;
    background: var(--surface-3);
    border-radius: var(--radius-sm);
    padding: var(--space-2);
  }
  .office-preview.pdf {
    padding: 0;
  }
  .office-preview.pdf iframe {
    width: 100%;
    height: 22rem;
    border: none;
    display: block;
    border-radius: var(--radius-sm);
  }
  .office-text {
    white-space: pre-wrap;
    word-break: break-word;
    font-family: ui-monospace, monospace;
    font-size: 0.85rem;
    margin: 0;
  }
  .office-doc {
    font-size: 0.9rem;
    line-height: 1.5;
  }
</style>
