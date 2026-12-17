import { api, APIError } from './app'

export async function passkey(label?: string, code?: string) {
  if (
    !window.PublicKeyCredential?.parseCreationOptionsFromJSON ||
    !PublicKeyCredential.parseRequestOptionsFromJSON
  )
    throw new APIError('unsupported', '请在支持通行密钥的新版浏览器中使用 HTTPS 域名或 localhost。')
  const path = label ? 'security/passkeys/' : 'passkey/'
  const { id, options } = await api<{
    id: string
    options: { publicKey: PublicKeyCredentialCreationOptionsJSON & PublicKeyCredentialRequestOptionsJSON }
  }>(path + 'start', { code })
  let credential
  try {
    credential = label
      ? await navigator.credentials.create({
          publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options.publicKey),
        })
      : await navigator.credentials.get({
          publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(options.publicKey),
        })
  } catch {
    throw new APIError('cancelled', '通行密钥验证未完成，请检查验证器和管理域名，或使用动态口令。')
  }
  if (!credential) throw new APIError('cancelled', '验证已取消')
  await api(path + 'finish/' + id + (label ? '?label=' + encodeURIComponent(label) : ''), credential)
}
