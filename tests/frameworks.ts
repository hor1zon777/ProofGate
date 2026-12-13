import { createRoot } from 'react-dom/client'
import { createElement } from 'react'
import { createApp } from 'vue'
import { PowCaptchaForm } from '../examples/PowCaptchaReact'
import PowCaptchaVue from '../examples/PowCaptchaVue.vue'

export function mount(kind: 'react' | 'vue' | 'button', site: string) {
  const target = document.createElement('main')
  document.body.replaceChildren(target)
  if (kind === 'vue') createApp(PowCaptchaVue, { site }).mount(target)
  else if (kind === 'react') createRoot(target).render(createElement(PowCaptchaForm, { site }))
  else {
    target.innerHTML =
      '<form method="post" action="/submit"><div id="verify"></div><button type="submit" id="send">提交</button></form>'
    window.PowCaptcha.render('#verify', {
      site,
      mode: 'button',
      trigger: '#send',
      challenge: '/captcha/challenge',
    })
  }
}
