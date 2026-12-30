<script lang="ts">
  import { fixWebmDuration } from '@fix-webm-duration/fix'
  import Icon from './Icon.svelte'

  let { file, onSave, onClose }: { file: File; onSave: (file: File) => void; onClose: () => void } = $props()

  let video: HTMLVideoElement | undefined = $state()
  let source = $state('')
  let duration = $state(0)
  let start = $state(0)
  let end = $state(0)
  let brightness = $state(100)
  let contrast = $state(100)
  let saturation = $state(100)
  let progress = $state<number>()
  let error = $state('')
  let exportTask: AbortController | undefined
  const adjustment = $derived(`brightness(${brightness}%) contrast(${contrast}%) saturate(${saturation}%)`)
  const clipLength = $derived(end - start)
  const minClipSeconds = 0.25

  $effect(() => {
    const url = URL.createObjectURL(file)
    source = url
    return () => {
      exportTask?.abort()
      URL.revokeObjectURL(url)
    }
  })

  function updateDuration() {
    if (!video || duration || !Number.isFinite(video.duration) || !video.duration) return
    duration = video.duration
    end = duration
  }

  function loaded() {
    if (!video) return
    if (video.duration === Infinity) {
      // Some recordings do not include a duration in the container header.
      video.currentTime = Number.MAX_SAFE_INTEGER
    } else {
      updateDuration()
    }
  }

  function seekOnChange(value: number, edge: 'start' | 'end') {
    if (!video || !Number.isFinite(value)) return
    if (edge === 'start') start = Math.max(0, Math.min(value, end - minClipSeconds))
    else end = Math.min(duration, Math.max(start + minClipSeconds, value))
    video.pause()
    video.currentTime = edge === 'start' ? start : end
  }

  function previewClip() {
    if (!video) return
    video.currentTime = start
    void video.play().catch(() => (error = 'Не удалось показать фрагмент'))
  }

  async function apply() {
    if (!video || progress !== undefined || clipLength < minClipSeconds) return
    if (start === 0 && end === duration && brightness === 100 && contrast === 100 && saturation === 100) {
      onClose()
      return
    }
    video.pause()
    error = ''
    progress = 0
    const task = new AbortController()
    exportTask = task
    const canvas = document.createElement('canvas')
    const input = document.createElement('video')
    input.playsInline = true
    const scale = Math.min(1, 1280 / Math.max(video.videoHeight, video.videoWidth))
    canvas.width = Math.max(2, Math.round(video.videoWidth * scale / 2) * 2)
    canvas.height = Math.max(2, Math.round(video.videoHeight * scale / 2) * 2)
    const ctx = canvas.getContext('2d')
    let audio: AudioContext | undefined
    let stream: MediaStream | undefined
    let recorder: MediaRecorder | undefined
    let frame = 0
    let recordingDuration = 0
    const onVisibilityChange = () => {
      if (!document.hidden) return
      error = 'Экспорт прерван. Оставьте вкладку открытой и повторите.'
      task.abort()
    }
    document.addEventListener('visibilitychange', onVisibilityChange)

    try {
      if (!ctx || !canvas.captureStream || typeof MediaRecorder === 'undefined' || typeof AudioContext === 'undefined') {
        throw new Error('Этот браузер не поддерживает экспорт видео')
      }
      if (!('filter' in ctx) && (brightness !== 100 || contrast !== 100 || saturation !== 100)) {
        throw new Error('Этот браузер не поддерживает экспорт цветокоррекции')
      }
      ctx.filter = adjustment
      audio = new AudioContext()
      const audioTrack = audio.createMediaStreamDestination()
      audio.createMediaElementSource(input).connect(audioTrack)
      await audio.resume()
      await new Promise<void>((resolve, reject) => {
        const fail = () => reject(new Error('Не удалось загрузить видео для экспорта'))
        const abort = () => reject(task.signal.reason)
        task.signal.addEventListener('abort', abort, { once: true })
        input.addEventListener('error', fail, { once: true })
        input.addEventListener('loadeddata', () => {
          if (start > 0) {
            input.addEventListener('seeked', () => resolve(), { once: true })
            input.currentTime = start
          } else {
            resolve()
          }
        }, { once: true })
        input.src = source
      })
      task.signal.throwIfAborted()
      ctx.drawImage(input, 0, 0, canvas.width, canvas.height)
      stream = canvas.captureStream(30)
      for (const track of audioTrack.stream.getAudioTracks()) stream.addTrack(track)
      const mimeType = ['video/webm;codecs=vp8,opus', 'video/mp4', 'video/webm']
        .find((mime) => MediaRecorder.isTypeSupported(mime))
      if (!mimeType) throw new Error('Нет доступного формата экспорта видео')
      const recording = new MediaRecorder(stream, { mimeType, videoBitsPerSecond: 2_500_000 })
      recorder = recording
      const chunks: Blob[] = []
      const result = new Promise<Blob>((resolve, reject) => {
        task.signal.addEventListener('abort', () => reject(task.signal.reason), { once: true })
        recording.ondataavailable = (event) => {
          if (event.data.size) chunks.push(event.data)
        }
        recording.onerror = () => reject(new Error('Не удалось закодировать видео'))
        recording.onstop = () => resolve(new Blob(chunks, { type: recording.mimeType }))
        input.onerror = () => reject(new Error('Не удалось прочитать фрагмент'))
      })
      void result.catch(() => {})
      const startedAt = performance.now()
      function drawFrame() {
        if (!ctx || recording.state !== 'recording') return
        progress = Math.min(1, Math.max(0, (input.currentTime - start) / clipLength))
        if (input.currentTime >= end || input.ended) {
          input.pause()
          recordingDuration = performance.now() - startedAt
          recording.stop()
          return
        }
        ctx.drawImage(input, 0, 0, canvas.width, canvas.height)
        frame = requestAnimationFrame(drawFrame)
      }
      recording.start()
      await input.play()
      drawFrame()
      const raw = await result
      const output = raw.type.startsWith('video/webm')
        ? await fixWebmDuration(raw, recordingDuration, { logger: false }) : raw
      task.signal.throwIfAborted()
      if (!output.size) throw new Error('Не удалось сохранить видео')
      const ext = output.type.startsWith('video/mp4') ? 'mp4' : 'webm'
      onSave(new File([output], file.name.replace(/\.\w+$/, '') + '-edited.' + ext, { type: 'video/' + ext }))
      onClose()
    } catch (err) {
      if (!task.signal.aborted) error = err instanceof Error ? err.message : 'Не удалось сохранить видео'
    } finally {
      document.removeEventListener('visibilitychange', onVisibilityChange)
      task.abort()
      cancelAnimationFrame(frame)
      if (recorder?.state === 'recording') recorder.stop()
      input.pause()
      input.removeAttribute('src')
      input.load()
      stream?.getTracks().forEach((track) => track.stop())
      if (audio) void audio.close().catch(() => {})
      progress = undefined
      exportTask = undefined
    }
  }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && onClose()} />

<div class="modal-overlay" role="presentation" onclick={(event) => { if (event.currentTarget === event.target) onClose() }}>
  <div class="card stack video-editor" role="dialog" aria-modal="true" aria-labelledby="video-editor-title">
    <div class="row header">
      <h2 id="video-editor-title">Редактировать видео</h2>
      <button type="button" class="icon-btn ghost" aria-label="Закрыть" onclick={onClose}>
        <Icon name="x" size={18} />
      </button>
    </div>
    <!-- svelte-ignore a11y_media_has_caption -->
    <video bind:this={video} src={source} playsinline controls preload="auto"
      style:filter={adjustment} onloadedmetadata={loaded}
      onseeked={updateDuration} ondurationchange={updateDuration}
      onerror={() => (error = 'Не удалось открыть видео')}
      ontimeupdate={() => { if (video && video.currentTime >= end && end > 0) video.pause() }}></video>
    <fieldset disabled={progress !== undefined || duration < minClipSeconds}>
      <div class="trim">
        <label>Начало, с <input type="number" min="0" max={Math.max(0, end - minClipSeconds)} step="0.05"
          value={start} onchange={(event) => seekOnChange(event.currentTarget.valueAsNumber, 'start')} /></label>
        <label>Конец, с <input type="number" min={start + minClipSeconds} max={duration} step="0.05"
          value={Number(end.toFixed(3))} onchange={(event) => seekOnChange(event.currentTarget.valueAsNumber, 'end')} /></label>
        <button type="button" onclick={previewClip}>Смотреть отрезок</button>
      </div>
      <label>Яркость <input type="range" min="25" max="200" bind:value={brightness} /></label>
      <label>Контраст <input type="range" min="25" max="200" bind:value={contrast} /></label>
      <label>Насыщенность <input type="range" min="0" max="200" bind:value={saturation} /></label>
    </fieldset>
    {#if progress !== undefined}
      <progress max="1" value={progress} aria-label="Экспорт видео"></progress>
      <p class="muted" role="status">Экспорт видео… Оставьте окно открытым.</p>
    {/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <div class="row actions">
      <button type="button" onclick={onClose}>Отмена</button>
      <button type="button" class="primary" onclick={apply} disabled={progress !== undefined || clipLength < minClipSeconds}>Применить</button>
    </div>
  </div>
</div>

<style>
  .video-editor { width: min(560px, 94vw); max-height: 94dvh; overflow: auto; }
  .header { justify-content: space-between; }
  .header h2 { margin: 0; }
  video { width: 100%; max-height: 39dvh; background: black; border-radius: var(--radius); }
  fieldset { border: 0; margin: 0; padding: 0; display: grid; gap: 0.45rem; }
  label { display: grid; gap: 0.2rem; }
  .trim { display: grid; grid-template-columns: 1fr 1fr auto; align-items: end; gap: 0.45rem; }
  .trim input { width: 100%; min-width: 0; }
  .actions { justify-content: flex-end; }
</style>
