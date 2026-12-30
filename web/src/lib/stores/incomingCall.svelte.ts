import { androidRequest, isAndroidApp } from '../android'
import { api, type DirectCallAction, type DirectCallView } from '../api/client'
import { getSharedAudioContext } from '../audio/context'
import { mutedChats } from './mutedChats.svelte'
import { notificationPrefs } from './notificationPrefs.svelte'
import { setRoomMeta } from './roomCreation'
import { router } from './router.svelte'
import { toastStore } from './toast.svelte'

class DirectCallStore {
  active = $state<DirectCallView>()
  current = $state<DirectCallView>()
  busy = $state(false)
  private accepting?: string
  private outgoing?: string
  private returnTo = '#/chat'
  private notification?: Notification
  private activeRevision = 0

  private unlockAudio() {
    try { void getSharedAudioContext().resume().catch(() => {}) } catch { /* visual call controls still work */ }
  }

  async start(username: string) {
    if (this.busy || this.active || this.current) return
    this.unlockAudio()
    this.busy = true
    try {
      const call = await api.calls.start(username)
      if (call.state === 'ringing') {
        this.outgoing = call.id
        this.receive(call)
        await this.refresh()
      } else {
        this.showStatus(call)
      }
    } catch (err) {
      toastStore.show({ title: 'Не удалось позвонить', body: err instanceof Error ? err.message : '' })
    } finally {
      this.busy = false
    }
  }

  async act(action: DirectCallAction) {
    const call = this.active
    if (!call || this.busy) return
    if (action === 'accept') {
      this.unlockAudio()
      this.accepting = call.id
    }
    this.busy = true
    try {
      this.receive(await api.calls.change(call.id, action))
    } catch (err) {
      toastStore.show({ title: 'Не удалось изменить звонок', body: err instanceof Error ? err.message : '' })
      await this.refresh()
    } finally {
      if (this.accepting === call.id) this.accepting = undefined
      this.busy = false
    }
  }

  async refresh() {
    const revision = this.activeRevision
    try {
      const call = await api.calls.active()
      if (revision !== this.activeRevision) return
      if (call) this.receive(call)
      else {
        if (this.active) this.clear()
        if (this.current) {
          this.current = undefined
          router.navigate(this.returnTo)
          toastStore.show({ title: 'Звонок завершён' })
        }
      }
    } catch { /* Refresh again on the next connection. */ }
  }

  receive(call: DirectCallView) {
    this.activeRevision += 1
    if (call.state === 'ringing') {
      if (this.active?.id === call.id) return
      this.active = call
      if (!call.outgoing && notificationPrefs.enabled && !mutedChats.isMuted(call.chatId) && document.hidden && isAndroidApp) {
        void androidRequest('notify', { kind: 'call', chat: call.chatId, call: call.id })
      } else if (!call.outgoing && notificationPrefs.enabled && !mutedChats.isMuted(call.chatId) &&
          document.hidden && typeof Notification !== 'undefined' && Notification.permission === 'granted') {
        this.notification?.close()
        try {
          this.notification = new Notification('Входящий звонок', { body: call.name || call.peer, tag: call.id })
          this.notification.onclick = () => window.focus()
        } catch { /* Platforms may only support service-worker notifications. */ }
      }
      return
    }
    if (call.state === 'accepted') {
      const shouldJoin = this.accepting === call.id || this.outgoing === call.id
      if (this.active?.id === call.id) this.clear()
      if (shouldJoin && call.roomCode && this.current?.id !== call.id) {
        this.outgoing = undefined
        this.accepting = undefined
        this.returnTo = router.hash
        this.current = call
        setRoomMeta(call.roomCode, { kind: 'call', callId: call.id, returnTo: this.returnTo })
        router.navigate(`#/r/${call.roomCode}`)
      }
      return
    }
    if (this.active?.id === call.id) {
      this.clear()
      if (call.outgoing && call.state !== 'cancelled') this.showStatus(call)
    }
    if (this.current?.id === call.id) {
      this.current = undefined
      router.navigate(this.returnTo)
      toastStore.show({ title: 'Звонок завершён' })
    }
    if (this.outgoing === call.id) this.outgoing = undefined
  }

  hangUp(callId: string) {
    if (this.current?.id === callId) this.current = undefined
    void api.calls.change(callId, 'end').catch(() => {})
  }

  clear() {
    this.activeRevision += 1
    this.active = undefined
    this.notification?.close()
    this.notification = undefined
  }

  reset() {
    this.clear()
    this.current = undefined
    this.accepting = undefined
    this.outgoing = undefined
  }

  private showStatus(call: DirectCallView) {
    const title = call.state === 'busy' ? 'Собеседник занят'
      : call.state === 'declined' ? 'Звонок отклонён'
        : call.reason === 'offline' ? 'Собеседник не в сети' : 'Нет ответа'
    toastStore.show({ title, body: call.name || call.peer })
  }
}

export const directCallStore = new DirectCallStore()
