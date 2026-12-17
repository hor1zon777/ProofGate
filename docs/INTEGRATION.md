# 站点接入

## 先跑通一个独立站点

启动 ProofGate 后，在控制台新建站点，允许来源填 `http://127.0.0.1:9090`，业务动作填 `contact`。保存仅显示一次的两项配置。在另外的终端进入项目根目录，使用下面的命令运行本地示例。请在临时终端中提供开发站点密钥。

```powershell
$env:PROOFGATE_SITE = Read-Host "Site Key"
$secret = Read-Host "Secret Key" -AsSecureString
$env:PROOFGATE_SECRET = [System.Net.NetworkCredential]::new('', $secret).Password
try { node .\examples\site.mjs } finally { Remove-Item Env:\PROOFGATE_SECRET }
```

访问 [http://127.0.0.1:9090](http://127.0.0.1:9090)。网页来自 9090 端口，组件来自 8787 端口。示例通过独立的业务服务器申请挑战、核销票据和回传业务完成事件，不会发送短信、写入账号或联系外部服务。示例仅用于本地演示，业务会话使用有上限的进程内存。生产接入应使用业务系统已有的会话和持久化操作记录。

## 配置按动作区分的策略

1. 在「风控策略」选择目标站点和业务动作。点击「设置独立策略」会从默认策略复制当前参数。独立动作仍需符合站点的总签发配额。点击「恢复继承」后保存即可恢复使用默认策略。
2. 添加自定义规则，指定全部或任一条件成立。列表从上到下按顺序执行，第一条命中的执行规则生效，其上方仅观察规则记录命中。内置的追加验证不会被降级成加难。缺少信号时仅匹配「未知」，不参与数值比较。
3. 点击「历史模拟」在已记录的信号上回放规则。调整灰度生效比例后检查新旧处置差异。没有复核标签时不能推断误判率。模拟不包含 v1.2 之前没有记录信号的请求。
4. 「决策复核」可按挑战 ID 查询和标记正常、滥用。人工结论独立保留，并在分析中优先于业务回传。提交新版本会使本网站未完成的验证失效。删除业务动作时也会移除该动作的独立策略。

### 业务模板与评分

选择动作后可以直接套用模板，替换该动作的草稿，发布前可撤销。模板提供初始参数，需按实际流量调整。第一个匹配的执行规则生效，观察规则只记录命中。每层可组合 1–6 个条件或子组，含根组最多三层。生效时间包含起点，失效时间不含终点。每日时段使用 UTC，支持跨午夜。历史模拟按请求发生时间回放。

| 模板 | 计算量 | 会话 / 分钟 | 对象 / 分钟 | 冷却秒数 | 成本分 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 登录 | 450 | 10 | 8 | 0 | 5 |
| 注册 | 650 | 5 | 4 | 10 | 10 |
| 短信 | 800 | 3 | 2 | 60 | 25 |
| 邮件 | 550 | 5 | 3 | 30 | 15 |
| 下载 | 300 | 20 | 20 | 0 | 8 |
| 评论 | 350 | 12 | 8 | 2 | 3 |
| API | 250 | 40 | 40 | 0 | 0 |

风险分限制在 0–100。取 IP、会话和匿名对象本次签发前的最高额度使用百分比，加上管理员配置的业务成本分（0–30，留空不加分）。最近 10 分钟内，同动作、同匿名对象（缺省时按会话）的已确认滥用或未解出且到期的异常每次加 10 分，滥用再加 15 分，合计最多 60 分。没有确认滥用时，每条已确认正常记录减 2 分，最多减 6 分。人工复核优先于业务反馈。客户端性能、浏览器和设备不参与评分。

默认低于 20 分时使用 75% 计算量，最低 100。达到 20 分使用常规计算量。达到加难阈值时最多翻倍，上限 2500，managed 模式提示点击。达到追加验证阈值时交由业务端核验，100 分时拒绝。灰度比例控制执行处置，硬性配额与封禁持续生效。模拟使用历史使用率及当时已知信号，不回推新配额、用户行为、计算耗时或费用。未复核样本不计入已确认正常或滥用。

### 发布与回滚

发布前回放近 7 天最新 10,000 条决策。发布评估对照保存的预计追加验证或拒绝占比与当前版本实际占比。另按动作比较近 30 天新旧版相同灰度分组，各取最多 10,000 条。排除硬限制和距今不足新旧较长有效期两倍的样本。复核覆盖率为有正常或滥用结论的样本占比。正常完成率以已确认正常为分母，以其中回传 `completed` 的数量为分子。超时率以签发数为分母，以浏览器上报 `timeout` 的数量为分子。两组的流量和复核范围可能不同，结果不代表因果关系。

仅当生效比例为 1–99% 时可启用自动回滚。默认样本下限 100，可设 5–10,000。正常完成率下降 10 个百分点或超时率增加 5 个百分点为初始阈值，单项填 0 可关闭。服务每 10 秒检查有变更的动作。两版相应分母均达到样本下限且至少一项达到阈值时，恢复上一版整站策略，递增版本并记录 `policy.auto_rollback`。未完成的验证需重新开始。站点来源、动作清单、站点密钥和真实配额计数保持不变。自动回滚生成的版本不继续连锁回滚。

### 短信费用控制

[业务端示例](../examples/sms.mjs) 使用 Node.js 22.13+ 的 SQLite。每个计费账号使用独立持久化文件。业务端从已验证的会话读取操作 ID 和匿名号码标识，传入 `submit({operation, subject, token})`。`verify` 调用下文的 `siteverify` 并返回核销结果。`send` 在服务端查找绑定的接收号码并使用操作 ID 作为供应商幂等键，收到明确成功响应才返回 `true`。

`price` 和 `dailyBudget` 使用同一种最小货币单位的整数，`providerLimit` 是每日发送次数上限。每日 UTC 零点重新计费。核销后，发送前用一个写事务检查幂等、重发冷却、熔断、每日预算和供应商限额并预留费用。重复、额度不足或熔断时不调用供应商。默认冷却 60 秒，连续失败 3 次后熔断 300 秒。超时和结果不明的操作保留预留额度，需与供应商对账。上线前按实际短信分段及价格配置单次最大费用，并将同一账号的全部发送渠道接入同一账本。

## 站点凭据轮换

1. 平台管理员或该站点的密钥管理员在「站点管理」打开「密钥记录」，确认现有版本、到期时间和最近使用时间。升级保留旧密钥，老版本默认有签发、核销和业务反馈三项权限。
2. 选择「轮换密钥」，使用新口令确认。按需勾选 `challenges`、`siteverify` 和 `feedback`。这些权限分别用于签发、核销和业务结果回传。仅有签发权限的凭据无法核销票据。新版本会替代之前的版本，若各接口都在使用，应保留所需全部权限。
3. 生效时间按浏览器本地时区填写，最长可预约一年。控制台默认立即生效、重叠 15 分钟、有效期 90 天。0 天表示长期有效。重叠范围 0–1440 分钟，从新版本生效时起计算，旧版本原有到期时间不会被延长。无待接替版本时，站点密钥到期前 7 天会在告警中心提醒。每个站点同时最多有一个待生效版本。
4. 保存一次性展示的新密钥，写入业务服务器的凭据存储。在生效后分批切换实例，观察旧版最近使用时间和新版调用计数，确认签发、核销与业务反馈均正常。重叠期内任一有权限的有效版本均可完成同站点的核销。旧版本到期后请求返回 HTTP 403。
5. 泄露时使用「撤销密钥」。这会立即停用站点、作废全部旧凭据、取消待生效版本并使进行中的验证失效。重新生成密钥、更新接入端并复核配置后，由平台管理员重新启用站点。立即轮换且重叠为 0 也会作废未完成的验证。

不要把 `Authorization`、Cookie、请求体中的票据、原始会话或号码写入代理及业务日志。可参考 [OWASP 日志指南](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html)。

## 从旧名称迁移

旧脚本 `/powcaptcha.js` 和固定版本 1.4.0、1.4.1 继续提供原始文件，已接入的网页无需立即更改。迁移时请同步更新脚本地址、完整性值、调用名和业务端读取的表单字段。新脚本使用 `ProofGate.render`，隐藏字段为 `proofgate-token`。站点密钥、业务接口路径和票据校验方式保持不变。

## 接口约定

服务端接口均接收 JSON POST。每个业务请求都使用 `Authorization: Bearer <Secret Key>` 并在请求体中提供公开站点标识 `site`。签发和核销请求只从业务服务器发出。使用 HTTPS，限制超时，关闭跨主机重定向。不要把密钥写入浏览器、URL、监控事件或前端构建变量。

### 1. 业务后端签发挑战

在自己的业务域名上提供 `POST /captcha/challenge`。核对当前用户或匿名会话，实施来源及 CSRF 检查。生成新的加密随机操作 ID，在服务端把它与会话、动作和不可变目标绑定，再调用 `POST /v1/challenges`。

```json
{
  "site": "pc_REPLACE_WITH_SITE_KEY",
  "action": "login",
  "origin": "https://app.example.com",
  "operation": "m2mStg6uAe8uTaRN2W20d5fo",
  "remoteIp": "192.0.2.19",
  "session": "Rf1h3D2a0Lr9wWvccUmf80wa",
  "subject": "iByl5mC9rNyFs7PSj4F0LcLm"
}
```

- `origin` 为业务页面精确来源。必须与管理后台的允许来源一致，不含路径、查询参数或默认端口。公开站点使用 HTTPS。
- `action` 为已配置的业务动作，允许 1 至 32 位小写字母、数字、下划线和连字符，以小写字母开头。
- `operation` 每次签发都使用新值。用户重试时，旧操作应作废。不要把账号、密码或手机号拼入操作 ID。
- `session` 使用对当前会话稳定的随机匿名标识。不要发送原始登录 Cookie。
- `subject` 是业务对象的稳定匿名标识。`login` 与 `sms` 必填，其他动作可省略。可用业务服务器单独保管的密钥对标准化账号或号码做 HMAC，再编码为不带填充的 Base64URL。请勿发送明文号码。
- `operation`、`session`、`subject` 和反馈的 `event` 均使用 16 至 96 位字母、数字、下划线和连字符。示例值只展示格式。
- `remoteIp` 从服务端连接信息或已配置的可信代理获得，不直接采用用户提交的地址。

成功时把完整的挑战对象原样返回网页。挑战包含 `parameters` 和 `signature`。业务后端可将失败响应转换成站点自己的引导，尤其是 `step_up_required`。

### 2. 加载网页组件

```html
<form method="post" action="/submit">
  <div id="captcha"></div>
  <button id="submit" disabled>提交</button>
</form>
<script src="https://proofgate.example.com/sdk/1.4.1/proofgate.js"></script>
<script>
  const submit = document.querySelector('#submit')
  const challenge = ProofGate.render('#captcha', {
    site: 'pc_REPLACE_WITH_SITE_KEY',
    challenge: '/captcha/challenge',
    mode: 'click',
    theme: 'auto',
    onSuccess() { submit.disabled = false },
    onExpire() { submit.disabled = true },
    onError() { submit.disabled = true }
  })
</script>
```

站点使用 CSP 时，应在 `script-src` 和 `frame-src` 允许组件来源，将初始化代码放入业务自己的受信任脚本。SDK 默认以脚本所在来源作为组件服务地址。宿主可通过显式 `service` 选项指定 HTTPS 组件服务来源，以便自托管固定版本的 SDK。网页应在允许的来源下打开。组件不依赖第三方 Cookie。

| 参数或方法 | 含义 |
| --- | --- |
| `challenge` | 同源 POST 地址，或接收 AbortSignal 并返回挑战对象的异步函数。需自行附带业务鉴权及 CSRF 信息时使用函数 |
| `mode` | 默认 `click`。支持 `interactive`、`auto`、`managed`、`invisible`、`button` |
| `theme` | `light`、`dark` 或 `auto` |
| `onState` | 接收包含 `phase` 的状态对象。阶段为 ready、issuing、confirm、working、paused、cancelled、solving、solved、expired 和 error |
| `onSuccess(token)` | 收到短期票据，可继续提交。标准表单也可读取自动生成的隐藏字段 `proofgate-token` |
| `onError(message,code)`、`onExpire()` | 提示用户重试或转入等效的其他验证途径 |
| `getToken()`、`execute()`、`cancel()`、`reset()`、`destroy()` | 读取当前票据、触发计算、取消、重置状态、清理实例 |

组件内部使用单个 Web Worker 调用 Web Crypto 或 WASM。桌面活跃计算最多 5 秒，移动端可配置 1 至 5 秒，默认 4 秒。计算过程中可点击取消，页面隐藏时暂停。提交到 `/v1/solutions` 的答案由验证服务检查，成功后返回 `token`、`expires` 和 `ttl`。这一步无需业务密钥。正常集成直接使用 SDK。

### SDK 1.4.1 的交互选项

非固定版本的脚本地址为 `/proofgate.js`。长期部署建议使用控制台生成的固定版本 URL 及其 `integrity` 和 `crossorigin="anonymous"`。在页面里通过 `ProofGate.version` 检查加载的 SDK。固定版本只锁定加载脚本，iframe 内部实现随服务升级。宿主自己保存脚本时设置 `service` 为实际服务的精确来源。

| 模式 | 行为 |
| --- | --- |
| `click` / `interactive` | 用户点击验证框时才出题 |
| `auto` | 页面加载后出题并开始验证，显示验证框 |
| `managed` | 普通挑战自动开始，服务端判定需要加难时，等待用户点击确认后再开始。点击只影响交互，无法证明真人身份 |
| `invisible` | 自动执行，隐藏验证框。保留可访问的状态文本及重试入口，业务端应预先告知算力消耗 |
| `button` | 添加 `trigger: '#submit'` 绑定容器外的按钮。绑定表单提交按钮时，在收到前端票据后重新触发表单提交。普通按钮使用 `onSuccess` 提交。按钮初始状态需允许点击 |

在「站点管理 → 外观 → 组件尺寸」选择标准型（330 × 82）或紧凑型（258 × 60），保存后刷新接入页。紧凑型保留图标，隐藏品牌名称和辅助文字。使用 SDK 1.4.1 的网页省略 `size` 时跟随站点设置，显式指定 `size: 'compact'` 或 `size: 'normal'` 时以网页为准。固定使用 1.4.0 的站点需从接入指南更新脚本地址与完整性值才能跟随后台设置。

`language` 取 `zh-CN`、`en` 或 `auto`。`theme: 'auto'` 跟随系统浅色或深色。平台管理员可按站点设置品牌、图标和主题色。上传的图片在服务端校验并转成 PNG。组件外观公开展示，请勿上传个人数据。

默认 `refresh: 'manual'`。设置 `refresh: 'auto'` 后票据到期时会在可见页面重新申请挑战，按钮模式除外。提交完成或表单目标变化时调用 `reset()` 或 `destroy()`。设置 `onAlternative` 可显示其他验证方式按钮，业务服务器须独立校验替代路径。

参考 [Vue 组件](../examples/ProofGateVue.vue) 和 [React 组件](../examples/ProofGateReact.tsx)，通过 `site` 属性传入站点标识，接口和业务会话仍由服务器管理。前端仅引入 [TypeScript 类型](../web/protocol.ts)，使用站点 HTML 预先引入脚本。

### 3. 业务后端核销

收到表单后先检查业务会话、请求来源、动作、操作目标和权限。使用服务端已保存的预期上下文调用 `POST /v1/siteverify`。表单提供的唯一验证输入是票据。

```json
{
  "site": "pc_REPLACE_WITH_SITE_KEY",
  "origin": "https://app.example.com",
  "action": "login",
  "operation": "m2mStg6uAe8uTaRN2W20d5fo",
  "token": "<proofgate-token>"
}
```

只有 HTTP 200、`success` 为布尔真且返回的 `site`、`origin`、`action`、`operation` 与预期一致，才能进入后续业务处理。返回还包含 `risk` 和挑战 `id`。每个挑战只能解答一次，每张票据只能成功核销一次。过期、重复、上下文不匹配、网络异常、超时或解析失败均不得跳过校验。

用业务操作 ID 保证发送短信、下单等动作幂等。复验响应丢失时，先查业务状态，结果不确定时不重复执行。验证码平台不代管业务端的交易、账号验证或费用预算。

### 4. 反馈业务结果

`POST /v1/feedback` 接收已核销操作的业务结果。

```json
{
  "site": "pc_REPLACE_WITH_SITE_KEY",
  "operation": "m2mStg6uAe8uTaRN2W20d5fo",
  "event": "C8wpBuE0GBw9hPL5EyGawXcB",
  "kind": "completed"
}
```

`completed` 表示业务完成。`abuse` 和 `legitimate` 表示已复核的滥用或正常结果，同一操作只能有一个复核结论。相同事件 ID 和相同内容可安全重试。新的结果要使用新的事件 ID。在操作记录清理前回传，保留 30 天。在线事件日志可单独配置保留期。

### 常见返回码

| HTTP | code | 业务处理 |
| --- | --- | --- |
| 400 | invalid_input、invalid_proof、invalid_ticket | 检查请求，票据或挑战失效后发起新操作 |
| 403 | forbidden | 核对授权、站点状态、来源、动作与封禁 |
| 403 | step_up_required | 暂停当前动作，走业务端已绑定的通行密钥、MFA 或其他身份核验 |
| 409 | duplicate_operation、duplicate_feedback | 核对已提交的操作或反馈事件 |
| 429 | rate_limited | 降低频率并提示稍后再试 |
| 503 | unavailable | 维护或暂时不可用，拒绝继续受保护操作 |
