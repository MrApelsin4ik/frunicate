import { englishMediaQuery, loadEmojiAnnotations } from './mediaSearch'

export const maxGifBytes = 12 * 1024 * 1024

export interface CatalogGif {
  id: number
  name: string
  url: string
  preview: string
  source: string
  credit: string
}

interface CommonsPage {
  pageid: number
  title: string
  index: number
  imageinfo?: {
    mime: string
    size: number
    duration?: number
    url: string
    thumburl?: string
    descriptionurl: string
    extmetadata?: Record<string, { value: string }>
  }[]
}

function fromHost(url: string, ...hosts: string[]) {
  try {
    const parsed = new URL(url)
    return parsed.protocol === 'https:' && hosts.includes(parsed.hostname)
  } catch {
    return false
  }
}

function plain(html: string) {
  const title = document.createElement('textarea')
  title.innerHTML = html.replace(/<[^>]*>/g, '').replaceAll('<', '&lt;')
  return title.value.trim().slice(0, 170)
}

async function searchCommons(query: string, signal: AbortSignal): Promise<CatalogGif[]> {
  const params = new URLSearchParams({
    action: 'query', origin: '*', format: 'json', formatversion: '2',
    generator: 'search', gsrnamespace: '6', gsrlimit: '25',
    gsrsearch: `${query.trim().slice(0, 120)} filemime:image/gif`,
    prop: 'imageinfo', iiprop: 'url|mime|size|extmetadata', iiurlwidth: '200',
    iiextmetadatafilter: 'Artist|LicenseShortName|LicenseUrl',
  })
  const response = await fetch(`https://commons.wikimedia.org/w/api.php?${params}`, { signal, referrerPolicy: 'no-referrer' })
  if (!response.ok) throw new Error('Каталог GIF временно недоступен')
  const data = await response.json() as { query?: { pages?: CommonsPage[] }; error?: unknown }
  if (data.error) throw new Error('Каталог GIF временно недоступен')
  return (data.query?.pages ?? []).sort((a, b) => a.index - b.index).flatMap(page => {
    const image = page.imageinfo?.[0]
    if (!image || image.mime !== 'image/gif' || image.size > maxGifBytes || !image.duration
      || !fromHost(image.url, 'upload.wikimedia.org') || !fromHost(image.descriptionurl, 'commons.wikimedia.org')) return []
    const license = image.extmetadata?.LicenseShortName?.value ?? ''
    const licenseUrl = image.extmetadata?.LicenseUrl?.value ?? ''
    const publicDomain = /^(?:(?:public domain|общественное достояние)$|cc0(?:\s|$))/i.test(license)
    const attributed = /^CC BY(?:-SA)? \d+(?:\.\d+)?$/i.test(license) && /^https?:\/\/creativecommons\.org\//i.test(licenseUrl)
    if (!publicDomain && !attributed) return []
    const author = plain(image.extmetadata?.Artist?.value ?? '')
    if (attributed && !author) return []
    const name = page.title.replace(/^File:/, '').replace(/\.gif$/i, '').slice(0, 170)
    const source = image.descriptionurl
    const credit = [name, author, license, source, attributed ? licenseUrl : ''].filter(Boolean).join(' · ')
    return [{
      id: page.pageid, name, url: image.url, preview: image.thumburl && fromHost(image.thumburl, 'thumb.wikimedia.org', 'upload.wikimedia.org')
        ? image.thumburl : image.url, source, credit,
    }]
  })
}

export async function searchGifCatalog(query: string, signal: AbortSignal): Promise<CatalogGif[]> {
  if (!/\p{Script=Cyrillic}/u.test(query)) return searchCommons(query, signal)
  const english = englishMediaQuery(query, await loadEmojiAnnotations())
  if (!english) return searchCommons(query, signal)
  const results = await Promise.allSettled([searchCommons(query, signal), searchCommons(english, signal)])
  if (results.every(result => result.status === 'rejected')) throw new Error('Каталог GIF временно недоступен')
  const unique = new Map<number, CatalogGif>()
  for (const result of results) {
    if (result.status === 'fulfilled') for (const item of result.value) unique.set(item.id, item)
  }
  return [...unique.values()].slice(0, 25)
}

export async function fetchCatalogGif(item: CatalogGif): Promise<File> {
  const response = await fetch(item.url, { referrerPolicy: 'no-referrer' })
  if (!response.ok) throw new Error('Не удалось загрузить GIF')
  const blob = await response.blob()
  if (blob.size > maxGifBytes || blob.type !== 'image/gif') throw new Error('Файл недоступен в формате GIF')
  return new File([blob], item.name + '.gif', { type: 'image/gif' })
}
