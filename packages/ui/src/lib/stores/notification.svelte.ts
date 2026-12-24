import { copyText } from '../clipboard'

export interface ToastAction {
  label: string
  onClick: () => void
}

export interface Toast {
  id: string
  message: string
  type: 'info' | 'success' | 'warning' | 'error'
  details?: string
  actions?: ToastAction[]
}

class NotificationStore {
  notifications = $state<Toast[]>([])
  private timers = new Map<string, { duration: number; timer?: ReturnType<typeof setTimeout> }>()

  push(message: string, type: Toast['type'] = 'info', opts?: Pick<Toast, 'details' | 'actions'> & { duration?: number }): string {
    const { duration = 5000, ...rest } = opts ?? {}
    const id = crypto.randomUUID()
    this.notifications = [...this.notifications, { id, message, type, ...rest }]
    this.timers.set(id, { duration })
    this.release(id)
    return id
  }

  /** Keeps a toast while the user is at it; release lets it go after its whole time again. */
  hold(id: string) {
    clearTimeout(this.timers.get(id)?.timer)
  }

  release(id: string) {
    const t = this.timers.get(id)
    if (!t) return
    clearTimeout(t.timer)
    t.timer = setTimeout(() => this.dismiss(id), t.duration)
  }

  success(message: string, details?: string) {
    this.push(message, 'success', { details })
  }

  error(message: string, details?: string) {
    this.push(message, 'error', {
      details,
      actions: [
        {
          label: 'Copy',
          onClick: () => copyText(details ? `${message}\n${details}` : message),
        },
      ],
    })
  }

  dismiss(id: string) {
    this.hold(id)
    this.timers.delete(id)
    this.notifications = this.notifications.filter((n) => n.id !== id)
  }
}

export const notificationStore = new NotificationStore()
