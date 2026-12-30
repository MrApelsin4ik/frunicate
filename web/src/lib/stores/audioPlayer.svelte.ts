// Single global <audio> element shared by every voice message / audio
// attachment in the app (H3's "persistent audio player") -- playback
// keeps going across navigation (switching chats, opening the profile
// viewer's audio tab, etc.) because it lives here instead of inside
// whichever bubble happens to be mounted. Only one track plays at a time.
import { chatStore, type FileEnvelope } from './chat.svelte'

export interface AudioTrackInfo {
  key: string
  title: string
  subtitle?: string
}

class AudioPlayerStore {
  track = $state<AudioTrackInfo | undefined>(undefined)
  playing = $state(false)
  loading = $state(false)
  currentTime = $state(0)
  duration = $state(0)

  private el: HTMLAudioElement | undefined
  private blobUrl: string | undefined

  private ensureEl(): HTMLAudioElement {
    if (this.el) return this.el
    const el = new Audio()
    el.addEventListener('timeupdate', () => (this.currentTime = el.currentTime))
    el.addEventListener('loadedmetadata', () => (this.duration = el.duration || 0))
    el.addEventListener('play', () => (this.playing = true))
    el.addEventListener('pause', () => (this.playing = false))
    el.addEventListener('ended', () => {
      this.playing = false
      this.currentTime = 0
    })
    this.el = el
    return el
  }

  isActive(chatId: number, file: FileEnvelope): boolean {
    return this.track?.key === `${chatId}:${file.attachmentId}`
  }

  /** Plays `file` from `chatId`, downloading (and decrypting, for secret
   * chats) it first unless it's already the current track. */
  async play(chatId: number, file: FileEnvelope, title: string, subtitle?: string) {
    const key = `${chatId}:${file.attachmentId}`
    const el = this.ensureEl()
    if (this.track?.key === key) {
      void el.play()
      return
    }
    this.loading = true
    this.track = { key, title, subtitle }
    this.playing = false
    this.currentTime = 0
    this.duration = file.duration ?? 0
    try {
      const blob = await chatStore.downloadFile(chatId, file)
      if (this.track?.key !== key) return // superseded while downloading
      if (this.blobUrl) URL.revokeObjectURL(this.blobUrl)
      this.blobUrl = URL.createObjectURL(blob)
      el.src = this.blobUrl
      await el.play()
    } finally {
      this.loading = false
    }
  }

  toggle() {
    if (!this.el) return
    if (this.el.paused) void this.el.play()
    else this.el.pause()
  }

  seek(time: number) {
    if (this.el) this.el.currentTime = time
  }

  close() {
    if (this.el) {
      this.el.pause()
      this.el.removeAttribute('src')
    }
    if (this.blobUrl) {
      URL.revokeObjectURL(this.blobUrl)
      this.blobUrl = undefined
    }
    this.track = undefined
    this.playing = false
    this.loading = false
    this.currentTime = 0
    this.duration = 0
  }
}

export const audioPlayerStore = new AudioPlayerStore()
