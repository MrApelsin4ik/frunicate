// Global fullscreen media preview -- opened by clicking a photo/video
// wherever it's shown (album grid, single attachment), regardless of how
// cropped the inline thumbnail is (album-grid tiles use object-fit:cover).
export interface LightboxMedia {
  url: string
  kind: 'image' | 'video'
  alt?: string
  onSendDrawing?: (file: File) => Promise<void>
}

class LightboxStore {
  active = $state<LightboxMedia | undefined>(undefined)

  open(media: LightboxMedia) {
    this.active = media
  }

  close() {
    this.active = undefined
  }
}

export const lightboxStore = new LightboxStore()
