# PowCaptcha

自托管的网页工作量证明组件。Go 程序内置网页 SDK、验证服务和中文管理控制台，使用本机 SQLite 保存状态。运行发布包无需另装 Go、Node.js、Redis 或数据库服务。

## 在 Windows 上开始

1. 解压完整发布包。双击 **Start-PowCaptcha.cmd**，保留终端窗口。默认只监听本机的 127.0.0.1，按 Ctrl+C 可停止。
2. 打开[验证体验](http://127.0.0.1:8787/)。点击验证框，再点「提交验证」。日志展示真实的计算、出票和业务复验。切换为自动模式可以完整跑一遍。
3. 首次启动时打开本机 `data/SETUP.txt` 中的链接。它是一次性的，有效期 30 分钟。初始账号为 `admin`，没有默认密码。用支持 TOTP 的身份验证器扫码，设置至少 12 个字符的密码并填入 6 位口令。激活成功后程序会删除该文件。若尚未激活且链接过期，重启服务即可生成新链接。
4. 后续从[管理控制台](http://127.0.0.1:8787/admin)登录。已用过的动态口令不能复用，敏感操作需要等待下一枚口令。请保持手机与服务器时间同步。
5. 在「站点管理」添加自己的业务来源和动作，立即保存仅显示一次的 Secret Key。用「接入指南」查看示例。在「风控策略」中设定参数。

终端直接执行 `.\bin\powcaptcha.exe` 时使用**当前工作目录**下的 `data`，初始化链接会显示在终端。脚本会定位到脚本目录并启用 `-setup-file`，避免把一次性链接写入日志。请勿在两个目录分别启动后混用数据。运行中的实例已独占数据目录和监听端口。

Linux amd64 发布包解压后执行 `chmod +x ./bin/powcaptcha`，随后用 `./bin/powcaptcha -data ./data -setup-file` 启动。默认仍是本机监听。远程服务器部署时请使用受保护的 HTTPS 域名。

**先保管密钥。** 默认首次启动会创建 `data/master.key`。它保护验证签名、动态口令和加密备份，无法从备份包找回。请以安全方式单独保存，限制数据目录访问权限。不要将数据库目录、精简日志以外的运行数据、设置链接或密钥提交到代码仓库。

## 业务接入

参考 [接口与 SDK](docs/INTEGRATION.md)、[独立业务服务器示例](examples/site.mjs)、[Vue 组件](examples/PowCaptchaVue.vue)和 [React 组件](examples/PowCaptchaReact.tsx)。示例需要 Node.js 22 或更新版本。正式业务后端可以用任意支持 HTTPS 的语言。

| 位置 | 职责 |
| --- | --- |
| 业务服务器 | 创建操作 ID，在会话中绑定业务目标，凭站点密钥申请挑战 |
| 浏览器 | 加载 `/powcaptcha.js`，由独立 iframe 内的 Web Worker 求解 |
| 验证服务 | 验证 ALTCHA v2 的签名与答案，每道题最多签发一枚票据 |
| 业务服务器 | 使用预期操作、来源和动作核销票据，执行权限、限额及业务幂等检查 |
| 管理控制台 | 按站点、动作、策略版本和时间查看漏斗、风险命中和验证日志 |

PoW 能让自动化访问付出算力成本，不能证明操作者是真人。高价值动作还需要独立配额、身份验证和必要的人工复核。业务端确认完成或认定滥用后可调用反馈接口。没有回传时，控制台无法推断实际业务结果。

## 运行与部署

| 参数 | 作用 |
| --- | --- |
| `-addr` | 监听地址，默认 `127.0.0.1:8787` |
| `-data` | 专用数据目录，默认 `data`。只允许一个服务实例打开 |
| `-origin` | 组件公开来源，包含协议和非默认端口。不要加路径和结尾斜杠 |
| `-admin-origin` | 管理来源，默认沿用公开来源。生产建议使用独立、限制访问的管理域名 |
| `-cert` 和 `-key` | 直接终止 HTTPS 时使用的证书、私钥路径 |
| `-proxy` | 可信反向代理的一个精确 IP。代理应覆盖转发协议和真实客户端 IP |
| `-demo` | `auto` 默认仅在直接本机 HTTP 模式启用。可显式设为 `on` 或 `off` |
| `-setup-file` | 使用数据目录中的一次性设置文件，避免在终端输出设置链接 |
| `-master-key` | 可指定库外现有的 32 字节二进制主密钥文件。重启时必须继续提供同一文件 |
| `-replica` | 已挂载、可写的异机备份目录。只复制密文包，目录必须位于数据目录之外 |
| `-restore` | 离线恢复到不存在的新目录，配合 `-master-key` 使用 |
| `-recover-owner` | 本机紧急恢复。不保留现有登录能力，停用所有管理账号、清除登录和邀请并生成新管理员邀请。仅手动执行一次 |

### 反向代理部署示例

示例中的两个域名由同机反向代理终止 HTTPS。管理域名只向管理员网络开放。代理需原样保留外部 `Host`，将 `X-Forwarded-Proto` 覆盖为 `https`，将 `X-Real-IP` 覆盖为可信来源 IP，禁止外部直接访问内部端口。确保代理允许备份上传、下载所需的请求体大小和时间。公网部署关闭演示站。

```powershell
.\bin\powcaptcha.exe -addr 127.0.0.1:8787 -origin https://pow.example.com -admin-origin https://ops.example.com -proxy 127.0.0.1 -demo off -data D:\PowData -setup-file
```

运行时建议使用独立低权限系统账号。程序新建数据目录时，Windows 仅授权运行账户和 SYSTEM，Unix 使用 0700。已有目录的权限由部署者管理。SQLite 数据文件必须放在本机持久盘，WAL 需要同机共享状态。加密覆盖备份包和指定的秘密字段，在线数据库本身使用常规 SQLite 格式。需要全盘保护时应在系统层开启磁盘加密。

## 备份和恢复

打开「备份与恢复」，可立即生成快照、调整自动计划、保留指定副本、导入导出或试恢复。默认采用上海时区每天 03:00，保留最近 7 份自动备份和额外 4 个周备份。仅在服务运行时执行，错过后重启补做一次。副本状态显示「仅本机」表示尚未配置异机路径。

**恢复影响所有站点。** 先做试恢复，确认快照时间和差异。正式恢复需要备份编号和新的动态口令。详见[备份与故障恢复手册](docs/RECOVERY.md)。

## 可选的内存型 PoW

在风控策略中按站点或动作选择算法。默认 PBKDF2 不需要 WASM。仓库含预编译的 Rust 模块、源码和依赖锁。修改模块时先执行 `rustup target add wasm32-unknown-unknown`、`npm run build:wasm` 和 `node scripts/licenses.mjs`。通常的前端与 Go 构建不需要安装 Rust。具体参数与设备限制见[计算档位评估](docs/VERIFICATION.md)。

## 从源码构建

本项目使用 Go 1.26.6、Node.js 24 和锁定的 npm 依赖。构建前端后，Go 通过 embed 把静态资源打进二进制文件。

```powershell
npm ci
npm run bundle
go test ./...
go vet ./...
npm run test:browser
```

`npm run bundle` 生成 `bin/powcaptcha.exe` 或当前平台上的 `bin/powcaptcha`。浏览器测试只使用临时目录、临时账号和随机本地端口。Windows 自动尝试已安装的 Chrome，也可设置 `CHROME_PATH` 或执行 `npx playwright install chromium`。

- [版本记录](CHANGELOG.md)
- [设计与实现取舍](DESIGN.md)
- [测试和运行边界](docs/VERIFICATION.md)
- [接口与网页集成](docs/INTEGRATION.md)
- [备份与恢复操作](docs/RECOVERY.md)
