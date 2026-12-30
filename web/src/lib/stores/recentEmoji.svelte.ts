// Recently used conference reactions, kept in the account so they follow the
// person between devices. localStorage stays as a local cache: the list is
// usable before the settings arrive and offline. The raised hand is not stored
// here -- it is a state (raise/lower), pinned in the picker separately.
import { authStore } from './auth.svelte'

const LOCAL_KEY = 'frunicate:conference:recent-emoji'
const ACCOUNT_KEY = 'recentEmoji'
const LIMIT = 16

function sanitize(value: unknown): string[] {
  if (!Array.isArray(value)) return []
  const out: string[] = []
  for (const item of value) {
    if (typeof item !== 'string' || item === '' || item.length > 64) continue
    if (out.includes(item)) continue
    out.push(item)
    if (out.length >= LIMIT) break
  }
  return out
}

function load(): string[] {
  try {
    return sanitize(JSON.parse(localStorage.getItem(LOCAL_KEY) ?? '[]'))
  } catch {
    return []
  }
}

function saveLocal(items: string[]) {
  try {
    localStorage.setItem(LOCAL_KEY, JSON.stringify(items))
  } catch {
    // Storage is optional; the account copy is the durable one.
  }
}

class RecentEmojiStore {
  items = $state<string[]>(load())

  /** Called when the account's settings arrive, like mediaSettings does. */
  applyFromAccount(raw: Record<string, unknown>) {
    const fromAccount = sanitize(raw[ACCOUNT_KEY])
    if (fromAccount.length === 0 && this.items.length > 0) {
      // Before this lived in the account the list was local only: push the
      // existing one up instead of silently wiping it.
      this.sync(this.items)
      return
    }
    this.items = fromAccount
    saveLocal(fromAccount)
  }

  push(emoji: string) {
    const next = sanitize([emoji, ...this.items])
    this.items = next
    saveLocal(next)
    this.sync(next)
  }

  private sync(items: string[]) {
    void authStore.updateSettings({ ...(authStore.user?.settings ?? {}), [ACCOUNT_KEY]: items })
  }
}

export const recentEmoji = new RecentEmojiStore()
