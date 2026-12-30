// Tracks who's currently online, keyed by username. Seeded from the
// `online` field the server already attaches to contacts/chat peers (so the
// UI doesn't have to wait for a WS event to know who's online right after
// load -- see PHASE-I online-status spec point 5), then kept live by
// `presence` events on the same chat WebSocket chat.svelte.ts already owns
// (no second socket).
//
// Binary online/offline only, on purpose: the server tracks "has an open
// chat WebSocket right now" and nothing else (no last-seen timestamp), so
// this store can't show more than that either. See server/internal/chat/
// presence.go for why (avoids the users-table userColumns/scanUser/
// Authenticate/UserForSession triple-edit trap for a first iteration that
// doesn't need it).
class PresenceStore {
  online = $state<Record<string, boolean>>({})

  /** Merge in a batch of known online states (from a contacts/chats fetch) without clobbering usernames not mentioned. */
  seed(entries: { username: string; online?: boolean }[]) {
    const next = { ...this.online }
    for (const e of entries) {
      if (e.online) next[e.username] = true
      else delete next[e.username]
    }
    this.online = next
  }

  /** Applied to a single `{type: "presence", username, online}` WS push. */
  set(username: string, online: boolean) {
    if (online) {
      if (this.online[username]) return
      this.online = { ...this.online, [username]: true }
    } else {
      if (!this.online[username]) return
      const next = { ...this.online }
      delete next[username]
      this.online = next
    }
  }

  isOnline(username: string): boolean {
    return !!this.online[username]
  }
}

export const presenceStore = new PresenceStore()
