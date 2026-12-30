const normalize = (text: string) => text.trim().toLowerCase().replaceAll('ё', 'е').replace(/\s+/g, ' ')
const words = (text: string) => text.match(/[\p{L}\p{N}]+/gu) ?? []

function oneEdit(left: string[], right: string[]) {
  const [a, b] = left.length <= right.length ? [left, right] : [right, left]
  if (b.length - a.length > 1) return false
  let i = 0
  while (i < a.length && a[i] === b[i]) i++
  if (i === a.length) return true
  if (a.length < b.length) return a.slice(i).join('') === b.slice(i + 1).join('')
  if (a.slice(i + 1).join('') === b.slice(i + 1).join('')) return true
  return a[i] === b[i + 1] && a[i + 1] === b[i] && a.slice(i + 2).join('') === b.slice(i + 2).join('')
}

export function matchMessageSearch(query: string) {
  const q = normalize(query)
  const terms = words(q)
  return (text: string) => {
    const t = normalize(text)
    if (t.includes(q)) return 3
    if (!terms.length) return 0
    let rank = 2
    let tokens: string[] | undefined
    for (const term of terms) {
      if (t.includes(term)) continue
      const chars = [...term]
      if (chars.length < 4) return 0
      tokens ??= words(t)
      if (!tokens.some(word => oneEdit(chars, [...word]))) return 0
      rank = 1
    }
    return rank
  }
}
