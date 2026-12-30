export type ContourPoint = [x: number, y: number]
export type ContourEdge = [start: ContourPoint, end: ContourPoint]
export type ContourShape = 'circle' | 'rectangle' | 'triangle'

export const CONTOUR_SIZE = 300
export const MAX_CONTOUR_POINTS = 600
const EPSILON = 1e-7

function subtract(a: ContourPoint, b: ContourPoint): ContourPoint {
  return [a[0] - b[0], a[1] - b[1]]
}

function cross(a: ContourPoint, b: ContourPoint): number {
  return a[0] * b[1] - a[1] * b[0]
}

function mix(a: ContourPoint, b: ContourPoint, t: number): ContourPoint {
  return [a[0] + t * (b[0] - a[0]), a[1] + t * (b[1] - a[1])]
}

function within(t: number) {
  return t >= -EPSILON && t <= 1 + EPSILON
}

function project(a: ContourPoint, b: ContourPoint, point: ContourPoint) {
  const [dx, dy] = subtract(b, a)
  return ((point[0] - a[0]) * dx + (point[1] - a[1]) * dy) / (dx * dx + dy * dy)
}

function key([x, y]: ContourPoint) {
  return Math.round(x * 1000) + ',' + Math.round(y * 1000)
}

export function pointDistance(a: ContourPoint, b: ContourPoint) {
  return Math.hypot(a[0] - b[0], a[1] - b[1])
}

export function edgeDistance([a, b]: ContourEdge, point: ContourPoint) {
  const t = Math.max(0, Math.min(1, project(a, b, point)))
  return pointDistance(mix(a, b, t), point)
}

export function edgesForPath(points: ContourPoint[], closed = false): ContourEdge[] {
  if (points.length < 2) return []
  const path = closed ? [...points, points[0]] : points
  const edges: ContourEdge[] = []
  for (let index = 1; index < path.length; index++) {
    const [a, b] = [path[index - 1], path[index]]
    const count = Math.ceil(pointDistance(a, b) / 6)
    for (let step = 0; step < count; step++) edges.push([mix(a, b, step / count), mix(a, b, (step + 1) / count)])
  }
  return edges.filter(([a, b]) => key(a) !== key(b))
}

export function shapeEdges(shape: ContourShape, a: ContourPoint, b: ContourPoint): ContourEdge[] {
  const [left, right] = [Math.min(a[0], b[0]), Math.max(a[0], b[0])]
  const [top, bottom] = [Math.min(a[1], b[1]), Math.max(a[1], b[1])]
  if (right - left < 6 || bottom - top < 6) return []
  if (shape === 'rectangle') return edgesForPath([[left, top], [right, top], [right, bottom], [left, bottom]], true)
  const midX = (left + right) / 2
  if (shape === 'triangle') return edgesForPath([[midX, top], [right, bottom], [left, bottom]], true)
  const radius = Math.min(right - left, bottom - top) / 2
  const midY = (top + bottom) / 2
  const points: ContourPoint[] = Array.from({ length: 64 }, (_, index) => {
    const angle = (index * Math.PI * 2) / 64
    return [midX + radius * Math.cos(angle), midY + radius * Math.sin(angle)]
  })
  return edgesForPath(points, true)
}

/** Split at crossing points so the segment eraser can stop at each junction. */
export function splitContourEdges(edges: ContourEdge[]): ContourEdge[] {
  const cuts = edges.map(() => [0, 1])
  for (let i = 0; i < edges.length; i++) {
    const [a, b] = edges[i]
    const direction = subtract(b, a)
    for (let j = i + 1; j < edges.length; j++) {
      const [c, d] = edges[j]
      const otherDirection = subtract(d, c)
      const offset = subtract(c, a)
      const determinant = cross(direction, otherDirection)
      if (Math.abs(determinant) < EPSILON) {
        if (Math.abs(cross(offset, direction)) < EPSILON) {
          cuts[i].push(project(a, b, c), project(a, b, d))
          cuts[j].push(project(c, d, a), project(c, d, b))
        }
        continue
      }
      const t = cross(offset, otherDirection) / determinant
      const u = cross(offset, direction) / determinant
      if (within(t) && within(u)) {
        cuts[i].push(t)
        cuts[j].push(u)
      }
    }
  }
  const unique = new Map<string, ContourEdge>()
  for (let index = 0; index < edges.length; index++) {
    const [a, b] = edges[index]
    const range = cuts[index].filter(t => t >= 0 && t <= 1).sort((x, y) => x - y)
    for (let cut = 1; cut < range.length; cut++) {
      const point = mix(a, b, range[cut - 1])
      const next = mix(a, b, range[cut])
      const p = key(point)
      const n = key(next)
      if (p === n) continue
      unique.set(p < n ? p + ':' + n : n + ':' + p, [point, next])
    }
  }
  return [...unique.values()]
}

function vertices(edges: ContourEdge[]) {
  const result = new Map<string, number[]>()
  edges.forEach((edge, index) => {
    for (const point of edge) {
      const id = key(point)
      const neighbors = result.get(id) ?? []
      neighbors.push(index)
      result.set(id, neighbors)
    }
  })
  return result
}

export function eraseContourSegment(edges: ContourEdge[], point: ContourPoint, radius: number): ContourEdge[] {
  let selected = -1
  let nearest = radius
  for (let index = 0; index < edges.length; index++) {
    const distance = edgeDistance(edges[index], point)
    if (distance >= nearest) continue
    nearest = distance
    selected = index
  }
  if (selected === -1) return edges

  const adjacency = vertices(edges)
  const removed = new Set([selected])
  for (const endpoint of edges[selected]) {
    let node = key(endpoint)
    let previous = selected
    while (adjacency.get(node)?.length === 2) {
      const next = adjacency.get(node)!.find(index => index !== previous)!
      if (removed.has(next)) break
      removed.add(next)
      node = key(edges[next][0]) === node ? key(edges[next][1]) : key(edges[next][0])
      previous = next
    }
  }
  return edges.filter((_, index) => !removed.has(index))
}

function closedEdges(edges: ContourEdge[]): ContourEdge[] {
  const adjacency = vertices(edges)
  const degree = new Map([...adjacency].map(([id, links]) => [id, links.length]))
  const leaves = [...degree].filter(([, count]) => count === 1).map(([id]) => id)
  const removed = new Set<number>()
  for (let index = 0; index < leaves.length; index++) {
    const id = leaves[index]
    for (const link of adjacency.get(id) ?? []) {
      if (removed.has(link)) continue
      removed.add(link)
      const [a, b] = edges[link]
      const other = key(a) === id ? key(b) : key(a)
      const count = (degree.get(other) ?? 0) - 1
      degree.set(other, count)
      if (count === 1) leaves.push(other)
    }
  }
  return edges.filter((_, index) => !removed.has(index))
}

/** Keep one simple closed region after removing strokes that cannot enclose an area. */
export function closedContour(edges: ContourEdge[]): ContourPoint[] | undefined {
  if (edges.length < 3 || edges.length > MAX_CONTOUR_POINTS) return
  edges = closedEdges(edges)
  if (edges.length < 3) return
  const adjacency = vertices(edges)
  if ([...adjacency.values()].some(links => links.length !== 2)) return
  const loop: ContourPoint[] = [edges[0][0]]
  let point = edges[0][1]
  let previous = 0
  while (key(point) !== key(loop[0]) && loop.length <= edges.length) {
    loop.push(point)
    const id = key(point)
    const next = adjacency.get(id)!.find(index => index !== previous)!
    const [a, b] = edges[next]
    point = key(a) === id ? b : a
    previous = next
  }
  if (loop.length !== edges.length || key(point) !== key(loop[0])) return
  const area = Math.abs(loop.reduce((sum, point, index) => sum + cross(point, loop[(index + 1) % loop.length]), 0)) / 2
  if (area < CONTOUR_SIZE ** 2 * 0.01) return
  return loop.map(([x, y]) => [x / CONTOUR_SIZE, y / CONTOUR_SIZE])
}

export function closeContourGap(edges: ContourEdge[]): ContourEdge[] | undefined {
  const adjacency = vertices(edges)
  const tips = [...adjacency].filter(([, links]) => links.length === 1).map(([id, [index]]) => {
    const [a, b] = edges[index]
    return key(a) === id ? a : b
  })
  if (tips.length !== 2) return
  const connected = splitContourEdges([...edges, ...edgesForPath(tips)])
  if (closedContour(connected)) return connected
}

export function contourClipPath(contour: unknown): string | undefined {
  if (!Array.isArray(contour) || contour.length < 3 || contour.length > MAX_CONTOUR_POINTS) return
  if (!contour.every(point => Array.isArray(point) && point.length === 2 &&
    point.every(value => typeof value === 'number' && Number.isFinite(value) && value >= 0 && value <= 1))) return
  return 'polygon(' + contour.map(([x, y]) => `${(x * 100).toFixed(3)}% ${(y * 100).toFixed(3)}%`).join(', ') + ')'
}
