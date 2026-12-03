import { reactive } from 'vue'

export type ToastType = 'success' | 'error' | 'warning' | 'info'

export interface ToastItem {
  id: number
  type: ToastType
  message: string
  duration: number
}

let nextId = 0
export const toasts = reactive<ToastItem[]>([])

export function toast(type: ToastType, message: string, duration = 3000) {
  const id = ++nextId
  toasts.push({ id, type, message, duration })
  if (duration > 0) {
    setTimeout(() => {
      const idx = toasts.findIndex((t) => t.id === id)
      if (idx >= 0) toasts.splice(idx, 1)
    }, duration)
  }
}

export const toastSuccess = (msg: string, duration?: number) => toast('success', msg, duration)
export const toastError = (msg: string, duration?: number) => toast('error', msg, duration)
export const toastWarning = (msg: string, duration?: number) => toast('warning', msg, duration)
export const toastInfo = (msg: string, duration?: number) => toast('info', msg, duration)

export function removeToast(id: number) {
  const idx = toasts.findIndex((t) => t.id === id)
  if (idx >= 0) toasts.splice(idx, 1)
}
