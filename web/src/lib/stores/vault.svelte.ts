// Local "sensitive content" vault -- a separate password (not the account
// password) that gates *revealing* messages already marked sensitive by
// their sender. This is a local reveal-gate on top of whatever encryption
// the chat already uses (E2E or server-at-rest, see cloudcipher.go) --
// messages aren't re-encrypted with the vault password, they're just
// masked in the UI until it's entered, the same relationship the screen
// lock (see lock.svelte.ts) has to the rest of the app.
const HASH_KEY = 'p2pcalls:vault-password-hash'

async function sha256(text: string): Promise<string> {
  const bytes = new TextEncoder().encode(text)
  const digest = await crypto.subtle.digest('SHA-256', bytes)
  return Array.from(new Uint8Array(digest))
    .map((b) => b.toString(16).padStart(2, '0'))
    .join('')
}

class VaultStore {
  hasPassword = $state(!!localStorage.getItem(HASH_KEY))
  // Unlocking reveals every sensitive message for the rest of this tab
  // session -- there's no per-message re-lock, matching how a real vault
  // stays open once you've entered the combination.
  unlocked = $state(false)

  async unlock(password: string): Promise<boolean> {
    const stored = localStorage.getItem(HASH_KEY)
    if (!stored) return false
    const hash = await sha256(password)
    if (hash !== stored) return false
    this.unlocked = true
    return true
  }

  lock() {
    this.unlocked = false
  }

  /** Sets/changes the vault password. Pass currentPassword when one is
   * already set -- verified before the change is allowed. */
  async setPassword(newPassword: string, currentPassword?: string): Promise<boolean> {
    if (this.hasPassword) {
      const stored = localStorage.getItem(HASH_KEY)
      const currentHash = await sha256(currentPassword ?? '')
      if (currentHash !== stored) return false
    }
    localStorage.setItem(HASH_KEY, await sha256(newPassword))
    this.hasPassword = true
    this.unlocked = true
    return true
  }

  async removePassword(currentPassword: string): Promise<boolean> {
    const stored = localStorage.getItem(HASH_KEY)
    if (!stored) return true
    const hash = await sha256(currentPassword)
    if (hash !== stored) return false
    localStorage.removeItem(HASH_KEY)
    this.hasPassword = false
    this.unlocked = false
    return true
  }
}

export const vaultStore = new VaultStore()
