export type Challenge = {
  parameters: {
    data: {
      measurement?: string
      issuedAtMs?: string
      site: string
      origin: string
      action: string
      id: string
      profile?: string
      steps?: string
      desktopMs?: string
      memoryKiB?: string
      lowPower?: string
      mobileMs?: string
      duty?: string
      interaction?: 'auto' | 'click'
    }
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
  | 'ready'
  | 'confirm'
  | 'issuing'
  | 'working'
  | 'paused'
  | 'cancelled'
  | 'solving'
  | 'solved'
  | 'expired'
  | 'error'
export interface Update {
  phase: Phase
  algorithm?: string
  ms?: number
  waitMs?: number
  timings?: { issueMs: number; wasmMs: number; pausedMs: number; verifyMs: number; cached?: boolean }
  message?: string
  code?: string
  id?: string
}
export type Widget = { reset(): void; cancel(): void; execute(): void; getToken(): string; destroy(): void }
export type Options = {
  site: string
  service?: string
  challenge: string | ((signal: AbortSignal) => Promise<Challenge>)
  theme?: 'light' | 'dark' | 'auto'
  mode?: 'click' | 'interactive' | 'auto' | 'managed' | 'invisible' | 'button'
  trigger?: string | HTMLButtonElement
  language?: 'zh-CN' | 'en' | 'auto'
  size?: 'normal' | 'compact'
  refresh?: 'auto' | 'manual'
  onAlternative?: () => void
  onState?: (event: Update) => void
  onSuccess?: (token: string) => void
  onError?: (message: string, code?: string) => void
  onExpire?: () => void
}
declare global {
  interface Window {
    ProofGate: { version: string; render: (target: HTMLElement | string, options: Options) => Widget }
  }
}
