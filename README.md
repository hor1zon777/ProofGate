# ProofGate

ProofGate 是一套可自托管的网页工作量证明（PoW）验证码。浏览器在 Web Worker 中计算，业务服务器核销一次性票据。Go 程序内置网页组件和中文控制台，数据保存在本机 SQLite 中。

| 使用场景 | 从这里开始 |
| --- | --- |
| Linux 服务器，使用容器管理 | [Docker Compose 部署](#docker) |
| Linux 服务器，直接运行或设为系统服务 | [Linux 安装](#linux) |
| Windows 本机体验 | [Windows 启动](#windows) |
| 已有实例，需要更新 | [备份与升级](#upgrade) |
| 网站接入 | [最小接入流程](#integration) |

## 功能

- **验证组件**支持点击、自动、托管、无感和按钮触发，提供中英文、深浅主题和紧凑尺寸。
- **计算引擎**默认使用 PBKDF2，可选 Rust WebAssembly 实现的 Argon2id 和 Scrypt。
- **风控策略**支持按站点和动作设置配额、灰度发布、历史模拟、人工复核与版本回滚。
- **管理后台**提供 TOTP 双重认证、成员权限、实时监控、分析报告、站内告警和审计。
- **数据管理**支持 SQLite 在线快照、定时加密备份、异机复制、试恢复和正式恢复。

PoW 可以提高批量访问成本，不能证明访问者是真人。登录、短信发送等业务仍需独立的身份核验、额度控制和幂等处理。

<a id="docker"></a>
## Docker Compose 部署

适用于安装了 Git、Docker Engine 和 Compose v2 的 Linux 主机。参考 [Docker Engine 安装指南](https://docs.docker.com/engine/install/)和 [Compose 插件安装指南](https://docs.docker.com/compose/install/linux/)。

### 1. 从仓库构建并启动

在服务器上执行以下命令。使用源码压缩包时，解压后进入包含 `compose.yaml` 的目录，从 `docker compose version` 开始执行。

```bash
git clone https://github.com/hor1zon777/ProofGate.git
cd ProofGate
docker compose version
docker compose config --quiet
docker compose up -d --build
docker compose ps
curl -fsS http://127.0.0.1:8787/healthz
```

预期健康检查返回 `{"ok":true}`。首次启动后读取一次性管理员链接，按[首次初始化](#setup)完成绑定。

```bash
docker compose exec -T proofgate cat /var/lib/proofgate/data/SETUP.txt
```

[Dockerfile](Dockerfile) 在构建阶段编译前端和 Go 程序，运行阶段使用非 root 用户（UID/GID 10001）。宿主机无需安装 Node.js、Go 或 Rust。

[compose.yaml](compose.yaml) 采用 Linux [主机网络](https://docs.docker.com/engine/network/drivers/host/)，只监听宿主机 `127.0.0.1:8787`。无需配置 `ports`，同一台主机不能同时在此端口运行原生版。远程访问使用 SSH 隧道或[同机 HTTPS 反向代理](#https)。

### 2. 持久化与日常操作

命名卷 `proofgate-state` 挂载至 `/var/lib/proofgate`。数据库、主密钥和本机备份位于卷内的 `data/`。默认使用 Docker 本地卷，避免把 SQLite 在线目录挂载到网络文件系统。

```bash
docker compose logs --tail=100 proofgate
docker volume inspect proofgate-state
docker compose restart proofgate
docker compose stop
docker compose start
```

以上是独立的运维命令。`docker compose down` 默认保留命名卷。**不要执行 `docker compose down -v`，它会删除持久化卷。** 同机安装多个实例时，必须分别设置不同的卷名和监听端口。

### 3. 在服务器上启用 HTTPS

在 `compose.yaml` 同级目录创建 `.env`。以下示例假定代理直接运行在同一 Linux 主机，使用两个已经配置证书的域名。

```dotenv
PROOFGATE_ORIGIN=https://proofgate.example.com
PROOFGATE_ADMIN_ORIGIN=https://ops.example.com
PROOFGATE_PROXY=127.0.0.1
PROOFGATE_DEMO=off
```

将域名替换为自己的地址，完成[反向代理配置](#https)后执行 `docker compose up -d` 使参数生效。若首次设置尚未完成，请重新读取最新的 `SETUP.txt`。直接运行 `docker compose restart` 不会重新加载已修改的 Compose 配置。

<a id="linux"></a>
## Linux 安装

以下示例使用 Bash 和 systemd，适用于 Debian、Ubuntu 等发行版。选择一种方式取得程序，然后安装系统服务。已经使用 Docker 部署的用户可以跳过本节。

### 1. 获取程序

**方式 A · 从源码构建**

准备 Git、Go 1.26.6 或兼容的更新版本、Node.js 24 和 npm。可参考 [Go 安装说明](https://go.dev/doc/install)和 [Node.js 下载页](https://nodejs.org/en/download)。仓库已包含编译好的 WASM 模块。

```bash
git clone https://github.com/hor1zon777/ProofGate.git
cd ProofGate
go version
node --version
npm ci
npm run build
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -o ./bin/proofgate ./cmd/proofgate
./bin/proofgate -h
```

**方式 B · 使用已有 Linux amd64 发布包**

如果已经取得 `ProofGate-linux-amd64.tar.gz` 和对应的 `SHA256SUMS.txt`，把两者放在同一目录。先运行 `uname -m` 确认架构为 `x86_64`。ARM64 主机可选择方式 A 在本机编译。

```bash
tr -d '\r' < SHA256SUMS.txt | grep '  ProofGate-linux-amd64\.tar\.gz$' | sha256sum -c - &&
  tar -xzf ProofGate-linux-amd64.tar.gz &&
  chmod +x ./bin/proofgate
```

仅想临时体验时，可执行 `./bin/proofgate -data ./data -setup-file`，在另一终端读取 `cat ./data/SETUP.txt`。按 Ctrl+C 停止。下方系统服务使用独立的 `/var/lib/proofgate`，需要保留体验数据时，请先停服并迁移整个目录。

### 2. 安装为 systemd 服务

以下命令适用于全新部署。已有实例请先阅读[升级说明](#upgrade)，不要直接覆盖运行中的程序。

```bash
id proofgate >/dev/null 2>&1 || sudo useradd --system --user-group \
  --home-dir /var/lib/proofgate --shell /usr/sbin/nologin proofgate

sudo install -m 0755 ./bin/proofgate /usr/local/bin/proofgate
sudo install -d -o proofgate -g proofgate -m 0700 /var/lib/proofgate
sudo tee /etc/systemd/system/proofgate.service >/dev/null <<'UNIT'
[Unit]
Description=ProofGate verification service
After=network.target

[Service]
Type=simple
User=proofgate
Group=proofgate
WorkingDirectory=/var/lib/proofgate
ExecStart=/usr/local/bin/proofgate -addr 127.0.0.1:8787 -data /var/lib/proofgate -setup-file
Restart=on-failure
RestartSec=5s
TimeoutStopSec=45s
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=/var/lib/proofgate

[Install]
WantedBy=multi-user.target
UNIT

sudo systemctl daemon-reload
sudo systemctl enable --now proofgate
sudo systemctl status proofgate --no-pager
curl -fsS http://127.0.0.1:8787/healthz
sudo cat /var/lib/proofgate/SETUP.txt
```

检查日志可执行 `sudo journalctl -u proofgate -n 100 --no-pager`。修改服务文件后执行 `sudo systemctl daemon-reload` 和 `sudo systemctl restart proofgate`。如需异机复制，记得在 `ReadWritePaths` 中加入目标目录并授予运行账户写权限。

<a id="windows"></a>
## Windows 启动

解压 Windows 发布包后双击 [Start-ProofGate.cmd](Start-ProofGate.cmd)。也可以在解压目录使用 PowerShell 启动。

```powershell
.\bin\proofgate.exe -data .\data -setup-file
```

首次启动请打开 `data\SETUP.txt`。关闭服务可在终端按 Ctrl+C。直接执行程序时，相对路径以当前工作目录为准，启动脚本则固定使用脚本目录。

<a id="setup"></a>
## 首次初始化

如果服务位于远程服务器，并且仍使用默认本机监听，请在**自己的电脑**执行以下命令并保持 SSH 连接。将 `user@server` 改成实际登录目标。

```bash
ssh -N -L 127.0.0.1:8787:127.0.0.1:8787 user@server
```

1. 在浏览器打开对应部署方式生成的 `SETUP.txt` 中的完整链接。链接仅可使用一次，有效期 30 分钟。不要转发或贴进公开日志。
2. 首次账号为 `admin`，没有默认密码。设置至少 12 个字符的密码，用支持 TOTP 的验证器扫码，输入当前 6 位口令。保持手机与服务器时间同步。
3. 激活成功后程序会删除设置文件。尚未激活时，重启服务可生成新链接。已经激活的用户直接进入[管理控制台](http://127.0.0.1:8787/admin)。
4. 默认本机模式可以打开[验证体验](http://127.0.0.1:8787/)，点击验证框并提交，检查签发、计算、出票和复验结果。

**首次部署后请单独保管 `master.key`。** 它保护签名、动态口令和备份。备份包不含主密钥，丢失后无法从包中恢复。在线 SQLite 文件本身未做全库加密，需要时使用系统磁盘加密。

<a id="https"></a>
## HTTPS 与反向代理

以下配置假设 Nginx 与 ProofGate 位于同一主机，且 Nginx 直接接收客户端的 HTTPS 请求。请提前配置 DNS 和 TLS 证书。建议为管理域名单独设置网络访问限制。

- Docker 部署使用上面的 `.env`。
- systemd 部署将服务单元中的 `ExecStart` 替换为下方内容，随后重新加载配置并重启服务。

```ini
ExecStart=/usr/local/bin/proofgate -addr 127.0.0.1:8787 -data /var/lib/proofgate -setup-file -origin https://proofgate.example.com -admin-origin https://ops.example.com -proxy 127.0.0.1 -demo off
```

在两个域名各自的 HTTPS `server` 块中加入以下代理规则。上传和下载备份时，按实际文件大小和网络速度调整管理域名的请求体上限及超时。

```nginx
location / {
    proxy_pass http://127.0.0.1:8787;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Real-IP $remote_addr;
}
```

运行 `sudo nginx -t`，检查通过后再执行 `sudo systemctl reload nginx`。用 `curl -fsS https://proofgate.example.com/healthz` 检查服务。管理入口为 `https://ops.example.com/admin`。配置了外部域名后，直接以 `127.0.0.1` 为 Host 访问会被拒绝。

| 启动参数 | 用途 |
| --- | --- |
| `-addr`、`-data` | 监听地址和本机数据目录。每个目录仅运行一个实例 |
| `-origin`、`-admin-origin` | 组件与后台的完整来源，不带路径或末尾斜杠。管理来源默认沿用组件来源 |
| `-proxy` | 可信反向代理的单个 IP。代理需要覆盖协议与客户端 IP 请求头 |
| `-cert`、`-key` | 由 ProofGate 直接提供 HTTPS 时使用的证书与私钥 |
| `-demo` | `auto`、`on` 或 `off`。生产环境建议关闭 |
| `-setup-file` | 将一次性链接写入数据目录，避免输出至日志 |
| `-master-key` | 现有的 32 字节二进制主密钥文件，重启时需继续提供 |
| `-replica` | 位于数据目录以外、已挂载且可写的异机备份目录 |
| `-restore` | 配合 `-master-key` 离线还原到尚不存在的新目录 |
| `-recover-owner` | 紧急恢复管理员，会停用原有管理账户、清除会话和邀请，切勿加入常驻启动配置 |

<a id="integration"></a>
## 最小接入流程

在「站点管理」添加业务网页的精确来源和动作，保存只显示一次的 Secret Key。**Secret Key 只能放在业务服务器上。**

1. 业务后端为当前会话生成随机操作 ID，绑定业务目标，再使用站点密钥请求 `POST /v1/challenges`。通过业务域名下的 `/captcha/challenge` 将挑战返回浏览器。
2. 在业务表单中放入以下代码，替换服务域名和 Site Key。组件成功后会写入隐藏字段 `proofgate-token`。
3. 业务后端收到表单后调用 `POST /v1/siteverify`。只有响应成功且站点、来源、动作、操作 ID 均与服务端预期一致，才继续业务处理。可以使用 `POST /v1/feedback` 回传实际完成及复核结果。

```html
<div id="verification"></div>
<script src="https://proofgate.example.com/sdk/1.4.1/proofgate.js"></script>
<script>
  ProofGate.render('#verification', {
    site: '替换为你的 Site Key',
    challenge: '/captcha/challenge',
    mode: 'managed',
    theme: 'auto'
  })
</script>
```

参考[完整接口与 SDK 文档](docs/INTEGRATION.md)、[独立业务服务器示例](examples/site.mjs)、[Vue 组件](examples/ProofGateVue.vue)和 [React 组件](examples/ProofGateReact.tsx)。业务服务器可以使用任意支持 HTTPS 的语言。

<a id="upgrade"></a>
## 备份与升级

默认按上海时区每天 03:00 生成加密快照，保留最近 7 份自动备份及额外 4 个周备份。自动任务依赖服务运行。命名卷只能持久化本机数据，建议另存异机副本并定期试恢复。

1. 在「备份与恢复」创建并校验备份。单独保存主密钥、旧程序及启动配置。恢复会影响实例中的所有站点。
2. **Docker Compose** 使用原卷名和原 `.env`。更新源码后执行 `docker compose up -d --build`，再检查 `docker compose ps` 和健康接口。
3. **systemd** 先准备新版二进制，再运行 `sudo systemctl stop proofgate`，用 `sudo install -m 0755 ./bin/proofgate /usr/local/bin/proofgate` 替换程序，然后 `sudo systemctl start proofgate`。
4. **Windows** 停止旧进程后替换程序。启动时仍指向原数据目录。旧版本管理员可继续使用原身份验证器。
5. 复查站点、策略、历史记录和业务复验。需要换机或回退时，按[备份与故障恢复手册](docs/RECOVERY.md)操作。不要只复制运行中的 SQLite 主文件。

## 常见问题

| 现象 | 检查项 |
| --- | --- |
| 端口已占用 | 确认没有同时运行原生版与主机网络容器 |
| 容器无法写入 | 检查卷挂载和 UID 10001 对数据目录的写权限 |
| 访问返回 421 或 HTTPS required | 检查公开来源、代理实际 IP、Host 和转发协议 |
| 已初始化的服务再次要求设置管理员 | 检查启动的绝对数据路径或卷名，确认原数据还在后再继续 |
| 收不到停机告警 | 内置告警仅在控制台显示，停机监测需要外部探针 |

## 开发与测试

先构建网页资源，再运行 Go 测试。服务端通过 `go:embed` 嵌入静态文件。

```bash
npm ci
npm run bundle
go test ./...
go vet ./...
npx playwright install chromium
npm run test:browser
```

修改 Rust 计算模块时，执行 `rustup target add wasm32-unknown-unknown`、`npm run build:wasm` 和 `node scripts/licenses.mjs`，再重新打包。Windows 开发机运行 `.\scripts\release.ps1` 可生成 Windows、Linux amd64、源码包及 SHA-256 清单，输出目录为 `release/ProofGate-v1.5/`。

[版本记录](CHANGELOG.md) · [后续规划](ROADMAP.md) · [设计说明](DESIGN.md) · [验证与运行边界](docs/VERIFICATION.md)
