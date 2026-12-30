// "Delete for me only" (F): device-local hiding, not a server concept at
// all -- the server's DeleteMessage is a single hard delete that removes
// the row for everyone (only the sender can call it), so there's no
// existing per-user "hidden" state to build on. This mirrors the pattern
// already used for other per-device preferences (contactOverrides,
// chatAppearance): plain localStorage, no server sync, works for whoever's
// device it is regardless of whether they're the sender or recipient.
const HIDDEN_KEY = 'p2pcalls:hidden-message-ids'
const CLEARED_KEY = 'p2pcalls:cleared-before'

function loadHidden(): Set<number> {
  try {
    const raw = JSON.parse(localStorage.getItem(HIDDEN_KEY) || '[]')
    return new Set(Array.isArray(raw) ? raw : [])
  } catch {
    return new Set()
  }
}

function loadCleared(): Record<number, number> {
  try {
    const raw = JSON.parse(localStorage.getItem(CLEARED_KEY) || '{}')
    return raw && typeof raw === 'object' ? raw : {}
  } catch {
    return {}
  }
}

class MessageVisibility {
  hiddenMessageIds = $state<Set<number>>(loadHidden())
  // chatId -> epoch seconds; a message created at or before this is hidden,
  // same idea as the server's own clear-chat but local-only.
  clearedBefore = $state<Record<number, number>>(loadCleared())

  hideMessages(ids: number[]) {
    const next = new Set(this.hiddenMessageIds)
    for (const id of ids) next.add(id)
    this.hiddenMessageIds = next
    localStorage.setItem(HIDDEN_KEY, JSON.stringify([...next]))
  }

  clearChatForMe(chatId: number, uptoEpochSeconds: number) {
    const next = { ...this.clearedBefore, [chatId]: uptoEpochSeconds }
    this.clearedBefore = next
    localStorage.setItem(CLEARED_KEY, JSON.stringify(next))
  }

  isHidden(chatId: number, messageId: number, createdAtIso: string): boolean {
    if (this.hiddenMessageIds.has(messageId)) return true
    const cutoff = this.clearedBefore[chatId]
    if (cutoff == null) return false
    return new Date(createdAtIso).getTime() / 1000 <= cutoff
  }
}

export const messageVisibility = new MessageVisibility()
