<div align="center">
  <img src="web/public/logo.png" alt="NFR Logo" width="76" />
  <h1>NFR</h1>
  <p>自建内网穿透工具，纯 Go 编译，自带 Web 管理面板。</p>

  <p>
    <a href="https://github.com/Solitudeit/nfr/releases">
      <img src="https://img.shields.io/github/v/release/Solitudeit/nfr?include_prereleases&label=beta&color=18181b" alt="Beta Release" />
    </a>
    <a href="https://github.com/Solitudeit/nfr/actions/workflows/ci.yml">
      <img src="https://img.shields.io/github/actions/workflow/status/Solitudeit/nfr/ci.yml?branch=main&label=CI" alt="CI" />
    </a>
    <a href="LICENSE">
      <img src="https://img.shields.io/github/license/Solitudeit/nfr?color=52525b" alt="License" />
    </a>
  </p>
</div>

---

分服务端 `nfrs`（跑在公网服务器）和客户端 `nfrc`（跑在内网机器），没有 CGO 依赖，传上去就能跑。服务端把 Web 面板直接打包进了二进制里，建隧道、拿配置、看流量都在浏览器里点完，不用两边来回改配置文件。

```text
访客 ──▶ :20022 (TCP / UDP / 端口段) ─┐          ┌── nfrc ──▶ 127.0.0.1:22
访客 ──▶ :80 / :443 (HTTP 域名分流)   ─┼── nfrs ──┤  TLS 1.3 + TCP / QUIC
面板 ──▶ :8443 (/nfr/ 与 API)         ─┘          └── nfrc ──▶ 127.0.0.1:8080
```

## 能做什么

- **常见协议都有**：TCP、UDP、HTTP/HTTPS（支持 WebSocket），TCP 和 UDP 各自支持连续端口范围穿透（单条最多 100 个端口，遇到端口冲突会直接标出冲突原因并给一个可用的空闲段）。
- **传输协议可选**：默认走 TLS 1.3 + TCP（yamux），兼容大多数网络环境；创建或编辑隧道时也可以在高级选项里切到 QUIC（UDP，支持原生 UDP Datagram 转发）。
- **面板配完就能连**：创建隧道后可直接复制一行 `nfrc up nfr1_...` 命令启动，也可以下载 `.toml` / `.yaml` 交给 systemd 托管。客户端没在面板登记过的隧道一律拒连。
- **多用户与配额**：支持管理员建普通账号，各看各的隧道和流量曲线；可以给单条隧道或账号设带宽限速、月流量配额，超额自动停用。存储支持 MySQL（首次登录可按提示配置）或本地文件。
- **日常运维顺手**：内置单隧道测通、实时延迟、强制下线、面板内下载客户端（支持 GitHub 直连或镜像测速）、以及面板在线自更新。手机端也做了适配。

## 界面截图

| 仪表盘 | 隧道管理（浅色） |
| --- | --- |
| ![仪表盘](docs/screenshots/dashboard.png) | ![隧道管理](docs/screenshots/tunnels.png) |

| 隧道管理（深色） | 手机端 |
| --- | --- |
| ![深色主题](docs/screenshots/tunnels-dark.png) | ![手机端](docs/screenshots/tunnels-phone.png) |

## 快速上手

### 1. 跑服务端 (`nfrs`)

去 [Releases](https://github.com/Solitudeit/nfr/releases) 下对应系统的包，或者直接用 Docker：

```bash
# 二进制直接启动（.toml 和 .yaml 都认）
./nfrs -c server.toml

# Docker 启动
docker run -d --name nfr-server --restart=unless-stopped --network host \
  -e NFR_PASSWORD='change-me-now' \
  -e NFR_PUBLIC_HOST='203.0.113.10' \
  -v nfr-data:/var/lib/nfr \
  ghcr.io/solitudeit/nfr:preview
```

浏览器打开 `http://<你的公网IP>:8443/nfr/` 登录。没传 `NFR_PASSWORD` 的话，初始密码会打在终端日志里，也会临时写到 `/var/lib/nfr/initial-password.txt`（登录成功后自动删掉）。

### 2. 建隧道并启动客户端 (`nfrc`)

1. 在面板点 **创建隧道**，选单端口或者端口范围，填本地服务地址和远程端口。
2. 到 **隧道管理 → 更多 → 生成启动配置**，复制顶上的一键启动命令，或者下载配置文件。
3. 在面板里下好对应系统的 `nfrc` 解压，直接跑就行：

```bash
# 免配置文件，适合临时或快速拉起
./nfrc up nfr1_...

# 配置文件方式，适合放 systemd 长期跑
./nfrc -c nfrc-SSH.toml
```

连上后的日志大概长这样：

```text
16:06:51 [I] 启动 NFR 客户端, 模式: 一键启动 (隧道 90gv0gv9)
16:06:51 [I] 连接节点: 203.0.113.10:8443
16:06:51 [I] 登录节点成功, RunId: ffdrwvw0, 传输: TCP
16:06:51 [I] 隧道登记成功, 隧道: 90gv0gv9.SSH
16:06:51 [I] 启动 [tcp] 隧道成功, 公网: 203.0.113.10:20022 -> 本地: 127.0.0.1:22
```

## 预编译包

[Releases](https://github.com/Solitudeit/nfr/releases) 里每个版本会同时打完整包（`nfrs` + `nfrc` + 示例配置 + `SHA256SUMS`）和只带客户端的精简包：

| 系统 | 架构 | 仅客户端 | 完整包 |
| --- | --- | --- | --- |
| **Windows** | amd64 / arm64 | `nfrc_windows_{amd64,arm64}.zip` | `nfr_<ver>_windows_{amd64,arm64}.zip` |
| **Linux** | amd64 / arm64 / armv7 | `nfrc_linux_{amd64,arm64,armv7}.tar.gz` | `nfr_<ver>_linux_{amd64,arm64,armv7}.tar.gz` |
| **macOS** | arm64 / amd64 | `nfrc_macos_{arm64,amd64}.tar.gz` | `nfr_<ver>_macos_{arm64,amd64}.tar.gz` |
| **Android** | arm64 (Termux) | `nfrc_android_arm64.tar.gz` | `nfr_<ver>_android_arm64.tar.gz` |

---

<details>
<summary><strong>常用命令和环境变量</strong></summary>

### 常用命令

```bash
nfrs init -c server.toml              # 生成一份服务端配置模板（支持 .toml / .yaml）
nfrs -d -c server.toml                # 后台跑（停掉用 nfrs stop）
nfrs verify -c server.toml            # 检查配置有没有写错
nfrs reset-password -c server.toml    # 忘了密码时重置管理员密码
nfrc verify -c client.toml            # 检查客户端配置
```

### 常用环境变量（服务端）

| 变量 | 用途 |
| --- | --- |
| `NFR_CONTROL_LISTEN` | 控制端口与面板监听地址（默认 `:8443`，用 QUIC 时需同步放行 UDP） |
| `NFR_HTTP_LISTEN` / `NFR_HTTPS_LISTEN` | HTTP / HTTPS 域名入口（不用可以填 `off`） |
| `NFR_PUBLIC_HOST` / `NFR_DOMAIN` | 面板展示用的公网 IP 或域名 |
| `NFR_PORT_RANGE` | 公网可用端口池（默认 `20000-29999`） |
| `NFR_PASSWORD` | 首次启动设置的管理员密码（至少 8 位） |
| `NFR_AUTH_TOKEN` | 客户端连接密钥（不填会自动生成） |
| `NFR_PANEL_HTTPS` | 设为 `true` 强制面板走 HTTPS（默认 `false`） |
| `NFR_STORAGE` | 设为 `file` 直接用本地文件存数据，跳过 MySQL 引导 |
| `NFR_MIRROR_PREFIXES` | 自定义客户端下载镜像前缀（逗号分隔） |
| `NFR_DISABLE_SELF_UPDATE` | 设为 `1` 关闭面板在线自更新 |

> 自己手写 `client.toml` / `client.yaml` 时，`pin`（自签证书 SHA-256 指纹）和 `ca = true`（正规 CA / ACME 证书）必须二选一；用面板导出的配置已经自动填好了。

更多配置示例看 [configs/](configs/)，详细部署说明看 [docs/deploy.md](docs/deploy.md)。

</details>

<details>
<summary><strong>REST API 和监控指标</strong></summary>

在面板 **系统设置 → 安全与接口** 打开 API 并创建密钥（`read` / `write` / `admin`），请求头带 `Authorization: Bearer <key>`：

- `GET /api/v1/info` · `GET /api/v1/certs` · `GET /api/v1/events` · `GET /metrics`
- `GET / POST /api/v1/tunnels` · `PATCH / DELETE /api/v1/tunnels/{id}` · `POST /api/v1/ports/allocate`
- `GET / PATCH / DELETE /api/v1/nodes[/{id}]` · `GET / PATCH /api/v1/settings`

</details>

<details>
<summary><strong>自己编译和测试</strong></summary>

环境需要 Go 1.26+、Node.js 22+ 和 pnpm 12：

```bash
pnpm --dir web install --frozen-lockfile
pnpm --dir web build
CGO_ENABLED=0 go build -trimpath -o bin/nfrs ./cmd/nfrs
CGO_ENABLED=0 go build -trimpath -o bin/nfrc ./cmd/nfrc

go vet ./... && go test ./...
python3 scripts/e2e.py
```

</details>

## License

[MIT](LICENSE)
