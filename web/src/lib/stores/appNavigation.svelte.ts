type NavigationPanel = 'menu' | 'conference' | 'qr' | 'logout'

export const appNavigation = {
  get panel() { return panel },
  open(next: NavigationPanel) { panel = next },
  close() { panel = undefined },
}

let panel = $state<NavigationPanel>()
