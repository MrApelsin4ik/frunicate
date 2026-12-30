// Local-only contact customization (H1): renaming a contact to your own
// nickname, or swapping in your own avatar for them -- neither is ever
// sent to the server or the other account. Purely a "how I see them on my
// device" layer over their real profile data.
const KEY = 'p2pcalls:contact-overrides'

export interface ContactOverride {
  nickname?: string
  avatar?: string
}

function load(): Record<string, ContactOverride> {
  try {
    return JSON.parse(localStorage.getItem(KEY) || '{}')
  } catch {
    return {}
  }
}

class ContactOverrides {
  overrides = $state<Record<string, ContactOverride>>(load())

  displayNameFor(username: string, fallback: string): string {
    return this.overrides[username]?.nickname || fallback
  }

  avatarFor(username: string, fallback: string): string {
    return this.overrides[username]?.avatar || fallback
  }

  private save() {
    localStorage.setItem(KEY, JSON.stringify(this.overrides))
  }

  setNickname(username: string, nickname: string) {
    const next = { ...this.overrides, [username]: { ...this.overrides[username], nickname: nickname || undefined } }
    if (!next[username].nickname && !next[username].avatar) delete next[username]
    this.overrides = next
    this.save()
  }

  setAvatar(username: string, avatar: string | undefined) {
    const next = { ...this.overrides, [username]: { ...this.overrides[username], avatar } }
    if (!next[username].nickname && !next[username].avatar) delete next[username]
    this.overrides = next
    this.save()
  }
}

export const contactOverrides = new ContactOverrides()
