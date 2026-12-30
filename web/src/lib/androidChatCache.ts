import { androidRequest, isAndroidApp } from './android'
import { ApiError } from './api/client'
import type { DecryptedMessage, FileEnvelope } from './stores/chat.svelte'

const RETENTION = 7 * 24 * 60 * 60_000
const MAX_TIMELINES = 50
export const MIB = 1024 * 1024
export const SMALL_CACHE_LIMITS: readonly number[] = [64, 128, 256, 512]
export const MIB_PER_GIB = 1024
export const MAX_CACHE_GIB = 32
const LIMIT_KEY = 'frunicate:android-chat-cache-limit'
export const MAX_CACHED_FILE_BYTES = 64 * MIB

export type CachedFileKind = 'photo' | 'video' | 'audio' | 'sticker' | 'document'
export type CachedFile = { id: string; chatId: number; name: string; kind: CachedFileKind; bytes: number }
export type CachedChat = { id: number; bytes: number; messages: number; files: number }
export type CacheContents = { bytes: number; files: CachedFile[]; chats: CachedChat[] }
export type AutoMediaSettings = {
  enabled: boolean; wifi: boolean; mobile: boolean; roaming: boolean; kinds: string; maxMiB: number
}
type NativeFile = Omit<CachedFile, 'id'> & { id: number; mime: string }
let autoMediaSupported = false
let reservedNativeBytes = 0

export async function readAutoMediaSettings() {
  const settings = await androidRequest<AutoMediaSettings>('autoMediaSettings', {}, 1500)
  autoMediaSupported = !!settings
  if (!settings) return undefined
  const kinds = settings.kinds.split(',').filter(kind => kind !== 'recording').join(',')
  const enabled = settings.enabled && !!kinds
  reservedNativeBytes = enabled ? cacheLimit() * MIB / 2 : 0
  return { ...settings, kinds, enabled, maxMiB: Math.min(settings.maxMiB, 64) }
}

async function nativeChatFiles() {
  if (!autoMediaSupported) return []
  const files = await androidRequest<NativeFile[]>('autoMediaContents', {}, 2000) ?? []
  return files.filter(file => Number.isSafeInteger(file.chatId) && file.chatId > 0)
}

export async function saveAutoMediaSettings(settings: AutoMediaSettings) {
  if (!await androidRequest<boolean>('autoMediaConfigure', { ...settings, limitMiB: cacheLimit() })) {
    throw new Error('Не удалось сохранить автозагрузку')
  }
  reservedNativeBytes = settings.enabled ? cacheLimit() * MIB / 2
    : (await nativeChatFiles()).reduce((total, file) => total + file.bytes, 0)
  if (session) await trim(session)
}

async function nativeBlob(key: string) {
  if (!autoMediaSupported || !/^\d+:\d+$/.test(key)) return
  const scope = session
  try {
    const response = await fetch('/__frunicate_android_cache/' + key.replace(':', '-'), { cache: 'no-store' })
    if (!response.ok || session !== scope) return
    const blob = await response.blob()
    return session === scope ? blob : undefined
  } catch { /* The same attachment may still be in the browser cache. */ }
}

type CacheSelection = { files?: ReadonlySet<string>; chats?: ReadonlySet<number>; all?: boolean }
type StoreName = 'records' | 'media'
type Entry<T = unknown> = {
  key: string; savedAt: number; value: T; chatId?: number; bytes?: number; messageId?: number; filename?: string; kind?: CachedFileKind
}
let database: Promise<IDBDatabase> | undefined
let session: string | undefined
let revision = 0
let trimTimer: ReturnType<typeof setTimeout> | undefined

function openDatabase() {
  database ??= new Promise<IDBDatabase>((resolve, reject) => {
    const request = indexedDB.open('frunicate-android-chats', 1)
    request.onupgradeneeded = () => {
      for (const name of ['records', 'media']) request.result.createObjectStore(name, { keyPath: 'key' })
    }
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => reject(request.error)
    request.onblocked = () => reject(new Error('Chat cache is unavailable'))
  })
  return database
}

async function transact<T>(name: StoreName, mode: IDBTransactionMode, operation: (store: IDBObjectStore) => IDBRequest<T>) {
  const db = await openDatabase()
  return new Promise<T>((resolve, reject) => {
    const tx = db.transaction(name, mode)
    const request = operation(tx.objectStore(name))
    tx.oncomplete = () => resolve(request.result)
    tx.onabort = () => reject(tx.error)
  })
}

function isCacheLimit(value: number) {
  return value === 0 || SMALL_CACHE_LIMITS.includes(value) ||
    (value >= MIB_PER_GIB && value <= MAX_CACHE_GIB * MIB_PER_GIB && value % MIB_PER_GIB === 0)
}

function cacheLimit() {
  const stored = localStorage.getItem(LIMIT_KEY)
  const limit = stored == null ? 512 : Number(stored)
  return isCacheLimit(limit) ? limit : 512
}

function classifyFile(mime: string, kind?: FileEnvelope['kind']): CachedFileKind {
  if (kind === 'sticker') return 'sticker'
  if (mime.startsWith('image/')) return 'photo'
  if (mime.startsWith('video/')) return 'video'
  if (mime.startsWith('audio/')) return 'audio'
  return 'document'
}

function sizeOf(row: Entry) {
  if (row.bytes != null) return row.bytes
  return row.key.includes(':timeline:') ? new TextEncoder().encode(JSON.stringify(row.value)).length : 0
}

async function withEntries<T>(
  scope: string, mode: IDBTransactionMode,
  apply: (records: Entry[], media: Entry[], tx: IDBTransaction) => T,
): Promise<T | undefined> {
  const db = await openDatabase()
  if (session !== scope) return
  return new Promise((resolve, reject) => {
    const tx = db.transaction(['records', 'media'], mode)
    const records: IDBRequest<Entry[]> = tx.objectStore('records').getAll()
    const media: IDBRequest<Entry[]> = tx.objectStore('media').getAll()
    let result: T | undefined
    let failure: unknown
    media.onsuccess = () => {
      try { result = apply(records.result, media.result, tx) }
      catch (error) { failure = error; tx.abort() }
    }
    tx.oncomplete = () => resolve(result)
    tx.onabort = () => reject(failure ?? tx.error)
  })
}

async function trim(scope: string, keep = (_entry: Entry) => true) {
  const max = (cacheLimit() || Infinity) * MIB - reservedNativeBytes
  await withEntries(scope, 'readwrite', (records, media, tx) => {
    const prefix = scope + ':'
    const cutoff = Date.now() - RETENTION
    let bytes = 0
    let timelines = 0
    const rows = [
      ...records.map(row => ({ row, store: 'records' })),
      ...media.map(row => ({ row, store: 'media' })),
    ].sort((a, b) => b.row.savedAt - a.row.savedAt)
    for (const { row, store } of rows) {
      const timeline = row.key.startsWith(prefix + 'timeline:')
      const size = store === 'media' || timeline ? sizeOf(row) : 0
      if (!row.key.startsWith(prefix) || row.savedAt < cutoff || !keep(row) ||
          (timeline && timelines >= MAX_TIMELINES) || (size > 0 && bytes + size > max)) {
        tx.objectStore(store).delete(row.key)
        continue
      }
      bytes += size
      if (timeline) timelines++
    }
  })
}

function scheduleTrim(scope: string) {
  if (trimTimer != null) return
  trimTimer = setTimeout(() => {
    trimTimer = undefined
    if (session === scope) void trim(scope).catch(() => {})
  }, 200)
}

export async function bindAndroidChatCache() {
  if (!isAndroidApp) return
  const scope = await androidRequest<string>('chatCacheSession', {}, 1000)
  const next = typeof scope === 'string' && /^[a-f0-9]{64}$/.test(scope) ? scope : undefined
  if (session === next) return
  session = next
  clearTimeout(trimTimer)
  trimTimer = undefined
  revision++
  if (next) {
    await readAutoMediaSettings()
    if (autoMediaSupported && !reservedNativeBytes) {
      reservedNativeBytes = (await nativeChatFiles()).reduce((sum, file) => sum + file.bytes, 0)
    }
    void trim(next).catch(() => {})
  }
}

export async function clearAndroidChatCache() {
  session = undefined
  reservedNativeBytes = 0
  clearTimeout(trimTimer)
  trimTimer = undefined
  revision++
  if (!isAndroidApp) return
  await Promise.allSettled([
    transact('records', 'readwrite', store => store.clear()),
    transact('media', 'readwrite', store => store.clear()),
  ])
}

export function isConnectionError(error: unknown) {
  return error instanceof TypeError ||
    error instanceof DOMException && (error.name === 'TimeoutError' || error.name === 'AbortError') ||
    error instanceof ApiError && [502, 503, 504].includes(error.status)
}

async function read<T>(name: StoreName, key: string) {
  const scope = session
  if (!scope) return
  try {
    const row: Entry<T> | undefined = await transact(name, 'readonly', store => store.get(scope + ':' + key))
    if (session === scope && row && row.savedAt >= Date.now() - RETENTION) return row.value
  } catch { /* The cache is optional. */ }
}

async function write<T>(name: StoreName, key: string, value: T,
  metadata: Pick<Entry, 'chatId' | 'bytes' | 'messageId' | 'filename' | 'kind'> = {},
) {
  const scope = session
  const generation = revision
  if (!scope) return
  try {
    // Opening the store may yield across a cache reset or account switch.
    await openDatabase()
    if (session !== scope || revision !== generation) return
    await transact(name, 'readwrite', store => store.put({ ...metadata, key: scope + ':' + key, savedAt: Date.now(), value }))
    if (session === scope && (name === 'media' || key.startsWith('timeline:'))) scheduleTrim(scope)
  } catch { /* Disk full or storage disabled must not break online use. */ }
}

export const androidChatCache = {
  available: () => !!session,
  read: <T>(key: string) => read<T>('records', key),
  write: <T>(key: string, value: T, chatId?: number) => write('records', key, value, {
    chatId, bytes: key.startsWith('timeline:') ? new TextEncoder().encode(JSON.stringify(value)).length : undefined,
  }),
  file: async (chatId: number, id: number) => {
    const key = chatId + ':' + id
    return await read<Blob>('media', key) ?? await nativeBlob(key)
  },
  preview: async (id: string) => await read<Blob>('media', id) ?? await nativeBlob(id),
  saveFile: (chatId: number, file: FileEnvelope, messageId: number, blob: Blob) =>
    blob.size <= MAX_CACHED_FILE_BYTES ? write('media', chatId + ':' + file.attachmentId, blob, {
      chatId, bytes: blob.size, messageId, filename: file.filename, kind: classifyFile(file.mimeType, file.kind),
    }) : Promise.resolve(),

  async updateMessage(chatId: number, id: number, message?: DecryptedMessage) {
    const scope = session
    if (!scope) return
    try {
      const db = await openDatabase()
      if (session !== scope) return
      const tx = db.transaction(['records', 'media'], 'readwrite')
      const timelines = tx.objectStore('records')
      const prefix = scope + ':timeline:' + chatId + ':'
      const records: IDBRequest<Entry<DecryptedMessage[]>[]> = timelines.getAll(IDBKeyRange.bound(prefix, prefix + '\uffff'))
      records.onsuccess = () => {
        for (const row of records.result) {
          const index = row.value.findIndex(item => item.id === id)
          if (index < 0) continue
          row.value.splice(index, 1, ...(message ? [message] : []))
          row.bytes = new TextEncoder().encode(JSON.stringify(row.value)).length
          timelines.put(row)
        }
      }
      const fileIDs = new Set(message?.files?.map(file => scope + ':' + chatId + ':' + file.attachmentId))
      const media = tx.objectStore('media')
      const files: IDBRequest<Entry[]> = media.getAll()
      files.onsuccess = () => {
        for (const row of files.result) {
          if (row.chatId === chatId && row.messageId === id && !fileIDs.has(row.key)) media.delete(row.key)
        }
      }
    } catch { /* The cache is optional. */ }
  },

  limit: cacheLimit,

  async setLimit(limit: number) {
    if (!isCacheLimit(limit)) return
    localStorage.setItem(LIMIT_KEY, String(limit))
    if (autoMediaSupported) {
      const settings = await readAutoMediaSettings()
      if (settings) await saveAutoMediaSettings(settings)
    }
    if (session) await trim(session)
  },

  async contents(): Promise<CacheContents> {
    const scope = session
    if (!scope) return { bytes: 0, files: [], chats: [] }
    const native = await nativeChatFiles()
    return await withEntries(scope, 'readonly', (records, media) => {
      const entries = new Map<number, CachedChat>()
      const attachments = new Map<string, FileEnvelope>()
      const files: CachedFile[] = []
      const prefix = scope + ':'
      const cutoff = Date.now() - RETENTION
      const chat = (id: number) => {
        let current = entries.get(id)
        if (!current) entries.set(id, current = { id, bytes: 0, messages: 0, files: 0 })
        return current
      }
      for (const row of records) {
        if (row.chatId == null || row.savedAt < cutoff || !row.key.startsWith(prefix + 'timeline:')) continue
        const messages = row.value as DecryptedMessage[]
        const current = chat(row.chatId)
        current.bytes += sizeOf(row)
        current.messages += messages.length
        for (const message of messages) {
          for (const file of message.files ?? []) attachments.set(row.chatId + ':' + file.attachmentId, file)
        }
      }
      for (const row of media) {
        if (row.chatId == null || row.savedAt < cutoff || !row.key.startsWith(prefix)) continue
        const id = row.key.slice(prefix.length)
        const attachment = attachments.get(id)
        const mime = attachment?.mimeType || (row.value as Blob).type
        const bytes = sizeOf(row)
        files.push({ id, chatId: row.chatId, name: row.filename || attachment?.filename || 'Вложение',
          kind: row.kind || classifyFile(mime, attachment?.kind), bytes })
        const current = chat(row.chatId)
        current.bytes += bytes
        current.files++
      }
      const existing = new Set(files.map(file => file.id))
      for (const file of native) {
        const id = file.chatId + ':' + file.id
        const current = chat(file.chatId)
        current.bytes += file.bytes
        if (existing.has(id)) continue
        files.push({ ...file, id })
        current.files++
      }
      const chats = [...entries.values()].sort((a, b) => b.bytes - a.bytes)
      return { bytes: chats.reduce((total, item) => total + item.bytes, 0),
        files: files.sort((a, b) => b.bytes - a.bytes), chats }
    }) ?? { bytes: 0, files: [], chats: [] }
  },

  async clear(selection: CacheSelection) {
    const scope = session
    if (!scope) return
    revision++
    if (autoMediaSupported) await androidRequest('autoMediaClear', {
      all: selection.all, files: [...(selection.files ?? [])], chats: [...(selection.chats ?? [])],
    })
    const prefix = scope + ':'
    const clearChat = (chatId: number) => selection.all || selection.chats?.has(chatId)
    await withEntries(scope, 'readwrite', (records, media, tx) => {
      for (const row of media) {
        if (row.key.startsWith(prefix) && (selection.all ||
            (row.chatId != null && clearChat(row.chatId)) ||
            selection.files?.has(row.key.slice(prefix.length)))) tx.objectStore('media').delete(row.key)
      }
      const store = tx.objectStore('records')
      for (const row of records) {
        if (!row.key.startsWith(prefix)) continue
        if (row.chatId != null && clearChat(row.chatId)) store.delete(row.key)
        if (row.key === prefix + 'chats' && (selection.all || selection.chats?.size)) {
          const chats = row.value as { id: number; lastMessage?: unknown }[]
          store.put({ ...row, value: chats.map(chat => clearChat(chat.id) ? { ...chat, lastMessage: undefined } : chat) })
        }
      }
    })
  },

  retainChats(chatIds: ReadonlySet<number>) {
    if (!session) return
    const keep = (entry: Entry) => entry.chatId == null || chatIds.has(entry.chatId)
    void trim(session, keep).catch(() => {})
  },

  forgetChat(chatId: number) {
    if (!session) return
    if (autoMediaSupported) void androidRequest('autoMediaClear', { chats: [chatId] })
    const keep = (entry: Entry) => entry.chatId !== chatId
    void trim(session, keep).catch(() => {})
  },
}
