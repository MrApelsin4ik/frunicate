const ROOM_ALPHABET = 'ABCDEFGHJKMNPQRSTUVWXYZ23456789'

export function randomRoomCode(len = 6): string {
  const bytes = crypto.getRandomValues(new Uint8Array(len))
  let out = ''
  for (const b of bytes) out += ROOM_ALPHABET[b % ROOM_ALPHABET.length]
  return out
}
