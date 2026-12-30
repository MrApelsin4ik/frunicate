// Lightweight "approximate" search -- not a full fuzzy-distance algorithm
// (no Levenshtein), just subsequence matching: every character of the
// query has to appear in the target in order, but not necessarily
// contiguously. That's enough to forgive typos/skipped letters ("смбщ"
// still finds "сообщение") without pulling in a matching library, and it's
// the same trick VS Code's command palette uses.
export function fuzzyMatch(query: string, target: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  const t = target.toLowerCase()
  // Plain substring is the common case and cheaper to check first --
  // subsequence matching alone would also accept it, this just short-circuits.
  if (t.includes(q)) return true
  let qi = 0
  for (let ti = 0; ti < t.length && qi < q.length; ti++) {
    if (t[ti] === q[qi]) qi++
  }
  return qi === q.length
}

/** Higher is a better match -- exact substring beats subsequence, and an
 * earlier match position beats a later one. Used to rank search results,
 * not to decide inclusion (see fuzzyMatch for that). */
export function fuzzyScore(query: string, target: string): number {
  const q = query.trim().toLowerCase()
  if (!q) return 0
  const t = target.toLowerCase()
  const idx = t.indexOf(q)
  if (idx !== -1) return 1000 - idx
  return 0
}
