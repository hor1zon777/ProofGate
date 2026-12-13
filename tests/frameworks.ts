import { createRoot } from 'react-dom/client'
import { createElement } from 'react'
import { createApp } from 'vue'
import { ProofGateForm } from '../examples/ProofGateReact'
import ProofGateVue from '../examples/ProofGateVue.vue'

export function mount(kind: 'react' | 'vue' | 'button', site: string) {
  const target = document.createElement('main')
  document.body.replaceChildren(target)
  if (kind === 'vue') createApp(ProofGateVue, { site }).mount(target)
  else if (kind === 'react') createRoot(target).render(createElement(ProofGateForm, { site }))
  else {
    target.innerHTML =
      '<form method="post" action="/submit"><div id="verify"></div><button type="submit" id="send">提交</button></form>'
    window.ProofGate.render('#verify', {
      site,
      mode: 'button',
      trigger: '#send',
      challenge: '/captcha/challenge',
    })
  }
}
