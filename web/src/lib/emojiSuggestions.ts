// A small hand-picked emoji dictionary for typed suggestions -- typing
// `:слов` or `:word` in the composer matches against these keywords. This
// is plain built-in data (emoji + names), not scraped from anywhere -- see
// the animated-stickers scope note in Phase H28: there's no license-clean
// source of real sticker packs to pull in, so this covers the emoji half
// only, which doesn't have that problem.
export interface EmojiEntry {
  emoji: string
  keywords: string[]
}

export const EMOJI_SUGGESTIONS: EmojiEntry[] = [
  { emoji: '😀', keywords: ['smile', 'улыбка', 'радость', 'happy'] },
  { emoji: '😂', keywords: ['joy', 'laugh', 'смех', 'ржу', 'лол', 'lol'] },
  { emoji: '🤣', keywords: ['rofl', 'ржака', 'угар'] },
  { emoji: '😊', keywords: ['blush', 'смущение', 'улыбаюсь'] },
  { emoji: '😍', keywords: ['love', 'влюблен', 'сердечки', 'обожаю'] },
  { emoji: '😘', keywords: ['kiss', 'поцелуй'] },
  { emoji: '😉', keywords: ['wink', 'подмигивание'] },
  { emoji: '😎', keywords: ['cool', 'круто', 'очки'] },
  { emoji: '🤔', keywords: ['think', 'думаю', 'хм', 'hmm'] },
  { emoji: '😐', keywords: ['neutral', 'нейтрально'] },
  { emoji: '😑', keywords: ['expressionless', 'пофиг'] },
  { emoji: '😒', keywords: ['unamused', 'скепсис'] },
  { emoji: '😢', keywords: ['cry', 'грусть', 'плачу', 'sad'] },
  { emoji: '😭', keywords: ['sob', 'рыдаю', 'слёзы'] },
  { emoji: '😡', keywords: ['angry', 'злость', 'бешенство'] },
  { emoji: '😱', keywords: ['scream', 'шок', 'ужас', 'omg'] },
  { emoji: '😴', keywords: ['sleep', 'сон', 'спать'] },
  { emoji: '🥱', keywords: ['yawn', 'зевота', 'скучно'] },
  { emoji: '🤯', keywords: ['mindblown', 'взрыв мозга'] },
  { emoji: '🥳', keywords: ['party', 'праздник', 'вечеринка'] },
  { emoji: '😇', keywords: ['angel', 'ангел', 'святой'] },
  { emoji: '🙃', keywords: ['upsidedown', 'наоборот'] },
  { emoji: '😅', keywords: ['sweat', 'неловко', 'фух'] },
  { emoji: '🤗', keywords: ['hug', 'обнимашки'] },
  { emoji: '🤝', keywords: ['handshake', 'рукопожатие', 'договорились'] },
  { emoji: '👍', keywords: ['thumbsup', 'лайк', 'класс', 'good'] },
  { emoji: '👎', keywords: ['thumbsdown', 'дизлайк', 'плохо'] },
  { emoji: '👏', keywords: ['clap', 'аплодисменты', 'браво'] },
  { emoji: '🙏', keywords: ['pray', 'спасибо', 'пожалуйста', 'thanks'] },
  { emoji: '💪', keywords: ['muscle', 'сила', 'качок'] },
  { emoji: '👋', keywords: ['wave', 'привет', 'пока', 'hi', 'bye'] },
  { emoji: '✌️', keywords: ['victory', 'peace', 'мир'] },
  { emoji: '🤞', keywords: ['fingerscrossed', 'удачи'] },
  { emoji: '❤️', keywords: ['heart', 'сердце', 'любовь', 'love'] },
  { emoji: '💔', keywords: ['brokenheart', 'разбитое сердце'] },
  { emoji: '🔥', keywords: ['fire', 'огонь', 'круто', 'жара'] },
  { emoji: '✨', keywords: ['sparkles', 'блеск', 'магия'] },
  { emoji: '🎉', keywords: ['party', 'праздник', 'ура', 'congrats'] },
  { emoji: '🎂', keywords: ['cake', 'торт', 'др', 'birthday'] },
  { emoji: '🎁', keywords: ['gift', 'подарок'] },
  { emoji: '⭐', keywords: ['star', 'звезда'] },
  { emoji: '💯', keywords: ['100', 'сто', 'точно'] },
  { emoji: '✅', keywords: ['check', 'готово', 'done', 'ок'] },
  { emoji: '❌', keywords: ['cross', 'нет', 'ошибка', 'no'] },
  { emoji: '❓', keywords: ['question', 'вопрос'] },
  { emoji: '❗', keywords: ['exclamation', 'важно'] },
  { emoji: '💡', keywords: ['idea', 'идея', 'лампочка'] },
  { emoji: '⏰', keywords: ['alarm', 'будильник', 'время'] },
  { emoji: '☕', keywords: ['coffee', 'кофе'] },
  { emoji: '🍕', keywords: ['pizza', 'пицца'] },
  { emoji: '🍺', keywords: ['beer', 'пиво'] },
  { emoji: '🐱', keywords: ['cat', 'кот', 'кошка'] },
  { emoji: '🐶', keywords: ['dog', 'собака', 'пёс'] },
  { emoji: '🚀', keywords: ['rocket', 'ракета', 'запуск'] },
  { emoji: '💻', keywords: ['laptop', 'ноутбук', 'компьютер'] },
  { emoji: '📱', keywords: ['phone', 'телефон'] },
  { emoji: '🎮', keywords: ['game', 'игра', 'геймпад'] },
  { emoji: '🎵', keywords: ['music', 'музыка'] },
  { emoji: '📷', keywords: ['camera', 'камера', 'фото'] },
  { emoji: '💰', keywords: ['money', 'деньги'] },
  { emoji: '🚗', keywords: ['car', 'машина'] },
  { emoji: '✈️', keywords: ['plane', 'самолёт'] },
  { emoji: '🏠', keywords: ['house', 'дом'] },
  { emoji: '🌙', keywords: ['moon', 'луна'] },
  { emoji: '☀️', keywords: ['sun', 'солнце'] },
  { emoji: '🌧️', keywords: ['rain', 'дождь'] },
]

export function searchEmoji(query: string, limit = 8): EmojiEntry[] {
  const q = query.toLowerCase().trim()
  if (!q) return []
  const results = EMOJI_SUGGESTIONS.filter((e) => e.keywords.some((k) => k.includes(q)))
  return results.slice(0, limit)
}
