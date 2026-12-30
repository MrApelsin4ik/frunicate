// Settings renders as an overlay on top of the current screen rather than a
// route -- navigating to it used to swap out the whole App.svelte switch,
// which unmounted CallView (and with it the live MeshCall/peer connections)
// whenever it was opened mid-call.
class SettingsOverlayStore {
  open = $state(false)

  show() {
    this.open = true
  }

  hide() {
    this.open = false
  }
}

export const settingsOverlay = new SettingsOverlayStore()
