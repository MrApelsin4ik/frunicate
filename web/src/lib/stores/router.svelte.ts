// Minimal hash router -- the app has too few screens to justify a routing
// library, and hash routing needs no server-side path handling at all.
class Router {
  hash = $state(window.location.hash || '#/')

  constructor() {
    window.addEventListener('hashchange', () => {
      this.hash = window.location.hash || '#/'
    })
  }

  get segments(): string[] {
    return this.hash.split('?')[0].replace(/^#\/?/, '').split('/').filter(Boolean)
  }

  navigate(path: string) {
    window.location.hash = path
  }
}

export const router = new Router()
