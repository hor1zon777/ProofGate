<script setup lang="ts">
import { ref, computed } from 'vue'
import { Check, Copy, KeyRound, BookOpen } from '@lucide/vue'
import { app, type Site } from './app'
const props = defineProps<{ origin: string; site?: Site }>()
const copied = ref(-1),
  failed = ref(false)
const blocks = computed(() => [
  {
    title: '业务后端签发挑战',
    text: '在你的服务器实现 POST /captcha/challenge。生成新的随机操作 ID，和当前会话、业务目标一起保存在服务器端。下例中的会话、对象请传入匿名标识。把接口返回的完整挑战 JSON 原样交给网页。',
    code:
      `POST ` +
      props.origin +
      `/v1/challenges
Authorization: Bearer <仅服务端保存的 Secret Key>
Content-Type: application/json

` +
      JSON.stringify(
        {
          site: props.site?.id || '你的 Site Key',
          origin: props.site?.origins[0] || 'https://app.example.com',
          action: props.site?.actions[0] || 'login',
          operation: '<本次操作的随机 ID>',
          remoteIp: '<可信来源 IP>',
          session: '<匿名会话 ID>',
          subject: '<匿名账号 ID>',
        },
        null,
        2,
      ),
  },
  {
    title: '在网页中嵌入组件',
    text: '将容器放入业务表单。通过后，表单会自动带上名为 proofgate-token 的隐藏字段。交互模式（点击、自动、托管、无感）在控制台「站点管理 → 外观与交互」统一配置并由服务端下发，无需在前端传入 mode；如需绑定外部提交按钮，可传入 trigger。通过 onAlternative 提供键盘可用的其他验证入口，由业务服务器独立核验。环境不支持时不能直接放行。',
    code:
      '<div id="pow"></div>\n<script src="' +
      props.origin +
      (app.sdk?.path || '/sdk/1.4.1/proofgate.js') +
      '"' +
      (app.sdk?.integrity ? ' integrity="' + app.sdk.integrity + '" crossorigin="anonymous"' : '') +
      '><' +
      '/script>\n<script>\n  ProofGate.render("#pow", {\n    site: "' +
      (props.site?.id || '你的 Site Key') +
      '",\n    challenge: "/captcha/challenge",\n    theme: "auto"\n  })\n<' +
      '/script>',
  },
  {
    title: '在业务后端核销票据',
    text: '从当前会话取出预期操作 ID，核对业务目标，再提交票据。只有收到 HTTP 200 且 success 为 true 才能继续业务校验。票据只能使用一次。',
    code:
      'POST ' +
      props.origin +
      '/v1/siteverify\nAuthorization: Bearer <仅服务端保存的 Secret Key>\nContent-Type: application/json\n\n' +
      JSON.stringify(
        {
          site: props.site?.id || '你的 Site Key',
          origin: props.site?.origins[0] || 'https://app.example.com',
          action: props.site?.actions[0] || 'login',
          operation: '<服务端保存的操作 ID>',
          token: '<表单中的 proofgate-token>',
        },
        null,
        2,
      ),
  },
])
async function copy(i: number) {
  failed.value = false
  try {
    await navigator.clipboard.writeText(blocks.value[i].code)
    copied.value = i
    setTimeout(() => (copied.value = -1), 2000)
  } catch {
    failed.value = true
  }
}
</script>
<template>
  <div class="guide stack">
    <div class="spread wrap">
      <h2>网页 SDK {{ app.sdk?.version || '1.4.1' }}</h2>
      <a :href="origin + (app.sdk?.path || '/sdk/1.4.1/proofgate.js')" class="link" download="proofgate.js">
        下载固定版本
      </a>
    </div>
    <div class="notice">
      <KeyRound />
      <span>
        在控制台创建站点，添加允许的网页来源和业务动作。Secret Key 只保存在业务服务器上，网页仅使用 Site
        Key。
      </span>
    </div>
    <p v-if="failed" role="alert">无法访问剪贴板，请手动选择代码。</p>
    <section v-for="(block, i) in blocks" :key="i">
      <h3>{{ i + 1 }}. {{ block.title }}</h3>
      <p>{{ block.text }}</p>
      <div class="code-wrap">
        <button @click="copy(i)">
          <Check v-if="copied === i" />
          <Copy v-else />
          {{ copied === i ? '已复制' : '复制' }}
        </button>
        <pre>{{ block.code }}</pre>
      </div>
    </section>
    <div class="notice">
      <BookOpen />
      操作、会话和对象标识使用 16 至 96 位字母、数字、下划线或连字符。收到 step_up_required
      时，业务端须另行核实身份。更多说明见项目中的接入文档。
    </div>
  </div>
</template>
<style scoped>
.guide p {
  font-size: 13px;
  margin: 7px 0 12px;
  line-height: 1.8;
}
.code-wrap {
  position: relative;
  padding: 19px 20px;
  border-radius: 10px;
  color: #e2e8f0;
  background: #0f172a;
  font-size: 13px;
  line-height: 1.72;
}
.code-wrap button {
  position: absolute;
  right: 10px;
  top: 10px;
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: white;
  padding: 6px 10px;
  border-radius: 7px;
  border: 1px solid #ffffff26;
  transition: background-color var(--fast);
  background: #ffffff12;
}
.code-wrap button:hover {
  background: #ffffff26;
}
.code-wrap pre {
  padding-right: 76px;
}
.code-wrap svg {
  width: 14px;
  height: 14px;
}
@media (max-width: 600px) {
  .code-wrap {
    padding: 48px 14px 14px;
  }
  .code-wrap pre {
    padding: 0;
    font-size: 12px;
  }
}
</style>
