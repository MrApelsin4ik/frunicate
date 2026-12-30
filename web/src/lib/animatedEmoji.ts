const supported = new Set(['1f389', '1f440', '1f44b', '1f44d', '1f525', '1f600', '1f602', '1f60d', '1f60e', '1f622', '1f62d', '1f631', '1f914', '1f923', '1f970', '2764'])

export function animatedEmojiUrl(emoji: string): string | undefined {
  const id = Array.from(emoji.replaceAll('\uFE0F', ''), char => char.codePointAt(0)!.toString(16)).join('_')
  return supported.has(id) ? `/animated-emoji/${id}.webp` : undefined
}
