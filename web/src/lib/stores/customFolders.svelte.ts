import type { IconName } from '../../components/Icon.svelte'
import { api } from '../api/client'
import { toastStore } from './toast.svelte'

const KEY = 'p2pcalls:custom-folders'

export type FolderIcon = { type: 'preset'; value: IconName } | { type: 'emoji'; value: string } | { type: 'image'; value: string }

export interface CustomFolder {
  id: string
  name: string
  icon: FolderIcon
  chatIds: number[]
  excludedChatIds?: number[]
  include?: '' | 'all' | 'direct' | 'group' | 'channel' | 'conference'
  unreadOnly?: boolean
}

export const FOLDER_ICON_PRESETS: IconName[] = ['grid', 'star', 'flame', 'bookmark', 'users', 'person', 'chat', 'megaphone']

function loadFolders(key: string): CustomFolder[] {
  try {
    const raw = JSON.parse(localStorage.getItem(key) || '[]')
    return Array.isArray(raw) ? raw : []
  } catch {
    return []
  }
}

function randomId(): string {
  return `f${Date.now().toString(36)}${Math.random().toString(36).slice(2, 8)}`
}

class CustomFolders {
  folders = $state<CustomFolder[]>([])
  private account?: string
  private transfers = Promise.resolve()
  private revision = 0

  async sync(account?: string) {
    if (this.account !== account) {
      this.revision++
      this.account = account
      this.folders = account ? loadFolders(KEY + ':' + account) : []
    }
    if (!account) return
    const key = KEY + ':' + account
    await this.transfers
    if (this.account !== account) return
    try {
      const revision = this.revision
      const remote = await api.chatFolders.load()
      if (this.account !== account || revision !== this.revision) return
      if (localStorage.getItem(key + ':pending') || remote === null) {
        const old = localStorage.getItem(KEY)
        if (remote === null && old && !this.folders.length) {
          this.folders = loadFolders(KEY)
          if (this.folders.length) this.persist()
        } else if (this.folders.length || localStorage.getItem(key + ':pending')) this.persist()
      } else {
        this.folders = remote
        localStorage.setItem(key, JSON.stringify(remote))
      }
    } catch { /* The locally stored copy remains available. */ }
  }

  private persist() {
    const account = this.account
    if (!account) return
    const key = KEY + ':' + account
    this.revision++
    const data = JSON.stringify(this.folders)
    localStorage.setItem(key, data)
    localStorage.setItem(key + ':pending', '1')
    this.transfers = this.transfers.then(async () => {
      if (this.account !== account) return
      try {
        await api.chatFolders.save(data)
        if (localStorage.getItem(key) === data) localStorage.removeItem(key + ':pending')
        localStorage.removeItem(KEY)
      } catch {
        toastStore.show({ title: 'Папки сохранены на устройстве. Синхронизация пока недоступна.' })
      }
    })
  }

  move(id: string, delta: number) {
    const from = this.folders.findIndex(folder => folder.id === id)
    const to = from + delta
    if (from < 0 || to < 0 || to >= this.folders.length) return
    const list = [...this.folders]
    list.splice(to, 0, list.splice(from, 1)[0])
    this.folders = list
    this.persist()
  }

  create(name: string, icon: FolderIcon, chatIds: number[], rules: Pick<CustomFolder, 'include' | 'unreadOnly' | 'excludedChatIds'> = {}): CustomFolder {
    const folder: CustomFolder = { id: randomId(), name, icon, chatIds, ...rules }
    this.folders = [...this.folders, folder]
    this.persist()
    return folder
  }

  update(id: string, patch: Partial<Pick<CustomFolder, 'name' | 'icon' | 'chatIds' | 'include' | 'unreadOnly' | 'excludedChatIds'>>) {
    this.folders = this.folders.map((f) => (f.id === id ? { ...f, ...patch } : f))
    this.persist()
  }

  remove(id: string) {
    this.folders = this.folders.filter((f) => f.id !== id)
    this.persist()
  }

  get(id: string): CustomFolder | undefined {
    return this.folders.find((f) => f.id === id)
  }
}

export const customFolders = new CustomFolders()
