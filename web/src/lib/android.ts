type NativeBridge = {
  onmessage: ((event: MessageEvent<string>) => void) | null
  postMessage(message: string): void
}

const bridge = (window as Window & { FrunicateAndroid?: NativeBridge }).FrunicateAndroid
export const isAndroidApp = !!bridge

let nextID = 0
const pending = new Map<number, (value: unknown) => void>()
if (bridge) bridge.onmessage = ({ data }) => {
  try {
    const { id, value } = JSON.parse(data)
    pending.get(id)?.(value)
  } catch { /* unsupported native response */ }
}

export function androidRequest<T>(action: string, data: Record<string, unknown> = {}, timeoutMs = 15000): Promise<T | undefined> {
  if (!bridge) return Promise.resolve(undefined)
  return new Promise(resolve => {
    const id = ++nextID
    const timeout = setTimeout(() => {
      pending.delete(id)
      resolve(undefined)
    }, timeoutMs)
    pending.set(id, value => {
      clearTimeout(timeout)
      pending.delete(id)
      resolve(value as T)
    })
    bridge.postMessage(JSON.stringify({ ...data, id, action }))
  })
}

let saving = false

export async function saveAndroidDocument(blob: Blob, name: string) {
  if (saving) throw new Error('Дождитесь завершения текущего скачивания')
  saving = true
  const chunkSize = 240 * 1024
  let fileOpen = false
  try {
    fileOpen = (await androidRequest<boolean>('fileBegin', { name, mime: blob.type.split(';')[0] }, 180000)) === true
    if (!fileOpen) return
    for (let offset = 0; offset < blob.size; offset += chunkSize) {
      const bytes = new Uint8Array(await blob.slice(offset, offset + chunkSize).arrayBuffer())
      let binary = ''
      for (let i = 0; i < bytes.length; i += 8192) binary += String.fromCharCode(...bytes.subarray(i, i + 8192))
      if (!(await androidRequest<boolean>('fileChunk', { data: btoa(binary) }))) throw new Error('Не удалось записать файл')
    }
    if (!(await androidRequest<boolean>('fileFinish'))) throw new Error('Не удалось сохранить файл')
    fileOpen = false
  } finally {
    if (fileOpen) await androidRequest('fileFinish')
    saving = false
  }
}
