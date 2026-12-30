import { mount } from 'svelte'
import { registerSW } from 'virtual:pwa-register'
import './app.css'
import App from './App.svelte'

// The default auto-injected registration script just calls
// navigator.serviceWorker.register() with no update handling at all --
// despite registerType: 'autoUpdate' in vite.config.ts, an already-open tab
// kept running the JS bundle from whenever it first loaded, indefinitely,
// since nothing ever told it a new version existed. This bit us repeatedly
// while iterating on fixes: testing against a stale cached build looks
// identical to the bug still being present. registerSW({ immediate: true })
// from the virtual module actually applies registerType: 'autoUpdate' as
// intended -- skips waiting and reloads the page once a new service worker
// takes control.
registerSW({ immediate: true })

const viewport = window.visualViewport
if (viewport) {
  const updateViewportHeight = () => {
    const height = viewport.scale === 1 && viewport.height < window.innerHeight - 1
      ? `${viewport.height}px`
      : ''
    document.documentElement.style.setProperty('--visible-app-height', height)
  }
  viewport.addEventListener('resize', updateViewportHeight)
  window.addEventListener('resize', updateViewportHeight)
  updateViewportHeight()
}

const app = mount(App, {
  target: document.getElementById('app')!,
})

export default app
