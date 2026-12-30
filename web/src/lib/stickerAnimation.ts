export const animatedStickerMime = 'application/x-tgsticker'

type VectorLayer = { ty?: number; refId?: string }
type VectorAsset = { id: string; layers: VectorLayer[] }
type StickerAnimation = {
  w: number
  h: number
  fr: number
  ip: number
  op: number
  layers: VectorLayer[]
  assets?: VectorAsset[]
}

function validateVectorData(data: unknown): asserts data is StickerAnimation {
  if (!data || typeof data !== 'object') throw new Error('Неверный формат TGS')
  const animation = data as StickerAnimation
  const { w, h, fr, ip, op, layers, assets = [] } = animation
  if (w !== 512 || h !== 512 || !Number.isFinite(fr) || fr < 1 || fr > 60 ||
      !Number.isFinite(ip) || !Number.isFinite(op) || ip < 0 || op <= ip || (op - ip) / fr > 3 ||
      !Array.isArray(layers) || !layers.length || !Array.isArray(assets) || assets.length > 100) {
    throw new Error('Неверные размеры или длительность TGS')
  }

  let remaining = 60_000
  function check(value: unknown, depth: number) {
    if (--remaining < 0 || depth > 48) throw new Error('Слишком сложный стикер')
    if (!value || typeof value !== 'object') return
    for (const [key, item] of Object.entries(value)) {
      if (['__proto__', 'prototype', 'constructor', 'fonts', 'chars', 'segments', 'href', 'src', 'cl', 'ln'].includes(key) ||
          (key === 'x' && typeof item === 'string')) {
        throw new Error('TGS содержит неподдерживаемые свойства')
      }
      check(item, depth + 1)
    }
  }
  check(data, 0)

  const byId = new Map<string, VectorAsset>()
  for (const asset of assets) {
    if (!asset || typeof asset.id !== 'string' || !Array.isArray(asset.layers) || byId.has(asset.id) ||
        Object.hasOwn(asset, 'p') || Object.hasOwn(asset, 'u')) {
      throw new Error('Допустимы только векторные слои')
    }
    byId.set(asset.id, asset)
  }
  let layerBudget = 220
  function checkLayers(list: VectorLayer[], path: string[]) {
    if (path.length > 10) throw new Error('Слишком глубокая вложенность TGS')
    for (const layer of list) {
      if (--layerBudget < 0 || !layer || ![0, 3, 4].includes(layer.ty ?? -1)) {
        throw new Error('Допустимы только векторные слои')
      }
      if (layer.ty === 0) {
        const id = layer.refId ?? ''
        const asset = byId.get(id)
        if (!asset || path.includes(id)) throw new Error('Неверная композиция TGS')
        checkLayers(asset.layers, [...path, id])
      }
    }
  }
  checkLayers(layers, [])
}

export async function readStickerAnimation(blob: Blob): Promise<StickerAnimation> {
  if (blob.size > 64 * 1024) throw new Error('TGS должен занимать не более 64 КБ')
  const stream = blob.stream().pipeThrough(new DecompressionStream('gzip')).getReader()
  const decoder = new TextDecoder('utf-8', { fatal: true })
  let size = 0
  let text = ''
  try {
    while (true) {
      const { done, value } = await stream.read()
      if (done) break
      size += value.byteLength
      if (size > 1024 * 1024) throw new Error('Слишком большой стикер')
      text += decoder.decode(value, { stream: true })
    }
    const data: unknown = JSON.parse(text + decoder.decode())
    validateVectorData(data)
    return data
  } finally {
    await stream.cancel().catch(() => {})
  }
}
