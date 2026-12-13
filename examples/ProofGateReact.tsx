'use client'
import { useEffect, useRef, useState } from 'react'
import type { Widget } from '../web/protocol'

// Load /sdk/1.4.1/proofgate.js before mounting. The business server must
// verify the submitted proofgate-token before executing the protected action.
export function ProofGateForm({ site }: { site: string }) {
  const container = useRef<HTMLDivElement>(null)
  const [ready, setReady] = useState(false)
  const [message, setMessage] = useState('')
  useEffect(() => {
    setReady(false)
    setMessage('')
    const widget: Widget = window.ProofGate.render(container.current!, {
      site,
      mode: 'managed',
      challenge: '/captcha/challenge',
      theme: 'auto',
      language: 'auto',
      onState: ({ phase }) => {
        setReady(phase === 'solved')
        setMessage('')
      },
      onError: (message) => setMessage(message),
    })
    return () => widget.destroy()
  }, [site])
  return (
    <form method="post" action="/submit">
      <div ref={container} />
      <p aria-live="polite">{message}</p>
      <button disabled={!ready} type="submit">
        提交
      </button>
    </form>
  )
}
