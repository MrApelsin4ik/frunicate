// Deterministic HSL color from a username, for the initials-fallback
// avatar -- same person always gets the same color across sessions/devices
// without storing anything.
export function avatarColor(seed: string): string {
  let hash = 0
  for (let i = 0; i < seed.length; i++) {
    hash = (hash << 5) - hash + seed.charCodeAt(i)
    hash |= 0
  }
  const hue = Math.abs(hash) % 360
  return `hsl(${hue}, 55%, 40%)`
}

export function initial(displayName: string): string {
  return displayName.trim().slice(0, 1).toUpperCase() || '?'
}
