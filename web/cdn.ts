export const ipHeaders = [
  'X-Real-IP',
  'X-Forwarded-For',
  'CF-Connecting-IP',
  'True-Client-IP',
  'Fastly-Client-IP',
  'CloudFront-Viewer-Address',
  'X-Client-IP',
]

export type CDNConfig = { enabled: boolean; proxy: string; ipHeader: string }
export type IPPreview = {
  peer: string
  active?: string
  forwarded: string
  effective: string
  trusted: boolean
  problem?: string
}
export type CDNStatus = { config: CDNConfig; current: IPPreview; override: boolean }
