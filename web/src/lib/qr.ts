import QRCode from 'qrcode'

/** Builds the shareable "add me" link this account's QR code encodes --
 * opening it (see App.svelte's #/add/{username} route) adds the contact
 * directly if the opener is already logged in. */
export function profileShareLink(username: string): string {
  return `${location.origin}/#/add/${encodeURIComponent(username)}`
}

export function toDataUrl(text: string): Promise<string> {
  return QRCode.toDataURL(text, { width: 240, margin: 1 })
}

/** Pulls a username out of either a full share link or a bare username
 * typed/pasted into the manual fallback input. */
export function parseShareLink(input: string): string | undefined {
  const trimmed = input.trim()
  if (!trimmed) return undefined
  const match = trimmed.match(/#\/add\/([^/?#]+)/)
  if (match) return decodeURIComponent(match[1])
  if (/^[a-zA-Z0-9_.]{3,32}$/.test(trimmed)) return trimmed
  return undefined
}
