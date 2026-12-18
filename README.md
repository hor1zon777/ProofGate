# ProofGate

ProofGate 是一套可自托管的网页工作量证明（PoW）验证码。浏览器在 Web Worker 中计算，业务服务器核销一次性票据。Go 程序内置网页组件和中文控制台，数据保存在本机 SQLite 中。

| 使用场景 | 从这里开始 |
| --- | --- |
| Linux 服务器，使用容器管理 | [Docker Compose 部署](#docker) |
| Docker 部署，检查版本、手动或定时升级 | [后台更新](#docker-update) |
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

**启动前请限制安装入口。** 默认监听所有网卡的 8787 端口。未设置安装密码时，首位完成向导的访问者会成为管理员。建议在安全组中仅放行自己的 IP，或先在 Compose 同目录的 `.env` 中设置 `PROOFGATE_SETUP_PASSWORD` 为独立的随机长密码。公网请使用 [HTTPS](#https)，避免泄露密码和验证器密钥。

**默认启动两个服务。** `proofgate` 提供网站，`updater` 负责检查更新与升级。定时升级默认关闭。`updater` 需要读写 Git 工作区并访问宿主机的 Docker 套接字，请只在可信的专用仓库中启动。使用源码压缩包、没有 Docker 套接字或只需网站时，进入包含 `compose.yaml` 的目录，单独运行 `docker compose up -d --build proofgate`。

```bash
git clone https://github.com/hor1zon777/ProofGate.git
cd ProofGate
docker compose version
docker compose config --quiet
docker compose up -d --build
docker compose ps
curl -fsS http://127.0.0.1:8787/healthz
```

预期健康检查返回 `{"ok":true}`。打开 `http://服务器公网IP:8787/` 或已配置的 HTTPS 域名，按[首次初始化](#setup)完成设置。

如果 `apk add`、`go mod download` 或 `npm ci` 下载超时，可在本次构建中使用国内镜像。也可以只设置超时步骤对应的变量。

```bash
PROOFGATE_ALPINE_MIRROR=https://mirrors.tuna.tsinghua.edu.cn/alpine \
PROOFGATE_GOPROXY=https://goproxy.cn,direct \
PROOFGATE_NPM_REGISTRY=https://registry.npmmirror.com \
docker compose up -d --build
```

如需长期使用，在 `compose.yaml` 同级的 `.env` 中按需添加或更新以下配置，保留其他配置。

```dotenv
PROOFGATE_ALPINE_MIRROR=https://mirrors.tuna.tsinghua.edu.cn/alpine
PROOFGATE_GOPROXY=https://goproxy.cn,direct
PROOFGATE_NPM_REGISTRY=https://registry.npmmirror.com
```

`PROOFGATE_ALPINE_MIRROR` 仅用于构建 `updater` 时下载 Alpine 软件包。填写 HTTPS 镜像根地址，例如[清华大学开源软件镜像站](https://mirrors.tuna.tsinghua.edu.cn/help/alpine/)的 `https://mirrors.tuna.tsinghua.edu.cn/alpine`，无需附加版本号、`main` 或 `community`。留空沿用基础镜像自带的软件源。更换后需要重新构建更新服务。此设置不影响 Docker 基础镜像拉取或 GitHub 访问。

`PROOFGATE_GOPROXY` 和 `PROOFGATE_NPM_REGISTRY` 分别用于 Go 和前端构建。依赖完整性校验保持开启。不要将凭据写入构建参数。

[Dockerfile](Dockerfile) 在构建阶段编译前端和 Go 程序，运行阶段使用非 root 用户（UID/GID 10001）。宿主机无需安装 Node.js、Go 或 Rust。

[compose.yaml](compose.yaml) 采用 Linux [主机网络](https://docs.docker.com/engine/network/drivers/host/)，默认监听 `:8787`。无需配置 `ports`，同一台主机不能同时在此端口运行原生版。仅允许同机访问时，在 `.env` 中设置 `PROOFGATE_ADDR=127.0.0.1:8787`。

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

首次安装可直接在向导中填写管理地址、组件地址、可信代理和客户端 IP 请求头。也可在 `compose.yaml` 同级目录创建 `.env` 覆盖配置。使用 CDN 时请参考[访客 IP 透传](#cdn-ip)。以下示例假定代理直接运行在同一 Linux 主机，使用两个已经配置证书的域名。

```dotenv
PROOFGATE_ADDR=127.0.0.1:8787
PROOFGATE_ORIGIN=https://proofgate.example.com
PROOFGATE_ADMIN_ORIGIN=https://ops.example.com
PROOFGATE_PROXY=127.0.0.1
PROOFGATE_DEMO=off
```

将域名替换为自己的地址，完成[反向代理配置](#https)后执行 `docker compose up -d` 使参数生效。直接运行 `docker compose restart` 不会重新加载已修改的 Compose 配置。

<a id="docker-update"></a>
### 4. 在后台检查更新与升级（可选）

平台管理员可以在 **系统管理 → 自动更新** 查看当前版本和更新日志，手动检查并升级，也可以设置每天的检查时间。定时更新默认关闭，手动操作无需开启定时计划。只跟踪 `origin` 上形如 `v1.10`、`v1.10.1` 的最高版本标签，跳过预发布版和未打标签的提交。当前提交已包含该版本时不会重启或降级。

适用于 Linux 上按上文完整克隆、在 `main` 分支运行的单实例。请确认 `git remote -v` 指向可信且可匿名访问的 HTTPS 仓库，部署参数放在 `.env`，并备好异机副本。已有的外部更新定时任务请先停用，避免重复执行。

**已有部署**升级到包含本次 Compose 变更的源码后，不再需要 `COMPOSE_PROFILES=updates`。如果网站已在运行且支持后台更新，在没有更新任务执行时运行以下命令即可单独构建并启动更新服务，保留正在运行的网站容器。

```bash
docker compose up -d --build --no-deps updater
docker compose ps -a
docker compose logs --tail=40 updater
```

**GitHub 加速代理**

在「系统管理 → 自动更新 → 版本与计划」打开「启用加速」，选择方式并填写地址。以下地址仅为格式示例，请使用自己的可信代理。首次部署此功能需要同时更新主程序和仓库中的更新脚本。

| 方式 | 地址示例 | 适用情况 |
| --- | --- | --- |
| 正向代理 | `http://proxy.example.com:7890`、`https://proxy.example.com:8443` 或 `socks5h://proxy.example.com:1080` | 查询标签和拉取源码都慢。代理必须能从 `updater` 容器访问，其中的 `127.0.0.1` 指向容器自身 |
| HTTPS 加速前缀 | `https://mirror.example.com/git/` | 能直连 GitHub 查询标签，但源码下载慢。加速服务须支持 Git 拉取，实际下载地址为 `https://mirror.example.com/git/https://github.com/hor1zon777/ProofGate.git` |

1. 确认部署仓库的 `origin` 是无凭据的 `https://github.com/组织/仓库.git` 地址。请勿在代理地址中填写账号、密码、令牌或查询参数。保存的代理设置会写入数据库和操作审计。
2. 点击「保存加速设置」并按提示确认。下一次手动检查、一键升级或定时任务会采用新设置，无需重启。即使定时更新关闭也能使用。修改代理后请重新点击「检查更新」，在执行日志中核对加速方式。保存本身不会连接代理。
3. 启用加速后，每次联网 Git 命令限时 180 秒。加速前缀模式仍需直连 GitHub 查询标签。下载的标签对象与源仓库不符或连接失败时，本次任务会在构建和停服前终止。关闭加速并保存可清除代理地址，恢复原有 Git 连接。

代理设置不会修改 `origin`、全局 Git 配置、Docker 镜像源或依赖下载源。手动在宿主机执行的 Git 命令和本地回滚不使用此代理。如果显示「更新服务未连接」，请先检查 `updater` 是否运行。

**手动检查和一键升级**

1. 等待页面显示「更新服务已连接」，点击「检查更新」。检查只获取版本信息，不构建镜像或重启服务。检查前显示当前版本的日志，检查后显示最新正式标签中 `CHANGELOG.md` 的对应章节，缺少该章节时显示提交摘要。
2. 发现可升级的版本时，点击「一键升级」，核对版本和目标提交，按提示完成验证并确认。若正式标签或目标提交已变化，升级会中止，请重新检查。显示「需手动部署」时先检查本地改动、分支和 Compose 配置。
3. 在「执行日志」查看当前任务。页面在任务执行时约每秒刷新一次。进度条按已完成的步骤计数，旋转图标表示正在等待，耗时取决于网络、构建速度和数据量。单实例停服备份和切换容器时会短暂断连，重连后自动补齐日志。升级成功后刷新页面加载新版。

**升级历史与手动回滚**

在「升级历史」按时间倒序查看手动升级、定时升级和版本回滚。每页 10 条。「详细日志」显示任务编号、目标版本、实际前后版本、开始与结束时间、总耗时、备份时间及各步骤的时间戳。历史记录从部署此功能后开始积累，保存在独立的 `update-control` 卷中。单独检查版本不会新增记录。页面仅显示预定义的步骤和错误信息，完整构建输出留在更新服务的容器日志中。

在「版本与计划」或最近一次成功升级的记录中点击「一键回滚」，选择回滚方式。仅支持回到该次升级前的版本，后续检查或失败的升级不会覆盖这个回滚点。

| 回滚方式 | 业务数据 | 执行条件 |
| --- | --- | --- |
| 仅回滚程序（默认） | 继续使用当前数据库，保留升级后新增的配置和记录 | 目标镜像支持兼容性检查，且结构比对和副本试运行均通过 |
| 回滚程序并恢复备份 | 业务数据回到弹窗所示时间，之后的新增记录不会自动合并 | 升级前备份校验通过，旧版能同步当前权限、撤销信息、审计及去重记录。完成后需重新登录 |

**仅回滚程序**会先比较 SQLite 应用标识、版本号及表、索引、触发器等结构。比对通过后停服备份，使用目标镜像在无网络的临时卷中检查当前数据副本，包括完整性、外键、站点策略、审计链和读写测试。即使结构差异可能无害，也会保守地中止。检查不通过时保留原版本和当前数据，不会自动改为恢复历史备份。旧版没有检查命令时同样中止。请为副本解包和检查预留空间与停服时间。

两种方式均需确认，未受信任的设备还需动态口令或恢复码。已启用正式恢复双人审批时，审批只适用于选定的回滚方式和回滚点，获批后重新提交。任务入队后会关闭定时更新。完成后请核对站点、业务账本和审计记录。回滚点成功使用一次后失效。回滚前的完整副本在 `backups/docker-update/before-rollback-任务编号.tar`，包含明文主密钥，请限制访问并在核对完成后按数据保留策略处理。

**自动回滚**适用于通过后台执行的手动升级和定时升级。构建失败时旧服务保持运行。新版在接收业务请求之前须连续三次通过内部健康检查，确认镜像、任务及数据库状态。若新版容器创建失败或检查超时，更新服务会停止新版，保留其数据目录，恢复停服时的完整备份并用旧镜像重新启动。旧版健康检查通过后显示「已回滚到旧版」，定时更新自动关闭。已开放业务流量后不会再自动覆盖数据。无法确认安全恢复时会暂停，请按[恢复手册](docs/RECOVERY.md#docker-update)处理。

**定时更新**无需配置 crontab。开启开关，选择每天的检查时间（北京时间，默认 04:15），点击「保存计划」并按提示确认。关闭时也需要保存。到点后由独立的 `updater` 服务运行[更新脚本](scripts/docker-update.sh)，无需保持浏览器打开。错过该分钟时跳过本次。请避开备份与恢复任务和业务高峰。计划变更、手动操作及执行结果记入操作审计。

**请严格限制仓库、部署目录与 Docker 访问权限。** `updater` 默认启动，需要读写仓库目录并访问 `/var/run/docker.sock`，可控制宿主机的 Docker。网站容器没有挂载 Docker 套接字，通过单独的 Unix 套接字协调任务与健康检查。后台不能指定仓库、镜像或命令。

日常查看日志可运行 `docker compose logs --tail=100 updater`。若要移除更新服务，先在后台关闭计划并确认没有正在执行的升级，再运行 `docker compose rm -s -f updater`。之后启动网站请显式指定 `proofgate`，否则 `docker compose up` 会再次创建更新服务。

新版镜像构建期间旧服务继续运行。构建成功后会**暂停服务以复制整个数据目录**，再使用原 `.env` 和 `proofgate-state` 卷重建容器。请为备份和回滚解包分别预留一份完整数据目录的空间，另需留足构建缓存和数据库迁移的空间。备份含明文主密钥，保存在 `backups/docker-update/state.tar`，仅保留最近一次，旧镜像标记为 `proofgate:previous`。请限制目录访问并使用加密磁盘。

工作区有改动、版本分叉、检测到自定义 Compose 覆盖文件或新版修改了 `compose.yaml` 时，需手动检查。升级失败请查看[自动更新故障处理](docs/RECOVERY.md#docker-update)。不要让旧镜像直接打开升级后的数据库。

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

仅想临时体验时，可执行 `./bin/proofgate -data ./data`，然后在浏览器打开服务地址。按 Ctrl+C 停止。下方系统服务使用独立的 `/var/lib/proofgate`，需要保留体验数据时，请先停服并迁移整个目录。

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
ExecStart=/usr/local/bin/proofgate -data /var/lib/proofgate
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
```

检查日志可执行 `sudo journalctl -u proofgate -n 100 --no-pager`。修改服务文件后执行 `sudo systemctl daemon-reload` 和 `sudo systemctl restart proofgate`。如需异机复制，记得在 `ReadWritePaths` 中加入目标目录并授予运行账户写权限。

<a id="windows"></a>
## Windows 启动

解压 Windows 发布包后双击 [Start-ProofGate.cmd](Start-ProofGate.cmd)。也可以在解压目录使用 PowerShell 启动。

```powershell
.\bin\proofgate.exe -data .\data
```

首次启动请打开[本机向导](http://127.0.0.1:8787/) 或公网访问地址。关闭服务可在终端按 Ctrl+C。直接执行程序时，相对路径以当前工作目录为准，启动脚本则固定使用脚本目录。

<a id="setup"></a>
## 首次初始化

1. 启动前限制安装期间的访问来源，或通过环境变量 `PROOFGATE_SETUP_PASSWORD` 设置安装密码。默认监听所有网卡的 TCP 8787 端口。未设安装密码时，任何能访问服务的人都能抢先完成初始化。HTTP 会明文传输密码、验证器密钥和会话，公网请使用 HTTPS。公网 HTTP 可打开向导和控制台，验证组件需要 HTTPS 安全上下文。
2. 浏览器打开 `https://你的管理域名/`、`http://服务器IP:8787/` 或[本机地址](http://127.0.0.1:8787/)。首次安装接受任意 Host，根路径自动跳转至 `/admin`。无需读取服务器文件或日志。
3. 确认管理地址和组件地址，默认取当前浏览器来源。使用独立域名时分别填写完整地址，协议相同，不含路径。直连时代理 IP 留空，同机 Nginx 通常填 `127.0.0.1`。HTTPS 需要事先配置反向代理或为程序指定证书。填写管理员账号，默认 `admin`。
4. 设置至少 12 个字符的密码，用 TOTP 验证器扫码，输入当前 6 位动态口令。提交成功后地址和账号同时生效，向导关闭。使用当前地址时自动登录，改用新管理地址时会跳转，请等待口令刷新后登录。
5. 重启沿用保存的地址，其他 Host 返回 421。若填错地址，可通过 `-origin`、`-admin-origin`、`-proxy` 或对应 Compose 环境变量覆盖。升级旧版本时，移除服务启动命令中的 `-setup-file`，保留原数据目录和域名参数。已有账号的实例不会重新开放初始化。

**首次部署后请单独保管 `master.key`。** 它保护签名、动态口令和备份。备份包不含主密钥，丢失后无法从包中恢复。在线 SQLite 文件本身未做全库加密，需要时使用系统磁盘加密。

<a id="https"></a>
## v1.10 业务结果与费用对账

在「分析报告 → 业务转化」查看独立核验完成、失败、明确放弃及待反馈的操作。独立业务事件只参与统计，不改变挑战和票据状态。「对照与成本」可切换实时决策与过观察期的回滚依据。「费用对账」按 UTC 日期、站点及动作列出缺单，选定站点后可用完整匿名操作编号查看原单和冲正链。补报与冲正由授权业务服务器完成，详见[反馈协议](docs/INTEGRATION.md#4-反馈业务结果)。

## v1.9.1 验证体验与发布提示

验证组件恢复计算前检查挑战有效期，按获取、资源加载、暂停和验算等待展示阶段耗时，只有活跃计算超时计入计算超时率。策略草稿按账号、站点和基础版本暂存在当前标签页，离开前可撤销修改或保留草稿。若已发布新版本，先合并差异并重新模拟。确认窗口分别列出风险处置的比例、所有新挑战使用的算法与始终执行的硬性配额。

## v1.9 PoW 性能与风控实验

在「风控策略」选择算法版本，设置桌面和移动端活跃计算时限、算法工作区上限及移动端低功耗模式。旧策略默认继续使用 v1。浏览器不支持 WASM 时，接入方可用 `onAlternative` 引导用户通过独立业务核验。

「分析报告 → 设备与计算」分别展示计算和端到端等待耗时。「对照与成本」支持按站点、动作、策略版本或同版本灰度分组比较用户影响与费用。费用通过业务服务器回传，缺失数据单独标记。详见[接入指南](docs/INTEGRATION.md#5-回传业务费用)与[性能报告](docs/PERFORMANCE.md)。普通手机和低端手机真机结果待测。

## v1.8 密钥与数据保护

在「站点管理 → 密钥记录」查看每个凭据的版本、接口权限、有效期和使用次数。「轮换密钥」可预约生效并保留最多 24 小时的重叠期。新密钥仅显示一次。若怀疑泄露，使用「撤销密钥」立即关闭站点并取消全部旧凭据和预约。详见[接入方切换步骤](docs/INTEGRATION.md#站点凭据轮换)。

平台管理员可在「密钥与数据保护」分别轮换挑战签名、票据核销、备份加密、审计签名和字段加密密钥。此页还可检查文件权限、手动校验数据库和审计链、调整保留期限和导出脱敏摘要。数据目录应使用专用服务账户及加密卷。升级前先保存完整旧目录与独立主密钥，参见[升级、磁盘保护与回退](docs/RECOVERY.md)。

## v1.7 风控策略

在「风控策略」中选择站点和动作，应用登录、注册、短信、邮件、下载、评论或 API 模板，再按业务调整。模板只覆盖选定动作，整站每分钟和每日限额继续生效。自定义规则支持三层 AND / OR、未知信号、每日 UTC 时段和临时有效期。

发布前查看近 7 天的历史回放，发布后在「发布评估」中对照实际处置、复核覆盖率、正常完成率与超时率。灰度自动回滚默认关闭，触发时恢复上一版整站策略，记录新的版本和审计。评分办法、回滚样本要求和短信费用控制见[业务接入指南](docs/INTEGRATION.md)。

## 安全中心

**信任此设备 30 天**默认关闭。仅在私人设备上使用 HTTPS 或本机回环地址登录，打开开关后，首次仍需密码和动态口令或一次性恢复码。此后在同一浏览器输入对应账号和密码即可登录，敏感操作也免动态口令。信任期限从首次验证起算，后续登录不会续期。每个账号最多信任 5 个浏览器，超出后移除最早的记录。一个浏览器同时记住一个账号。

普通退出登录保留信任。可在「安全中心 → 可信设备」查看到期时间、取消单台设备的信任，或在登录页关闭开关并完成一次双重验证。取消信任后，现有会话仍可使用，敏感操作重新要求验证。若设备丢失，请在「活跃会话」选择「退出所有设备」，同时清除所有信任。修改密码、停用账号和恢复数据库也会清除相应信任。

在管理端使用 HTTPS 域名或本机 `localhost`，通过支持 WebAuthn JSON 接口的浏览器绑定通行密钥。验证器需要支持可发现凭据和用户验证。每个账号最多绑定 12 枚，换域名前请确认密码和动态口令可用。生成的 10 个恢复码只显示一次，重新生成会立即替换旧码。恢复码可在登录和敏感操作中替代动态口令，使用后失效。

每个账号最多保留 5 个会话，默认空闲 30 分钟、最长 8 小时。可分别设为 1–1440 分钟和 1–168 小时。管理端网段接受空白分隔的 IPv4 / IPv6 CIDR，留空不限制。管理端网段限制、登录记录和请求限流使用[可信代理解析出的访客 IP](#cdn-ip)。登录失败、新设备或地址、使用恢复码登录会记录在安全中心，保留 90 天。设备名来自浏览器，仅供识别。

未受信任的设备在发布策略、修改站点、轮换密钥、下载、删除或恢复备份时需要新口令。所有设备删除备份都需输入完整备份编号。双人审批默认关闭。先邀请一名备份管理员并勾选「双人审批」，待对方激活后，按需开启正式恢复、成员邀请与启停审批。开启任一项后，修改安全设置也需审批。申请人先提交操作，由另一位有权限的成员在安全中心核对并批准，再在申请发起后 10 分钟内提交相同参数。若无可用审批人或网段配置导致无法访问，请参阅[恢复手册](docs/RECOVERY.md)。

## HTTPS 与反向代理

以下配置假设 Nginx 与 ProofGate 位于同一主机，且 Nginx 直接接收客户端的 HTTPS 请求。请提前配置 DNS 和 TLS 证书。建议为管理域名单独设置网络访问限制。

- Docker 部署使用上面的 `.env`。
- systemd 部署将服务单元中的 `ExecStart` 替换为下方内容，随后重新加载配置并重启服务。

```ini
ExecStart=/usr/local/bin/proofgate -addr 127.0.0.1:8787 -data /var/lib/proofgate -origin https://proofgate.example.com -admin-origin https://ops.example.com -proxy 127.0.0.1 -demo off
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
| `-proxy` | 可信代理或 CDN 回源 IP、CIDR，多个值用逗号或空白分隔。直连留空 |
| `-ip-header` | 指定一个客户端 IP 请求头，默认 `X-Real-IP`。仅信任上面配置的代理 |
| `-cert`、`-key` | 由 ProofGate 直接提供 HTTPS 时使用的证书与私钥 |
| `-demo` | `auto`、`on` 或 `off`。生产环境建议关闭 |
| `-master-key` | 现有的 32 字节二进制主密钥文件，重启时需继续提供 |
| `-replica` | 位于数据目录以外、已挂载且可写的异机备份目录 |
| `-restore` | 配合 `-master-key` 离线还原到尚不存在的新目录 |
| `-recover-owner` | 仅限回环监听，完成恢复向导时停用原有管理账户、清除会话和邀请，切勿加入常驻启动配置 |

<a id="cdn-ip"></a>
### CDN 访客 IP 透传

首次安装可以在向导中填写「可信代理或 CDN 网段」和「客户端 IP 请求头」。已安装的实例由平台管理员进入 **安全中心 → CDN 与真实 IP** 修改。

1. 打开「启用 IP 透传」，填写实际回源的 IP 或 CIDR 网段。选择常用请求头，或选择「自定义」并输入名称。
2. 在「保存后预览」核对连接 IP、透传 IP 和识别结果。「重新识别」会发送新请求。未受信任的来源即便带有合法 IP，也只使用连接 IP。此处只验证当前管理请求，组件域名如经不同链路回源，也需检查其转发配置。
3. 点击「保存 CDN 设置」并按提示验证。如果已开启双人审批，需由另一位审批人批准后重新提交相同配置。服务端会检查请求头、HTTPS 转发和当前管理网段限制，拒绝会阻断当前请求的配置。保存成功后从下一次请求生效，无需重启。变更前后的配置可在「操作审计」查看。
4. 关闭 IP 透传后，使用直接连接 IP。原有可信代理列表仍用于识别 HTTPS 转发。设置保存在实例数据库中，重启时显式指定的 `-proxy`、`-ip-header` 或对应 Compose 环境变量会覆盖相应字段。

以下地址仅用于演示，请替换为实际回源地址。

| 请求路径 | `PROOFGATE_PROXY` | `PROOFGATE_IP_HEADER` |
| --- | --- | --- |
| 同机 Nginx 直接接收访客请求 | `127.0.0.1` | `X-Real-IP` |
| CDN 直接回源 | `192.0.2.0/24,2001:db8:1::/48` | 例如 [Cloudflare 的 `CF-Connecting-IP`](https://developers.cloudflare.com/fundamentals/reference/http-headers/) |
| CDN 经过同机 Nginx 回源 | `127.0.0.1,192.0.2.0/24,2001:db8:1::/48` | `X-Forwarded-For` |

- **单地址请求头**可选 `True-Client-IP`、`X-Client-IP`、`Fastly-Client-IP`、[CloudFront-Viewer-Address](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/adding-cloudfront-headers.html) 或自定义名称。只读取指定请求头。上游须覆盖访客提交的同名值。若 Nginx 透传 CDN 专用头，先限制只有该 CDN 能访问这个入口。
- **多级代理**使用 [X-Forwarded-For](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/X-Forwarded-For)。每级代理应追加其直接对端的地址，例如 Nginx 使用 `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`。ProofGate 从右向左跳过可信节点，取第一个不在可信网段中的地址。不要把访客所在网段加入代理列表。
- 所有使用这份代理配置的域名都要提供同一请求头。HTTPS 来源还需要可信代理写入 `X-Forwarded-Proto: https`。未受信任的直连请求会忽略这些头。可信代理缺少指定头、值无效或无法识别访客时返回 HTTP 400。兼容旧版单 IP 配置，未指定头名且缺少 `X-Real-IP` 时仍使用直接对端地址。

修改 `.env` 后执行 `docker compose up -d`，再从「安全中心 → 最近登录记录」核对访客地址，确认无误后再启用管理端网段限制。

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
2. **Docker Compose** 可[定时更新到正式版](#docker-update)。手动升级时使用原卷名和原 `.env`。更新源码后执行 `docker compose up -d --build`，再检查 `docker compose ps` 和健康接口。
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

修改 Rust 计算模块时，执行 `rustup target add wasm32-unknown-unknown`、`npm run build:wasm` 和 `node scripts/licenses.mjs`，再重新打包。Windows 开发机运行 `.\scripts\release.ps1` 可生成 Windows、Linux amd64、源码包及 SHA-256 清单，输出目录为 `release/ProofGate-v1.10.1/`。

[版本记录](CHANGELOG.md) · [后续规划](ROADMAP.md) · [设计说明](DESIGN.md) · [验证与运行边界](docs/VERIFICATION.md)
