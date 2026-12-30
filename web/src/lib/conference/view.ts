// Remembers how the user last viewed a conference, so both the player and the
// export dialog open in the same arrangement and the export defaults to the
// view the user actually used (requirement 2026-12-09).
import type { Layout } from './archive'

export type ViewLayout = Layout | 'sidebar' | 'solo'
export interface ConferenceView {
  layout: ViewLayout
  includeChat: boolean
  hideCameras: boolean
  hideScreens: boolean
  hideBroadcasts: boolean
}

const DEFAULT_VIEW: ConferenceView = {
  layout: 'sidebar',
  includeChat: false,
  hideCameras: false,
  hideScreens: false,
  hideBroadcasts: false,
}

const key = (room: string) => `frunicate:conference-view:${room}`
const LAST_KEY = 'frunicate:conference-view:last'

export function loadConferenceView(room: string | null | undefined): ConferenceView {
  if (!room) return { ...DEFAULT_VIEW }
  try {
    const raw = localStorage.getItem(key(room)) ?? localStorage.getItem(LAST_KEY)
    if (raw) return { ...DEFAULT_VIEW, ...(JSON.parse(raw) as Partial<ConferenceView>) }
  } catch {
    // Storage is optional; the defaults are always safe.
  }
  return { ...DEFAULT_VIEW }
}

export function saveConferenceView(room: string | null | undefined, view: ConferenceView) {
  if (!room) return
  try {
    const raw = JSON.stringify(view)
    localStorage.setItem(key(room), raw)
    localStorage.setItem(LAST_KEY, raw)
  } catch {
    // Best-effort only.
  }
}

/** The export layout the stored view maps to: the server knows grid/speaker/screen. */
export function exportLayout(view: ConferenceView): Layout {
  // 'solo' has no server equivalent (the server composites every source), so
  // it falls back to the speaker arrangement, which is the closest match.
  if (view.layout === 'sidebar' || view.layout === 'solo') return 'speaker'
  return view.layout
}
