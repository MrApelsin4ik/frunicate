// How many "emoji clusters" a message is made of, if (and only if) it's
// nothing but emoji and whitespace -- used to size emoji-only messages up
// (Telegram-style: 1 emoji huge, 2-3 medium, otherwise normal text size).
// Returns 0 for anything that isn't purely emoji.
const EMOJI_CLUSTER = /^(\p{Extended_Pictographic}|\p{Emoji_Presentation}|[‍️]|\p{Regional_Indicator})+$/u

export function emojiOnlyCount(text: string): number {
  const trimmed = text.trim()
  if (!trimmed) return 0
  const clusters =
    typeof Intl !== 'undefined' && 'Segmenter' in Intl
      ? [...new Intl.Segmenter(undefined, { granularity: 'grapheme' }).segment(trimmed)].map((s) => s.segment)
      : [...trimmed]
  const meaningful = clusters.filter((c) => c.trim().length > 0)
  if (meaningful.length === 0) return 0
  for (const c of meaningful) {
    if (!EMOJI_CLUSTER.test(c)) return 0
  }
  return meaningful.length
}
