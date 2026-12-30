import { androidRequest, isAndroidApp } from '../android'
// Native browser notifications are opt-in and gesture-gated (requested
// from a Settings toggle, not on page load) -- some browsers silently
// ignore or warn about permission prompts fired without a user gesture,
// and unsolicited native notifications are exactly the kind of thing that
// gets a small app's origin muted wholesale.
const KEY = 'p2pcalls:notifications-enabled'

class NotificationPrefs {
  enabled = $state(localStorage.getItem(KEY) === 'true' && typeof Notification !== 'undefined' && Notification.permission === 'granted')

  backgroundDelivery = $state(false)

  constructor() {
    if (isAndroidApp) {
      const sync = async () => {
        this.enabled = (await androidRequest<boolean>('notificationsStatus')) === true
        await this.refreshTransport()
      }
      window.addEventListener('frunicate-android-resume', sync)
      void sync()
    }
  }

  async refreshTransport() {
    this.backgroundDelivery = isAndroidApp && (await androidRequest<boolean>('notificationsTransport')) === true
  }

  get supported() {
    return isAndroidApp || typeof Notification !== 'undefined'
  }

  async request() {
    if (!this.supported) return
    if (isAndroidApp) {
      this.enabled = (await androidRequest<boolean>('notificationsEnable')) === true
      await this.refreshTransport()
      return
    }
    const perm = await Notification.requestPermission()
    this.enabled = perm === 'granted'
    localStorage.setItem(KEY, String(this.enabled))
  }

  disable() {
    this.enabled = false
    if (isAndroidApp) void androidRequest('notificationsDisable')
    else localStorage.setItem(KEY, 'false')
  }
}

export const notificationPrefs = new NotificationPrefs()
