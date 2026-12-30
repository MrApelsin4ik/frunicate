// In-page toast queue -- rendered once by ToastHost.svelte, mounted
// globally in App.svelte, so any store (chat, etc.) can surface a
// dismissable notice without needing to be inside a particular view.
export interface Toast {
  id: number
  title: string
  body?: string
  action?: string
  onClick?: () => void
}

let nextId = 1

class ToastStore {
  toasts = $state<Toast[]>([])

  show(toast: Omit<Toast, 'id'>, timeoutMs = 5000) {
    const id = nextId++
    this.toasts = [...this.toasts, { ...toast, id }]
    setTimeout(() => this.dismiss(id), timeoutMs)
    return id
  }

  dismiss(id: number) {
    this.toasts = this.toasts.filter((t) => t.id !== id)
  }
}

export const toastStore = new ToastStore()
