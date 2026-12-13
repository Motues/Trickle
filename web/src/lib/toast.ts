import { reactive } from 'vue'

export type ToastKind = 'success' | 'error' | 'info'

export interface ToastItem {
  id: number
  kind: ToastKind
  message: string
}

const items = reactive<ToastItem[]>([])
const timers = new Map<number, number>()
let sequence = 0

function dismiss(id: number): void {
  const timer = timers.get(id)
  if (timer !== undefined) {
    window.clearTimeout(timer)
    timers.delete(id)
  }
  const index = items.findIndex((item) => item.id === id)
  if (index >= 0) items.splice(index, 1)
}

function push(kind: ToastKind, message: string, timeout = 4000): number {
  const id = ++sequence
  items.push({ id, kind, message })
  if (timeout > 0) {
    timers.set(
      id,
      window.setTimeout(() => dismiss(id), timeout),
    )
  }
  return id
}

/** Drops every toast, e.g. when the UI language changes mid-toast. */
function clear(): void {
  for (const timer of timers.values()) window.clearTimeout(timer)
  timers.clear()
  items.splice(0, items.length)
}

export const toast = {
  items,
  push,
  dismiss,
  clear,
  success(message: string): number {
    return push('success', message)
  },
  error(message: string): number {
    return push('error', message, 6000)
  },
  info(message: string): number {
    return push('info', message)
  },
}
