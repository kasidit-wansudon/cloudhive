import { ref } from 'vue'

export interface Notification {
  id: string
  type: 'success' | 'error' | 'info' | 'warning'
  title: string
  message?: string
  duration: number
}

const notifications = ref<Notification[]>([])
let idCounter = 0

function addNotification(type: Notification['type'], title: string, message?: string, duration = 5000) {
  const id = `notification-${++idCounter}`
  const notification: Notification = { id, type, title, message, duration }
  notifications.value.push(notification)

  if (duration > 0) {
    setTimeout(() => {
      dismiss(id)
    }, duration)
  }

  return id
}

function dismiss(id: string) {
  const index = notifications.value.findIndex((n) => n.id === id)
  if (index > -1) {
    notifications.value.splice(index, 1)
  }
}

function clearAll() {
  notifications.value = []
}

export function useNotification() {
  function success(title: string, message?: string, duration?: number) {
    return addNotification('success', title, message, duration)
  }

  function error(title: string, message?: string, duration?: number) {
    return addNotification('error', title, message, duration ?? 8000)
  }

  function info(title: string, message?: string, duration?: number) {
    return addNotification('info', title, message, duration)
  }

  function warning(title: string, message?: string, duration?: number) {
    return addNotification('warning', title, message, duration ?? 6000)
  }

  return {
    notifications,
    success,
    error,
    info,
    warning,
    dismiss,
    clearAll,
  }
}
