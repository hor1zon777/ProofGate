// Node.js 22+ | A separate business server. Secrets stay on this server.
import { createServer } from 'node:http'
import { randomBytes, randomInt, timingSafeEqual } from 'node:crypto'
import { pathToFileURL } from 'node:url'

const random = () => randomBytes(24).toString('base64url')
// Optional delivery must use the authenticated account's already bound
// channel, with its own rate limit and authorization on the business server.
export function example({ origin, service, site, secret, deliverAlternative }) {
  const sessions = new Map()
  if (!site || !secret)
    throw new Error('Provide PROOFGATE_SITE and PROOFGATE_SECRET in the server environment')
  if (!/^[a-zA-Z0-9_-]+$/.test(site) || new URL(service).origin !== service)
    throw new Error('Invalid configuration')
  const action = 'contact'
  async function call(route, data) {
    const response = await fetch(service + '/v1/' + route, {
      method: 'POST',
      headers: { Authorization: 'Bearer ' + secret, 'Content-Type': 'application/json' },
      body: JSON.stringify({ site, ...data }),
      signal: AbortSignal.timeout(5000),
      redirect: 'error',
    })
    return { status: response.status, body: await response.json() }
  }
  // In production persist each event in the business transaction.
  async function receipt(operation, result) {
    const data = { operation, event: random(), kind: 'business', result }
    for (let i = 0; i < 2; i++) {
      const response = await call('feedback', data).catch(() => null)
      if (response?.status === 200) return
    }
  }
  return createServer(async (req, res) => {
    const send = (status, payload) => {
      res.writeHead(status, {
        'content-type': 'application/json;charset=utf-8',
        'cache-control': 'no-store',
      })
      res.end(JSON.stringify(payload))
    }
    try {
      if (req.headers.host !== new URL(origin).host) return send(400, { success: false })
      if (req.method === 'GET' && req.url === '/') {
        res.writeHead(200, { 'content-type': 'text/html;charset=utf-8', 'cache-control': 'no-store' })
        return res.end(
          `<!doctype html><html lang="zh-CN"><head><meta charset="UTF-8">
    <title>ProofGate · 独立站点示例</title><meta name="viewport" content="width=device-width,initial-scale=1">
    <style>body{font:15px system-ui;background:#f4f7fc;color:#17274a;margin:0;padding:14vh 16px}
    main{width:330px;max-width:100%;margin:auto}h1{font-size:24px}p{color:#637289}
    button{width:100%;border:0;background:#315af1;color:white;padding:12px;border-radius:7px;margin:16px auto;font:inherit}
    button:disabled{opacity:.5}output{color:#147c67}</style></head>
    <body><main><h1>站点接入示例</h1><p>此页面由独立的业务服务器提供。</p>
    <form><div id="pow"></div><button disabled>提交表单</button></form><output aria-live="polite"></output>
    <form id="other" hidden><label>业务验证口令<input autocomplete="one-time-code" inputmode="numeric" required maxlength="8" pattern="[0-9]{8}"></label><button>验证口令并提交</button><button type="button" id="abandon">放弃本次操作</button></form></main>
    <script src="` +
            service +
            `/sdk/1.4.1/proofgate.js"></script>
    <script>
     const button=document.querySelector('button'),output=document.querySelector('output')
     const widget=ProofGate.render('#pow',{site:'` +
            site +
            `',challenge:'/captcha/challenge',
      onAlternative:${deliverAlternative ? 'startOther' : 'undefined'},
      onSuccess(){button.disabled=false},onExpire(){button.disabled=true},onError(message){output.textContent=message}})
     const other=document.querySelector('#other')
     async function businessPost(path,data){
       const r=await fetch(path,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)})
       return r.ok&&(await r.json()).success===true
     }
     async function startOther(){
       button.disabled=true
       try{
         if(await businessPost('/alternative/start',{})){
           other.hidden=false
           other.querySelector('input').focus()
           output.textContent='请输入已绑定渠道收到的一次性口令'
           return
         }
       }catch{}
       output.textContent='无法使用替代验证，请联系业务方'
     }
     document.querySelector('#abandon').onclick=async()=>{
       try{if(await businessPost('/alternative/abandon',{})){
        other.hidden=true;output.textContent='本次操作已放弃';widget.reset()
       }}catch{output.textContent='请求未完成，请重试'}
     }
     other.onsubmit=async ev=>{
       ev.preventDefault()
       const input=other.querySelector('input')
       try{
         if(await businessPost('/alternative/submit',{code:input.value})){
           other.hidden=true
           output.textContent='业务端独立核验通过'
           return
         }
       }catch{}finally{input.value=''}
       output.textContent='口令无效或已过期'
     }
     document.querySelector('form').onsubmit=async ev=>{
      ev.preventDefault();button.disabled=true
      try{
       const token=new FormData(ev.target).get('proofgate-token')
       const r=await fetch('/submit',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({token})})
       const result=await r.json()
       output.textContent=r.ok&&result.success?'服务端复验通过':'验证失败，请重试'
      }catch{output.textContent='网络异常，请重试'}finally{widget.reset()}
     }
    </script></body></html>`,
        )
      }
      if (
        req.method !== 'POST' ||
        req.headers.origin !== origin ||
        (req.headers['content-type'] !== 'application/json' &&
          !(req.url === '/submit' && req.headers['content-type'] === 'application/x-www-form-urlencoded'))
      )
        return send(403, { success: false })
      let raw = ''
      for await (const chunk of req) {
        raw += chunk
        if (raw.length > 4096) return send(413, { success: false })
      }
      let input
      try {
        input =
          req.headers['content-type'] === 'application/x-www-form-urlencoded'
            ? { token: new URLSearchParams(raw).get('proofgate-token') }
            : JSON.parse(raw)
      } catch {
        return send(400, { success: false })
      }
      const cookie = req.headers.cookie?.match(/(?:^|; *)pc_example=([\w-]{32})(?:;|$)/)?.[1]
      const now = Date.now()
      for (const [id, row] of sessions) if (row.expires <= now) sessions.delete(id)
      if (req.url === '/captcha/challenge') {
        if (sessions.size >= 5000) return send(503, { success: false })
        const session = cookie && sessions.has(cookie) ? cookie : random(),
          operation = random()
        const result = await call('challenges', {
          origin,
          action,
          operation,
          remoteIp: req.socket.remoteAddress,
          session,
        })
        if (result.status === 200) {
          sessions.set(session, { operation, expires: now + 10 * 60 * 1000 })
          res.setHeader(
            'Set-Cookie',
            'pc_example=' + session + '; HttpOnly; SameSite=Strict; Path=/; Max-Age=600',
          )
        }
        return send(result.status, result.body)
      }
      if (deliverAlternative && req.url === '/alternative/start') {
        // Also works before a user starts PoW. Obtain a normal issuance
        // decision so that hard quotas, blocks and step-up still apply.
        const session = cookie && sessions.has(cookie) ? cookie : random()
        let row = sessions.get(session)
        if (!row) {
          if (sessions.size >= 5000) return send(503, { success: false })
          const operation = random()
          const decision = await call('challenges', {
            origin,
            action,
            operation,
            session,
            remoteIp: req.socket.remoteAddress,
          })
          if (decision.status !== 200) return send(403, { success: false })
          row = { operation, expires: now + 10 * 60 * 1000 }
          sessions.set(session, row)
          res.setHeader(
            'Set-Cookie',
            'pc_example=' + session + '; HttpOnly; SameSite=Strict; Path=/; Max-Age=600',
          )
        }
        if (row.busy || row.started) return send(409, { success: false })
        row.started = true
        const code = String(randomInt(100000000)).padStart(8, '0')
        const delivered = await deliverAlternative({ req, operation: row.operation, action, code })
        if (delivered !== true || sessions.get(session) !== row) {
          await receipt(row.operation, 'failed')
          return send(403, { success: false })
        }
        row.other = { code, attempts: 0, until: Math.min(row.expires, now + 120000) }
        return send(200, { success: true })
      }
      if (deliverAlternative && req.url === '/alternative/abandon') {
        const row = sessions.get(cookie)
        if (!row?.other) return send(403, { success: false })
        sessions.delete(cookie)
        await receipt(row.operation, 'abandoned')
        return send(200, { success: true })
      }
      if (deliverAlternative && req.url === '/alternative/submit') {
        const row = sessions.get(cookie),
          challenge = row?.other
        if (
          !challenge ||
          row.busy ||
          challenge.until <= now ||
          challenge.attempts++ >= 5 ||
          typeof input?.code !== 'string' ||
          !/^\d{8}$/.test(input.code) ||
          !timingSafeEqual(Buffer.from(input.code), Buffer.from(challenge.code))
        ) {
          if (challenge && challenge.attempts >= 5) {
            sessions.delete(cookie)
            await receipt(row.operation, 'failed')
          }
          return send(403, { success: false })
        }
        sessions.delete(cookie)
        await receipt(row.operation, 'completed')
        return send(200, { success: true, method: 'business' })
      }
      if (req.url === '/submit') {
        const row = sessions.get(cookie)
        if (!row || row.busy || row.started || typeof input.token !== 'string')
          return send(403, { success: false })
        row.busy = true
        const { operation } = row
        const { status, body } = await call('siteverify', { origin, action, operation, token: input.token })
        if (
          status !== 200 ||
          !body.success ||
          body.operation !== operation ||
          body.site !== site ||
          body.action !== action ||
          body.origin !== origin
        )
          return send(403, { success: false })
        if (sessions.get(cookie) !== row) return send(403, { success: false })
        sessions.delete(cookie)
        // A real application still checks authorization, quotas and business idempotency here.
        await call('feedback', { operation, event: random(), kind: 'completed' }).catch(() => {})
        return send(200, { success: true })
      }
      send(404, { success: false })
    } catch {
      send(503, { success: false, message: '验证服务暂不可用' })
    }
  })
}
if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const port = Number(process.env.PORT || 9090)
  const origin = 'http://127.0.0.1:' + port
  const server = example({
    origin,
    service: process.env.PROOFGATE_ORIGIN || process.env.POW_ORIGIN || 'http://127.0.0.1:8787',
    site: process.env.PROOFGATE_SITE || process.env.POW_SITE,
    secret: process.env.PROOFGATE_SECRET || process.env.POW_SECRET,
  })
  server.listen(port, '127.0.0.1', () => console.log(origin))
}
