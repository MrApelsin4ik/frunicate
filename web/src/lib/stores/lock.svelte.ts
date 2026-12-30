// Local-only passcode lock -- a screen lock for this device, not an account
// security feature. The passcode never leaves the browser: only its SHA-256
// hash is kept in localStorage, and there is nothing to reset server-side if
// it's forgotten (the settings UI requires the current passcode to change or
// remove it, same as changing it -- if it's truly lost, clearing site data
// is the only way out, which is the intended tradeoff for something this
// low-stakes).
const HASH_KEY = 'p2pcalls:lock-passcode-hash'
const MODE_KEY = 'p2pcalls:lock-auto-lock-mode'
const ACTIVITY_KEY = 'p2pcalls:lock-last-activity'
// sessionStorage (not localStorage) so it clears when the tab actually
// closes -- that's what makes 'close' mode work, distinct from the timed
// modes below which use ACTIVITY_KEY instead.
const UNLOCKED_FLAG = 'p2pcalls:lock-unlocked-session'

export type AutoLockMode = 'never' | '1m' | '5m' | '15m' | 'close'

const AUTO_LOCK_MINUTES: Record<AutoLockMode, number | null> = {
  never: null,
  '1m': 1,
  '5m': 5,
  '15m': 15,
  close: null,
}

async function sha256(text: string): Promise<string> {
  const bytes = new TextEncoder().encode(text)
  const digest = await crypto.subtle.digest('SHA-256', bytes)
  return Array.from(new Uint8Array(digest))
    .map((b) => b.toString(16).padStart(2, '0'))
    .join('')
}

class LockStore {
  passcodeSet = $state(!!localStorage.getItem(HASH_KEY))
  autoLockMode = $state<AutoLockMode>((localStorage.getItem(MODE_KEY) as AutoLockMode) || 'never')
  locked = $state(false)

  /** Call once at app boot -- decides whether the lock screen should show
   * immediately, based on stored passcode + auto-lock mode + elapsed time. */
  checkOnBoot() {
    if (!this.passcodeSet) return
    if (this.autoLockMode === 'close') {
      this.locked = sessionStorage.getItem(UNLOCKED_FLAG) !== 'true'
      return
    }
    const minutes = AUTO_LOCK_MINUTES[this.autoLockMode]
    if (minutes == null) {
      // 'never': still lock once per tab session so a fresh load always
      // asks, but staying on the page (or reloading) doesn't re-lock.
      this.locked = sessionStorage.getItem(UNLOCKED_FLAG) !== 'true'
      return
    }
    const last = Number(localStorage.getItem(ACTIVITY_KEY) || 0)
    this.locked = !last || Date.now() - last > minutes * 60_000
  }

  /** Throttled by the caller (see App.svelte) -- cheap enough to not bother
   * throttling here too, but no need to write on every single event. */
  recordActivity() {
    if (this.passcodeSet && !this.locked) {
      localStorage.setItem(ACTIVITY_KEY, String(Date.now()))
    }
  }

  lockNow() {
    if (!this.passcodeSet) return
    this.locked = true
    sessionStorage.removeItem(UNLOCKED_FLAG)
  }

  /** Re-evaluates the idle timeout while the app stays open (checkOnBoot
   * only fires once, at load) -- call this periodically, e.g. from an
   * interval in App.svelte, so a timed auto-lock mode actually locks the
   * screen after the configured idle period instead of only on next boot. */
  checkIdle() {
    if (!this.passcodeSet || this.locked) return
    const minutes = AUTO_LOCK_MINUTES[this.autoLockMode]
    if (minutes == null) return
    const last = Number(localStorage.getItem(ACTIVITY_KEY) || 0)
    if (!last || Date.now() - last > minutes * 60_000) {
      this.lockNow()
    }
  }

  async tryUnlock(code: string): Promise<boolean> {
    const stored = localStorage.getItem(HASH_KEY)
    if (!stored) return true
    const hash = await sha256(code)
    if (hash !== stored) return false
    this.locked = false
    sessionStorage.setItem(UNLOCKED_FLAG, 'true')
    localStorage.setItem(ACTIVITY_KEY, String(Date.now()))
    return true
  }

  /** Sets/changes the passcode. Pass currentCode when one is already set --
   * verified before the change is allowed. */
  async setPasscode(newCode: string, currentCode?: string): Promise<boolean> {
    if (this.passcodeSet) {
      const stored = localStorage.getItem(HASH_KEY)
      const currentHash = await sha256(currentCode ?? '')
      if (currentHash !== stored) return false
    }
    localStorage.setItem(HASH_KEY, await sha256(newCode))
    this.passcodeSet = true
    sessionStorage.setItem(UNLOCKED_FLAG, 'true')
    localStorage.setItem(ACTIVITY_KEY, String(Date.now()))
    return true
  }

  async removePasscode(currentCode: string): Promise<boolean> {
    const stored = localStorage.getItem(HASH_KEY)
    if (!stored) return true
    const hash = await sha256(currentCode)
    if (hash !== stored) return false
    localStorage.removeItem(HASH_KEY)
    localStorage.removeItem(ACTIVITY_KEY)
    sessionStorage.removeItem(UNLOCKED_FLAG)
    this.passcodeSet = false
    this.locked = false
    return true
  }

  setAutoLockMode(mode: AutoLockMode) {
    this.autoLockMode = mode
    localStorage.setItem(MODE_KEY, mode)
  }
}

export const lockStore = new LockStore()
