const signature = Uint8Array.of(137, 80, 78, 71, 13, 10, 26, 10)
const encoder = new TextEncoder()
const decoder = new TextDecoder()
const maxStickerBytes = 512 * 1024

function pngChunk(type: string, content: Uint8Array): Uint8Array<ArrayBuffer> {
  const output = new Uint8Array(content.byteLength + 12)
  const view = new DataView(output.buffer)
  view.setUint32(0, content.byteLength)
  output.set(encoder.encode(type), 4)
  output.set(content, 8)
  let crc = 0xffffffff
  for (const byte of output.subarray(4, -4)) {
    crc ^= byte
    for (let bit = 0; bit < 8; bit++) crc = (crc >>> 1) ^ ((crc & 1) ? 0xedb88320 : 0)
  }
  view.setUint32(output.byteLength - 4, crc ^ 0xffffffff)
  return output
}

function frameData(bytes: ArrayBuffer) {
  const view = new DataView(bytes)
  const raw = new Uint8Array(bytes)
  const payloads: Uint8Array[] = []
  let header: Uint8Array | undefined
  let animated = false
  for (let position = 8; position + 12 <= bytes.byteLength;) {
    const length = view.getUint32(position)
    const type = decoder.decode(raw.subarray(position + 4, position + 8))
    const content = raw.subarray(position + 8, position + 8 + length)
    if (type === 'IHDR') header = content
    if (type === 'IDAT') payloads.push(content)
    if (type === 'acTL') animated = true
    position += length + 12
  }
  if (!header || !payloads.length) throw new Error('Не удалось обработать изображение')
  return { header, payloads, animated }
}

function pngBlob(canvas: HTMLCanvasElement): Promise<Blob> {
  return new Promise((resolve, reject) => canvas.toBlob(blob => {
    if (blob) resolve(blob)
    else reject(new Error('Не удалось сохранить PNG'))
  }, 'image/png'))
}

async function fitImage(canvas: HTMLCanvasElement, context: CanvasRenderingContext2D, file: File) {
  const bitmap = await createImageBitmap(file)
  const scale = Math.min(canvas.width / bitmap.width, canvas.height / bitmap.height, 1)
  const width = bitmap.width * scale
  const height = bitmap.height * scale
  context.clearRect(0, 0, canvas.width, canvas.height)
  context.drawImage(bitmap, (canvas.width - width) / 2, (canvas.height - height) / 2, width, height)
  bitmap.close()
  return pngBlob(canvas)
}

export async function createRasterSticker(files: File[], frameDelay: number): Promise<File> {
  if (!files.length || files.length > 12) throw new Error('Выберите от 1 до 12 изображений')
  if (files.some(file => file.size > 15 * 1024 * 1024)) throw new Error('Исходное изображение больше 15 МБ')
  if (files.length === 1 && /\.(gif|apng|webp)$/i.test(files[0].name)) return files[0]
  if (files.length === 1 && /\.png$/i.test(files[0].name)) {
    const data = frameData(await files[0].arrayBuffer())
    if (data.animated) return files[0]
  }
  if (files.length > 1 && files.some(file => !/\.(png|webp)$/i.test(file.name))) {
    throw new Error('Для покадровой анимации выберите PNG или WebP')
  }

  const canvas = document.createElement('canvas')
  const context = canvas.getContext('2d')
  if (!context) throw new Error('Редактор изображений недоступен')
  const name = files[0].name.replace(/\.[^.]+$/, '')
  const dimensions = files.length === 1 ? [512, 384, 256] : [320, 256, 192, 128]
  for (const size of dimensions) {
    canvas.width = canvas.height = size
    if (files.length === 1) {
      const blob = await fitImage(canvas, context, files[0])
      if (blob.size <= maxStickerBytes) return new File([blob], name + '.png', { type: 'image/png' })
      continue
    }
    const parts: BlobPart[] = [signature]
    const animation = new Uint8Array(8)
    new DataView(animation.buffer).setUint32(0, files.length)
    let sequence = 0
    for (const [i, file] of files.entries()) {
      const frame = frameData(await (await fitImage(canvas, context, file)).arrayBuffer())
      if (i === 0) parts.push(pngChunk('IHDR', frame.header), pngChunk('acTL', animation))
      const control = new Uint8Array(26)
      const fields = new DataView(control.buffer)
      fields.setUint32(0, sequence++)
      fields.setUint32(4, size)
      fields.setUint32(8, size)
      fields.setUint16(20, Math.min(2000, Math.max(60, frameDelay)))
      fields.setUint16(22, 1000)
      parts.push(pngChunk('fcTL', control))
      for (const data of frame.payloads) {
        if (i === 0) {
          parts.push(pngChunk('IDAT', data))
        } else {
          const payload = new Uint8Array(4 + data.length)
          new DataView(payload.buffer).setUint32(0, sequence++)
          payload.set(data, 4)
          parts.push(pngChunk('fdAT', payload))
        }
      }
    }
    parts.push(pngChunk('IEND', new Uint8Array()))
    const file = new File(parts, name + '.apng', { type: 'image/png' })
    if (file.size <= maxStickerBytes) return file
  }
  throw new Error('Стикер больше 512 КБ. Выберите меньше кадров или уменьшите изображения.')
}
