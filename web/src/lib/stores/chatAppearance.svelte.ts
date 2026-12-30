// Per-device chat appearance preferences -- accent color, message font
// size, and chat background. Deliberately not synced through /api/me/settings
// (like notificationPrefs/chatPrefs): these are display preferences for this
// browser, not account data. There's no light/dark theme toggle here -- the
// app only has one (dark) palette; this covers the customization that's
// safe to layer on top of it (accent hue, background, text size) without
// redesigning every component's contrast assumptions for a second palette.
const ACCENT_KEY = 'p2pcalls:appearance-accent'
const FONT_SIZE_KEY = 'p2pcalls:appearance-font-size'
const BACKGROUND_KEY = 'p2pcalls:appearance-background'
const CUSTOM_IMAGE_KEY = 'p2pcalls:appearance-custom-image'
const PER_CHAT_BACKGROUND_KEY = 'p2pcalls:appearance-per-chat-background'
const PER_CHAT_CUSTOM_IMAGE_KEY = 'p2pcalls:appearance-per-chat-custom-image'

export type FontSize = 'small' | 'medium' | 'large'
export type ChatBackground = 'none' | 'dots' | 'waves' | 'grid' | 'custom'

export const ACCENT_PRESETS = [
  { name: 'Синий', value: '#4f8cff' },
  { name: 'Фиолетовый', value: '#a06bff' },
  { name: 'Розовый', value: '#ff6ba8' },
  { name: 'Оранжевый', value: '#ff9a4f' },
  { name: 'Зелёный', value: '#3ecf6c' },
  { name: 'Бирюзовый', value: '#3ecfc9' },
]

const FONT_SIZE_PX: Record<FontSize, string> = {
  small: '0.85rem',
  medium: '0.95rem',
  large: '1.1rem',
}

function hexToRgb(hex: string): [number, number, number] {
  const n = parseInt(hex.replace('#', ''), 16)
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
}

function rgbToHex(r: number, g: number, b: number): string {
  const clamp = (v: number) => Math.max(0, Math.min(255, Math.round(v)))
  return '#' + [clamp(r), clamp(g), clamp(b)].map((v) => v.toString(16).padStart(2, '0')).join('')
}

function mix(hex: string, target: [number, number, number], amount: number): string {
  const [r, g, b] = hexToRgb(hex)
  return rgbToHex(r + (target[0] - r) * amount, g + (target[1] - g) * amount, b + (target[2] - b) * amount)
}

class ChatAppearance {
  accent = $state(localStorage.getItem(ACCENT_KEY) || ACCENT_PRESETS[0].value)
  fontSize = $state<FontSize>((localStorage.getItem(FONT_SIZE_KEY) as FontSize) || 'medium')
  background = $state<ChatBackground>((localStorage.getItem(BACKGROUND_KEY) as ChatBackground) || 'none')
  // AH: global default background's own custom image (distinct from any
  // per-chat one in perChatCustomImage below) -- device-local, same as
  // every other custom image here (no server column for a base64 blob).
  customImage = $state<string | undefined>(localStorage.getItem(CUSTOM_IMAGE_KEY) || undefined)

  /** Call once at app boot -- pushes the persisted values onto :root as CSS
   * custom properties (see app.css, which reads --accent/--accent-bright/
   * --accent-dim/--message-font-size everywhere it needs them). */
  apply() {
    const root = document.documentElement.style
    root.setProperty('--accent', this.accent)
    root.setProperty('--accent-bright', mix(this.accent, [255, 255, 255], 0.28))
    root.setProperty('--accent-dim', mix(this.accent, [0, 0, 0], 0.35))
    root.setProperty('--message-font-size', FONT_SIZE_PX[this.fontSize])
  }

  setAccent(hex: string) {
    this.accent = hex
    localStorage.setItem(ACCENT_KEY, hex)
    this.apply()
  }

  setFontSize(size: FontSize) {
    this.fontSize = size
    localStorage.setItem(FONT_SIZE_KEY, size)
    this.apply()
  }

  setBackground(bg: ChatBackground) {
    this.background = bg
    localStorage.setItem(BACKGROUND_KEY, bg)
    if (bg !== 'custom') this.setCustomImage(undefined)
  }

  setCustomImage(dataUrl: string | undefined) {
    this.customImage = dataUrl
    if (dataUrl) localStorage.setItem(CUSTOM_IMAGE_KEY, dataUrl)
    else localStorage.removeItem(CUSTOM_IMAGE_KEY)
  }

  // ---- per-chat background: "for me only" (local) vs shared (see
  // chatStore.setChatBackground for the server-synced version) ----
  perChatBackground = $state<Record<number, ChatBackground>>(
    JSON.parse(localStorage.getItem(PER_CHAT_BACKGROUND_KEY) || '{}'),
  )

  setChatBackgroundLocal(chatId: number, bg: ChatBackground | undefined) {
    const next = { ...this.perChatBackground }
    if (bg) next[chatId] = bg
    else delete next[chatId]
    this.perChatBackground = next
    localStorage.setItem(PER_CHAT_BACKGROUND_KEY, JSON.stringify(next))
    if (bg !== 'custom') this.setChatCustomImage(chatId, undefined)
  }

  /** Uploaded background image (Q) -- device-local only, like the contact
   * avatar override: there's no server storage for this (the chat's shared
   * `background` column is meant for the small preset-name strings, not a
   * base64 image blob), so a custom image is always "for me only" -- it
   * can't be the chat's server-synced shared background. */
  perChatCustomImage = $state<Record<number, string>>(
    JSON.parse(localStorage.getItem(PER_CHAT_CUSTOM_IMAGE_KEY) || '{}'),
  )

  setChatCustomImage(chatId: number, dataUrl: string | undefined) {
    const next = { ...this.perChatCustomImage }
    if (dataUrl) next[chatId] = dataUrl
    else delete next[chatId]
    this.perChatCustomImage = next
    localStorage.setItem(PER_CHAT_CUSTOM_IMAGE_KEY, JSON.stringify(next))
  }

  /** Resolution order: this device's "for me only" override, then the
   * chat's shared background (set by any member), then this device's
   * global default. */
  effectiveBackground(chatId: number, sharedBackground?: string): ChatBackground {
    const local = this.perChatBackground[chatId]
    if (local) return local
    if (sharedBackground) return sharedBackground as ChatBackground
    return this.background
  }

  effectiveCustomImage(chatId: number, sharedBackground?: string): string | undefined {
    if (this.perChatCustomImage[chatId]) return this.perChatCustomImage[chatId]
    return this.effectiveBackground(chatId, sharedBackground) === 'custom' ? this.customImage : undefined
  }
}

export const chatAppearance = new ChatAppearance()
