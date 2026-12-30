/**
 * Tile geometry for the recording player's layouts.
 *
 * Kept free of DOM and media types so the arrangement can be tested directly:
 * these numbers decide what a viewer actually sees, and an off-by-one here is
 * invisible until someone looks at a real recording.
 */

export type Layout = 'grid' | 'speaker' | 'screen' | 'sidebar' | 'solo'

export interface Tile {
  x: number
  y: number
  width: number
  height: number
}

/** Number of columns for a roughly square grid. */
export function gridColumns(count: number): number {
  return Math.max(1, Math.ceil(Math.sqrt(count)))
}

export function gridRows(count: number): number {
  return Math.max(1, Math.ceil(count / gridColumns(count)))
}

/**
 * Arrangement of `count` tiles in `layout` on a `width`x`height` canvas.
 * Returns full-canvas geometry for solo, and one tile per index otherwise.
 */
export function layoutTiles(layout: Layout, count: number, width: number, height: number): Tile[] {
  if (count <= 0) return []
  const full: Tile = { x: 0, y: 0, width, height }
  switch (layout) {
    case 'solo':
      return [full]
    case 'speaker':
    case 'sidebar': {
      // One main tile at three-quarters width, the rest stacked on the right.
      const main: Tile = { x: 0, y: 0, width: width * 3 / 4, height }
      if (count === 1) return [main]
      const rows = count - 1
      const side: Tile[] = []
      for (let i = 1; i < count; i++) {
        side.push({
          x: width * 3 / 4,
          y: (i - 1) * (height / rows),
          width: width / 4,
          height: height / rows,
        })
      }
      return [main, ...side]
    }
    case 'screen': {
      // Shared screen on top, camera strip along the bottom.
      const main: Tile = { x: 0, y: 0, width, height: height * 4 / 5 }
      if (count === 1) return [main]
      const columns = count - 1
      const strip: Tile[] = []
      for (let i = 1; i < count; i++) {
        strip.push({
          x: (i - 1) * (width / columns),
          y: height * 4 / 5,
          width: width / columns,
          height: height / 5,
        })
      }
      return [main, ...strip]
    }
    default: {
      const columns = gridColumns(count)
      const rows = gridRows(count)
      return Array.from({ length: count }, (_, i) => ({
        x: (i % columns) * (width / columns),
        y: Math.floor(i / columns) * (height / rows),
        width: width / columns,
        height: height / rows,
      }))
    }
  }
}
