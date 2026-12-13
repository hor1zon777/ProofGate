export type Challenge = {
  parameters: {
    data: { site: string; origin: string; action: string; id: string; mobileMs?: string; duty?: string }
    salt: string
    nonce: string
    keyPrefix: string
    keyLength: number
    cost: number
    memoryCost?: number
    parallelism?: number
    algorithm: string
    expiresAt: number
  }
  signature: string
}
export interface Solution {
  counter: number
  derivedKey: string
  time: number
}
export type Phase =
  'ready' | 'issuing' | 'working' | 'paused' | 'cancelled' | 'solving' | 'solved' | 'expired' | 'error'
export interface Update {
  phase: Phase
  algorithm?: string
  ms?: number
  message?: string
  id?: string
}
export type Widget = { reset(): void; cancel(): void; execute(): void; getToken(): string; destroy(): void }
export type Options = {
  site: string
  service?: string
  challenge: string | ((signal: AbortSignal) => Promise<Challenge>)
  theme?: 'light' | 'dark' | 'auto'
  mode?: 'click' | 'auto'
  onState?: (event: Update) => void
  onSuccess?: (token: string) => void
  onError?: (message: string) => void
  onExpire?: () => void
}
declare global {
  interface Window {
    PowCaptcha: { render: (target: HTMLElement | string, options: Options) => Widget }
  }
}
