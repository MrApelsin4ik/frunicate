// Personal forwarding preference -- purely a default for this device's own
// "Переслать" dialog (whether the "show sender name" checkbox starts
// checked or not). Not a guarantee enforced against other accounts: this
// app has no server-side mechanism (yet) to stop someone else's client from
// showing your name when *they* forward *your* message, so don't read this
// as identity protection, just a personal habit default. When the checkbox
// is on, the attribution includes both the sender's display name and their
// @username (see ChatView's senderAttribution).
const KEY = 'p2pcalls:forward-show-name'

class PrivacyPrefs {
  showNameOnForward = $state(localStorage.getItem(KEY) !== 'false')

  set(value: boolean) {
    this.showNameOnForward = value
    localStorage.setItem(KEY, String(value))
  }
}

export const privacyPrefs = new PrivacyPrefs()
