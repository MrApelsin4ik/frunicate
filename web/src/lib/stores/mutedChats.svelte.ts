import { api, type ChatSummary } from '../api/client'
import { authStore } from './auth.svelte'

const LEGACY_KEY = 'p2pcalls:muted-chats'
const MIGRATION_ACCOUNT = 'p2pcalls:muted-chats-account'

class MutedChats {
  private mutes = $state<Record<number, number>>({})
  private clock = $state(Date.now())
  private expiryTimer: ReturnType<typeof setTimeout> | undefined
  private migrating = false

  private scheduleExpiry() {
    clearTimeout(this.expiryTimer)
    this.clock = Date.now()
    let next = Infinity
    for (const until of Object.values(this.mutes)) {
      if (until > this.clock) next = Math.min(next, until)
    }
    if (Number.isFinite(next)) {
      this.expiryTimer = setTimeout(() => this.scheduleExpiry(), Math.min(next - this.clock, 2_147_483_647))
    }
  }

  isMuted(chatId: number): boolean {
    const until = this.mutes[chatId] ?? 0
    return until === -1 || until > Math.max(this.clock, Date.now())
  }

  async mute(chatId: number, durationMs: number | null) {
    await this.save(chatId, durationMs == null ? -1 : Date.now() + durationMs)
  }

  async unmute(chatId: number) {
    await this.save(chatId, 0)
  }

  async toggle(chatId: number) {
    if (this.isMuted(chatId)) await this.unmute(chatId)
    else await this.mute(chatId, null)
  }

  private async save(chatId: number, until: number, importing = false) {
    const username = authStore.user?.username
    const result = await api.chats.setMuted(chatId, until, importing)
    if (username && authStore.user?.username === username) this.apply(chatId, result.mutedUntil)
  }

  apply(chatId: number, until: number) {
    if (until === 0) delete this.mutes[chatId]
    else this.mutes[chatId] = until
    this.scheduleExpiry()
  }

  hydrate(username: string, chats: ChatSummary[]) {
    this.mutes = Object.fromEntries(chats.flatMap((chat) => chat.mutedUntil ? [[chat.id, chat.mutedUntil]] : []))
    this.scheduleExpiry()
    void this.importDeviceMutes(username, chats)
  }

  reset() {
    this.mutes = {}
    this.scheduleExpiry()
  }

  private async importDeviceMutes(username: string, chats: ChatSummary[]) {
    if (this.migrating) return
    this.migrating = true
    try {
      const raw = localStorage.getItem(LEGACY_KEY)
      if (!raw) return
      const owner = localStorage.getItem(MIGRATION_ACCOUNT)
      if (owner && owner !== username) return
      const legacy = JSON.parse(raw)
      if (!legacy || typeof legacy !== 'object') return
      const entries = Array.isArray(legacy)
        ? Object.fromEntries(legacy.filter((id) => typeof id === 'number').map((id) => [id, null]))
        : legacy
      localStorage.setItem(MIGRATION_ACCOUNT, username)
      for (const chat of chats) {
        if (authStore.user?.username !== username) return
        if (chat.mutedUntil != null || !Object.hasOwn(entries, chat.id)) continue
        const until = entries[chat.id]
        if (until === null) await this.save(chat.id, -1, true)
        else if (Number.isSafeInteger(until) && until > Date.now()) await this.save(chat.id, until, true)
      }
      localStorage.removeItem(LEGACY_KEY)
      localStorage.removeItem(MIGRATION_ACCOUNT)
    } catch {
      // Retry storage or network failures when the account next loads its chat list.
    } finally {
      this.migrating = false
    }
  }
}

export const mutedChats = new MutedChats()
