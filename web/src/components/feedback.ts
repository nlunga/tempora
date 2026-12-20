// Contexts for toasts and confirmation dialogs (providers live in ui.tsx).

import { createContext, useContext } from 'react'

export type ToastKind = 'success' | 'error' | 'info'

export interface ConfirmOptions {
  title: string
  body: string
  confirmLabel: string
  danger?: boolean
}

export const ToastContext = createContext<(kind: ToastKind, text: string) => void>(() => {})
export const ConfirmContext = createContext<(o: ConfirmOptions) => Promise<boolean>>(async () => false)

export function useToast() {
  return useContext(ToastContext)
}

export function useConfirm() {
  return useContext(ConfirmContext)
}
