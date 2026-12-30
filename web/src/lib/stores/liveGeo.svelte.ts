import { androidRequest, isAndroidApp } from '../android'
import { api, type GeoPoint, type LiveGeoShare } from '../api/client'
import { chatStore } from './chat.svelte'

type AndroidGeoMode = 'balanced' | 'saver' | 'precise'
const androidModeKey = 'frunicate:android:geo-mode'

const shareKey = (share: LiveGeoShare) => `${share.chatId}:${share.messageId}`

class LiveGeoStore {
  active = $state<LiveGeoShare[]>([])
  approved = $state<string[]>([])
  error = $state('')
  private device = ''
  private watchers = new Map<string, number>()
  private sent = new Map<string, GeoPoint>()
  private polling: ReturnType<typeof setInterval> | undefined
  private account = ''
  private nativeRevision = 0
  private nativeSignature = ''
  androidMode = $state<AndroidGeoMode>(this.initialAndroidMode())

  private initialAndroidMode(): AndroidGeoMode {
    const mode = localStorage.getItem(androidModeKey)
    return mode === 'saver' || mode === 'precise' ? mode : 'balanced'
  }

  async setAndroidMode(mode: AndroidGeoMode) {
    this.androidMode = mode
    localStorage.setItem(androidModeKey, mode)
    await this.syncWatchers()
  }

  async resumeAndroid() {
    await this.syncWatchers(true)
  }

  private onResume = () => {
    this.nativeSignature = ''
    void this.refresh().catch(() => {})
  }

  get pending() {
    return this.active.filter(share => !this.approved.includes(shareKey(share)))
  }

  async connect(username: string) {
    this.disconnect()
    this.account = username
    const sessions = await api.sessions.list()
    if (this.account !== username) return
    this.device = sessions.find(session => session.current)?.id ?? ''
    this.approved = [...new Set([...this.approved, ...this.loadApprovals()])]
    await this.refresh()
    if (this.account === username) {
      this.polling = setInterval(() => {
        if (!isAndroidApp || !document.hidden) void this.refresh().catch(() => {})
      }, isAndroidApp ? 45000 : 12000)
      if (isAndroidApp) window.addEventListener('frunicate-android-resume', this.onResume)
    }
  }

  disconnect() {
    if (isAndroidApp) {
      window.removeEventListener('frunicate-android-resume', this.onResume)
      this.nativeRevision++
      this.nativeSignature = ''
      void androidRequest('geoClear')
    }
    if (this.polling) clearInterval(this.polling)
    this.polling = undefined
    for (const key of this.watchers.keys()) this.unwatch(key)
    this.active = []
    this.approved = []
    this.sent.clear()
    this.account = ''
    this.device = ''
    this.error = ''
  }

  private loadApprovals(): string[] {
    try { return JSON.parse(localStorage.getItem('frunicate:geo:' + this.device) ?? '[]') }
    catch { return [] }
  }

  private saveApprovals() {
    if (!this.device) return
    try { localStorage.setItem('frunicate:geo:' + this.device, JSON.stringify(this.approved)) } catch { /* optional storage */ }
  }

  async refresh() {
    const account = this.account
    const shares = await api.liveGeo.active()
    if (!account || this.account !== account) return
    const hasPending = shares.some(share => !this.approved.includes(shareKey(share)))
    let permissionGranted = false
    if (hasPending) {
      try {
        permissionGranted = isAndroidApp
          ? (await androidRequest<boolean>('geoStatus')) === true
          : (await navigator.permissions?.query({ name: 'geolocation' }))?.state === 'granted'
      }
      catch { /* show the explicit prompt when permission cannot be queried */ }
      if (this.account !== account) return
    }
    this.active = shares
    const active = new Set(shares.map(shareKey))
    this.approved = permissionGranted
      ? shares.map(shareKey)
      : this.approved.filter(key => active.has(key))
    this.saveApprovals()
    await this.syncWatchers()
  }

  started(share: LiveGeoShare, point: GeoPoint) {
    if (!this.account) return
    this.sent.set(shareKey(share), point)
    this.active = [...this.active.filter(current => shareKey(current) !== shareKey(share)), share]
    this.allow(share, true)
  }

  allow(share: LiveGeoShare, resume = true) {
    if (!this.account) return
    const key = shareKey(share)
    if (!this.approved.includes(key)) this.approved = [...this.approved, key]
    this.saveApprovals()
    this.error = ''
    void this.syncWatchers(resume)
  }

  async stop(chatId: number, messageId: number) {
    await api.liveGeo.stop(chatId, messageId)
    await this.refresh()
  }

  private async syncWatchers(resume = false) {
    const version = ++this.nativeRevision
    const shares = this.active.filter(share => this.approved.includes(shareKey(share)))
    const keys = new Set(shares.map(shareKey))
    for (const key of this.watchers.keys()) if (!keys.has(key)) this.unwatch(key)
    if (isAndroidApp) {
      const signature = JSON.stringify([this.androidMode, shares])
      if (this.nativeSignature === signature && !resume) return
      const native = await Promise.all(shares.map(async share => {
        if (!share.secret) return share
        try { return { ...share, key: await chatStore.nativeLocationKey(share.chatId, share.messageId) } }
        catch { return undefined }
      }))
      if (version !== this.nativeRevision) return
      const ready = native.filter(share => share != null)
      const running = await androidRequest<boolean>('geoSync', { shares: ready, mode: this.androidMode, resume })
      if (version !== this.nativeRevision) return
      if (running) {
        if (ready.length === shares.length) this.nativeSignature = signature
        const handled = new Set(ready.map(shareKey))
        for (const key of handled) this.unwatch(key)
        for (const share of shares) if (!handled.has(shareKey(share))) this.watch(share)
        return
      }
    }
    for (const share of shares) this.watch(share)
  }

  private watch(share: LiveGeoShare) {
    const key = shareKey(share)
    if (this.watchers.has(key) || !navigator.geolocation) return
    let sending = false
    const watcher = navigator.geolocation.watchPosition(position => {
      const point = { lat: position.coords.latitude, lng: position.coords.longitude }
      const previous = this.sent.get(key)
      if (sending || previous?.lat === point.lat && previous?.lng === point.lng) return
      sending = true
      void chatStore.locationPayload(share.chatId, point, share.secret)
        .then(payload => { if (this.watchers.has(key)) return api.liveGeo.update(share, payload) })
        .then(() => { if (this.watchers.has(key)) this.sent.set(key, point) })
        .catch(() => {})
        .finally(() => { sending = false })
    }, error => {
      this.error = error.code === error.PERMISSION_DENIED ? 'Браузер не разрешил геопозицию' : 'Не удалось получить геопозицию'
      if (error.code === error.PERMISSION_DENIED) {
        this.unwatch(key)
        this.approved = this.approved.filter(id => id !== key)
        this.saveApprovals()
      }
    }, { enableHighAccuracy: true, maximumAge: 10000 })
    this.watchers.set(key, watcher)
  }

  private unwatch(key: string) {
    const id = this.watchers.get(key)
    if (id !== undefined) navigator.geolocation?.clearWatch(id)
    this.watchers.delete(key)
    this.sent.delete(key)
  }
}

export const liveGeo = new LiveGeoStore()
