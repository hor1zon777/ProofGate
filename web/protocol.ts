export type Challenge = {
  parameters: {
    data: { site: string; origin: string; action: string; id: string }
    salt: string
    nonce: string
    keyPrefix: string
    keyLength: number
    cost: number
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
export type Phase = 'ready' | 'issuing' | 'working' | 'solving' | 'solved' | 'expired' | 'error'
export interface Update {
  phase: Phase
  ms?: number
  message?: string
  id?: string
}
export type Widget = { reset(): void; execute(): void; getToken(): string; destroy(): void }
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
