import { EMOJI_PICKER_GROUPS } from './emojiPickerData'
import { EMOJI_SUGGESTIONS } from './emojiSuggestions'

export type EmojiAnnotations = Record<string, string[]>

export function normalizeMediaSearch(value: string): string {
  return value.normalize('NFKC').toLowerCase().replace(/ё/g, 'е').replace(/[\ufe0e\ufe0f]/g, '').trim().replace(/\s+/g, ' ')
}

const pickerItems = EMOJI_PICKER_GROUPS.flatMap(group => group.items)
const englishNames = new Map(pickerItems.map(item => [normalizeMediaSearch(item.emoji), item.name]))
const shortcuts = new Map(EMOJI_SUGGESTIONS.map(item => [normalizeMediaSearch(item.emoji), item.keywords]))

// Unicode CLDR 48.2.3 ru annotations and annotationsDerived, projected onto
// the emoji in our picker. See /emoji-annotations-license.txt.
let annotationLoad: Promise<EmojiAnnotations> | undefined
export function loadEmojiAnnotations(): Promise<EmojiAnnotations> {
  return annotationLoad ??= import('./emojiAnnotations.ru.json').then(module => module.default).catch(() => ({}))
}

export function emojiTerms(emoji: string, annotations: EmojiAnnotations): string[] {
  const key = normalizeMediaSearch(emoji)
  return [emoji, englishNames.get(key) ?? '', ...(annotations[key] ?? []), ...(shortcuts.get(key) ?? [])]
}

export function mediaSearchScore(query: string, fields: string[]): number {
  const needle = normalizeMediaSearch(query)
  if (!needle) return 1
  const haystacks = fields.map(normalizeMediaSearch)
  if (haystacks.includes(needle)) return 4
  if (haystacks.some(field => field.startsWith(needle))) return 3
  if (haystacks.some(field => field.includes(needle))) return 2
  return needle.split(' ').every(word => haystacks.some(field => field.includes(word))) ? 1 : 0
}

export function mediaTextFields(text: string, annotations: EmojiAnnotations): string[] {
  const emoji = normalizeMediaSearch(text).match(/\p{Regional_Indicator}{2}|[0-9#*]\u20e3|\p{Extended_Pictographic}(?:\p{Emoji_Modifier}|\u200d\p{Extended_Pictographic})*/gu)
  return [text, ...(emoji ?? []).flatMap(symbol => emojiTerms(symbol, annotations))]
}

const gifAliases: readonly (readonly [string, string])[] = [
  ['кот кошка котик котики котенок котята', 'cat'],
  ['пес собака собачка щенок щенки', 'dog'],
  ['смех смешно смеюсь ржу хаха', 'laughing'],
  ['слезы плачу плакать грусть', 'crying'],
  ['аплодисменты хлопаю браво', 'clapping'],
  ['обнимашки обнимаю объятия', 'hug'],
  ['привет здрасьте пока', 'waving'],
  ['поцелуй целую чмок', 'kiss'],
  ['сюрприз удивление удивлен', 'surprised'],
  ['праздник поздравляю ура', 'celebration'],
  ['танец танцы танцую', 'dancing'],
  ['салют фейерверк фейерверки', 'fireworks'],
  ['любовь сердечки сердечко сердце', 'heart'],
  ['сон спать сплю', 'sleeping'],
  ['спасибо благодарю', 'thank you'],
]

export function englishMediaQuery(query: string, annotations: EmojiAnnotations): string | undefined {
  const needle = normalizeMediaSearch(query)
  if (!/\p{Script=Cyrillic}/u.test(needle)) return
  const alias = gifAliases.find(([words]) => words.split(' ').includes(needle))
  if (alias) return alias[1]

  let keywordMatch: string | undefined
  for (const [emoji, terms] of Object.entries(annotations)) {
    const name = englishNames.get(emoji)
    if (!name) continue
    if (normalizeMediaSearch(terms[0] ?? '') === needle) return name
    if (!keywordMatch && terms.some(term => normalizeMediaSearch(term) === needle)) keywordMatch = name
  }
  return keywordMatch
}
