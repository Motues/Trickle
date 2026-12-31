<p align="center">
  <img src="docs/logo.svg" alt="Trickle logo" width="100">
</p>

<h1 align="center">Trickle</h1>

<p align="center">
  <i>一个 Go 单二进制的轻量自托管网站分析平台。隐私优先、采集不依赖 Cookie，兼容 Umami tracker，数据存于 SQLite——运行时不依赖 Node.js、PostgreSQL 或 Redis。</i>
</p>

<p align="center">
  <a href="https://github.com/Motues/Trickle/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/Motues/Trickle/ci.yml" alt="CI"></a>
  <a href="https://github.com/Motues/Trickle/releases"><img src="https://img.shields.io/github/v/release/Motues/Trickle" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/Motues/Trickle" alt="MIT License"></a>
  <a href="https://hub.docker.com/r/motues/trickle"><img src="https://img.shields.io/docker/pulls/motues/trickle" alt="Docker Pulls"></a>
  <a href="https://github.com/Motues/Trickle/pkgs/container/trickle"><img src="https://img.shields.io/badge/GHCR-ghcr.io%2Fmotues%2Ftrickle-2496ED" alt="GHCR"></a>
</p>

<p align="center">
  <strong>简体中文</strong> · <a href="README.md">English</a>
</p>

它面向个人站点和小团队：1–10 个站点、单管理员、每个数据库一个实例，不追求大型分析平台的复杂度。

<p align="center">
  <a href="#快速开始"><strong>快速开始</strong></a> ·
  <a href="docs/README.md">文档索引</a> ·
  <a href="docs/zh-CN/configuration.md">配置</a>
</p>

---

## 为什么选择 Trickle

- **一个二进制、一个文件。** 仪表盘、tracker、数据库迁移和 API 全部内嵌在可执行文件中，分析数据保存在 `data.db`。
- **资源占用小。** SQLite WAL + 单写协程 + 批量提交，没有常驻的额外服务；设计目标是几十 MB 内存，默认 SQLite 页缓存上限为 32 MiB，可用 `TRICKLE_DB_CACHE_MIB`、`TRICKLE_DB_READ_CACHE_MIB`、`TRICKLE_DB_READ_CONNS` 调整。实际占用取决于流量、缓存和数据库大小。
- **兼容 Umami 采集协议。** 复用 vendored Umami v3.5.1 tracker，实现 `/api/send` 和 `/api/batch`。
- **站点 ID 可省略。** 站点配置了域名后，可以不写 `data-website-id`，由服务端按页面 hostname 识别站点。
- **够用的仪表盘。** 概览 KPI 带迷你趋势线，支持上一周期/去年同期对比与同窗口趋势叠加、趋势图柱点击固定数值并缩放到该时间段、可缩放平移的平面全球访客地图、实时访客、页面/来源/渠道/国家/地区/城市/设备、事件、支持隐私删除的单个会话删除、支持 URL 查询串/标题/Distinct ID/事件与会话属性及 OR 模式的筛选器、按 Distinct ID 关联的访客档案、保存分段、UTM 与 AI 流量报告（含广告点击 ID 标签）、入口页/退出页/屏幕/语言/主机名报告、类型化事件属性分析、事件明细与聚合 CSV 导出、12/24 小时制偏好、账户设置和深色主题。
- **自带国家数据。** 国家级 GeoIP 数据库（DB-IP Lite，CC BY 4.0）编译进二进制，地图开箱可用；需要地区/城市时在“系统设置”里一键下载城市库（已是最新版本时不会重复下载，中断的下载支持断点续传；也可拖拽上传离线文件或挂 `TRICKLE_GEOIP_DB`），或启用 IPinfo / ip-api 在线解析（默认关闭）。访客地图带九段线与南海诸岛标注。
- **部署省心。** 多架构 Docker 镜像、Compose 示例、启动时自动迁移、退出时优雅停机并排空写入队列。

## 界面预览

![Trickle 概览](docs/screenshots/overview.jpg)

[登录页](docs/screenshots/login.jpg) · [深色模式](docs/screenshots/overview-dark.jpg) · [自定义下拉菜单](docs/screenshots/select-menu.jpg) · [英文界面](docs/screenshots/overview-en.jpg)

仪表盘提供简体中文和英文界面：首次访问跟随浏览器语言，可随时从顶栏（登录页右上角也可）切换，选择会按浏览器记住。HTTP API、配置和发布文档提供中英文两个版本。

## 快速开始

### Docker Compose（推荐）

```bash
git clone https://github.com/Motues/Trickle.git
cd Trickle
# 可选：首次启动前在 docker-compose.yml 中设置 TRICKLE_ADMIN_PASSWORD；
# 留空则自动生成随机密码并在日志中打印一次。
docker compose up -d
```

打开 <http://localhost:3000>，用户名 `admin`，密码使用 `docker-compose.yml` 中设置的值；若该值为空，从日志中读取生成的密码：

```bash
docker compose logs trickle | grep password
```

该密码只在数据库还没有用户时使用。之后修改环境变量不会重置已有账号，请在仪表盘里修改密码。自动生成的首次启动密码必须在首次登录时修改，改密完成前管理 API 会被阻止。

### Docker

```bash
docker run -d --name trickle \
  --restart unless-stopped \
  -p 3000:3000 \
  -v trickle-data:/data \
  -e TRICKLE_ADMIN_PASSWORD='change-me-please' \
  motues/trickle:latest
```

镜像支持 `linux/amd64` 和 `linux/arm64`，同时发布到 Docker Hub 的 `motues/trickle` 和 GitHub Container Registry 的 `ghcr.io/motues/trickle`。数据保存在 `/data` 卷中，进程以 uid/gid `10001` 运行。

```bash
# GitHub Container Registry 镜像
docker pull ghcr.io/motues/trickle:latest
```

### 原生二进制（Linux 与 Windows）

每个正式版本的 [GitHub Releases](https://github.com/Motues/Trickle/releases) 都会附带自包含压缩包：仪表盘、tracker、数据库迁移和 API 全部内嵌在可执行文件里，运行时不需要 Node.js 或 Docker。

| 文件 | 平台 |
|---|---|
| `trickle_<version>_linux_amd64.tar.gz` | Linux x86-64 |
| `trickle_<version>_linux_arm64.tar.gz` | Linux ARM64 |
| `trickle_<version>_windows_amd64.zip` | Windows x86-64 |
| `trickle_<version>_windows_arm64.zip` | Windows ARM64 |

```bash
tar -xzf trickle_0.1.0_linux_amd64.tar.gz
cd trickle_0.1.0_linux_amd64
./trickle -db data.db
```

```powershell
Expand-Archive .\trickle_0.1.0_windows_amd64.zip -DestinationPath .
.\trickle_0.1.0_windows_amd64\trickle.exe -db data.db
```

下载后可用 `SHA256SUMS` 校验（`sha256sum --check SHA256SUMS`）。`-db` 参数和 `TRICKLE_*` 环境变量与容器中的用法完全一致。

### 第一次使用

1. 打开仪表盘并登录。
2. 用顶部栏的「新建站点」按钮新建站点，或在「网站」页面新建。
3. 填写域名（例如 `example.com`），或者复制站点 ID。
4. 在要统计的网站中加入 tracker：

```html
<!-- 按域名识别：站点里必须配置匹配的域名 -->
<script defer src="https://analytics.example.com/script.js"></script>

<!-- 或者显式指定站点 -->
<script defer src="https://analytics.example.com/script.js"
        data-website-id="00000000-0000-0000-0000-000000000000"></script>
```

5. 刷新网站，在仪表盘的「实时」页面确认收到数据。

SPA、自定义事件、域名规则、CSP 和排查方法见[埋点文档](docs/zh-CN/tracking.md)。

### 只读 API 令牌与状态徽章

在 **系统设置 → API 令牌** 中创建只读令牌，可以限定单个站点并设置过期时间。明文只在创建或轮换时显示一次，Trickle 只保存其 SHA-256 哈希；令牌只能读取统计端点，无法访问设置、鉴权、令牌管理或任何写接口。轮换后旧令牌立即失效，撤销也立即生效。

脚本调用使用 `Authorization: Bearer trickle_ro_...`；也可以在 README 中嵌入统计徽章（GitHub 无法发送自定义请求头，因此 token 放在查询参数里）：

```markdown
![Pageviews](https://analytics.example.com/badge/<website-id>.svg?token=trickle_ro_...)
```

徽章支持 `metric=pageviews|visitors`、`period=today|24h|7d|30d` 以及可选的 `label`。脚本可直接按 [docs/openapi.yaml](docs/openapi.yaml) 的 OpenAPI 3.1 契约调用只读 API，仓库也提供生成的 Go 客户端 `client/`；令牌管理 API、徽章参数、缓存、限流与错误码见 [HTTP API](docs/zh-CN/api.md) 第 5 节。请把徽章 URL 当作机密；如果泄露，请立即轮换或撤销对应令牌。

## 配置

所有配置都通过环境变量完成，最常用的几项：

| 变量 | 默认值 | 说明 |
|---|---|---|
| `TRICKLE_ADDR` | `:3000` | HTTP 监听地址 |
| `TRICKLE_DB` | `data.db` | SQLite 文件路径 |
| `TRICKLE_ADMIN_PASSWORD` | 空 | 首次启动的管理员密码；为空时随机生成并打印一次 |
| `TRICKLE_COOKIE_SECURE` | `false` | HTTPS 部署时设为 `true` |
| `TRICKLE_SESSION_TTL` | `720h` | 仪表盘会话有效期（Go duration，最长 90 天） |
| `TRICKLE_DB_CACHE_MIB` | `16` | 写连接的 SQLite 页缓存（MiB） |
| `TRICKLE_DB_READ_CACHE_MIB` | `4` | 每个只读连接的 SQLite 页缓存（MiB） |
| `TRICKLE_DB_READ_CONNS` | `4` | 只读连接池大小 |
| `TRICKLE_SECRET` | 自动生成并保存 | 会话与缓存令牌的 HMAC 密钥 |
| `TRICKLE_TRUSTED_PROXIES` | 环回 + 私有网段 | 允许提供真实客户端 IP 的反向代理 |
| `TRICKLE_GEOIP_DB` | 空 | 可选的城市级 MaxMind 数据库，用于地区/城市 |
| `TRICKLE_GEOIP_EMBEDDED` | `true` | 使用编译进二进制的国家数据库 |
| `TRICKLE_GEOIP_DIR` | 数据库同目录的 `geoip/` | 设置页下载的城市库存放目录 |
| `TRICKLE_QUERY_PARAMS` | `all` | 页面 URL 查询串保留策略：`all` / `redact` / `strip`；公网建议 `redact` 或 `strip` |
| `TRICKLE_QUERY_PARAM_ALLOWLIST` | 空 | 逗号分隔的查询参数白名单（大小写不敏感） |
| `TRICKLE_MIGRATE_BACKUP` | `true` | 升级执行待执行迁移前自动快照数据库；快照失败会中止升级 |
| `TRICKLE_MIGRATE_BACKUP_KEEP` | `3` | 数据库同目录保留的升级前快照份数 |
| `TRICKLE_RETENTION_DAYS` | `0` | 删除超过该天数的过期事件与会话；`0` 表示不清理 |
| `TRICKLE_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |
| `TRICKLE_LOG_FORMAT` | `text` | `text` 或 `json` 日志格式 |
| `TRICKLE_METRICS_TOKEN` | 空 | `/metrics` 的 Bearer token；为空时仅接受管理员会话 |

完整参数（包括队列调优和数据生命周期说明）见[配置文档](docs/zh-CN/configuration.md)，英文版见 [Configuration](docs/en/configuration.md)。

IP 归属地的在线来源（IPinfo、ip-api）和本地城市库都在仪表盘顶栏的“系统设置”中配置，不需要环境变量；保存或下载完成后立即生效。

## 部署注意

- 暴露到公网前请放在 HTTPS 反向代理后面，并设置 `TRICKLE_COOKIE_SECURE=true`。
- 公网站点建议设置 `TRICKLE_QUERY_PARAMS=redact` 或 `strip`，避免 URL 中的令牌和 OAuth code 进入统计库；隐私边界见[埋点文档](docs/zh-CN/tracking.md)。
- **一个数据库只跑一个实例。** SQLite 使用单写连接，不支持多个副本共享同一个数据库。服务实例会持有独占的 `<数据库>.lock` 文件；第二个服务会以明确的“database is already in use by another Trickle instance” 错误退出，进程结束时释放锁。短生命周期运维命令（`-backup`、`-create-user`、`-create-website`、`-list-websites`、`-reset-password`、`-purge-website`、`-cleanup`、`-migrate-down`）会刻意跳过该锁，以便在运行中的卷上使用。
- 数据库必须放在本地磁盘。WAL 依赖共享内存，不要放在 NFS 或 SMB 上。
- 容器监听 `3000` 端口；只发布到可信网络，或者放在反向代理后面。
- `/healthz` 是最小存活探针，`/readyz` 是就绪探针（也是容器健康检查），`GET /metrics` 提供 Prometheus 指标，由 `TRICKLE_METRICS_TOKEN` 或管理员会话保护。`trickle -check` 可在不修改数据库的前提下校验安装。
- 服务运行时可用 `trickle -backup <path>` 在线备份，也可以停止容器后复制 `/data` 卷。备份、恢复、反向代理、GeoIP 和升级步骤见 [部署文档](docs/zh-CN/deployment.md)。
- 仪表盘会话保存在服务端 SQLite 中，可以撤销。怀疑登录 Cookie 泄露时，在 **账户设置 → 退出所有设备** 中让所有会话立即失效；修改密码或用户名同样会使其他会话失效，且撤销状态在重启后仍然有效。
- 只读 API 令牌只保存 SHA-256 哈希，明文只在创建或轮换时显示一次，可限定站点、设置过期时间并立即轮换或撤销。README 徽章 URL 把令牌放在查询参数里，请妥善保管并让 Trickle 运行在 HTTPS 之后；一旦泄露应立即轮换或撤销。

## 备份、升级与数据保留

- **在线备份：** `trickle -backup /path/to/backup.db` 不会执行迁移，而是通过 SQLite 的 `VACUUM INTO` 在服务继续写入的同时生成一致快照。成功时打印 `backup written: <path> (<bytes>)`；目标已存在或复制失败时以非零状态退出。容器内可执行 `docker compose exec trickle trickle -backup /data/backups/data-<stamp>.db`，再用 `docker compose cp` 复制出来。不要在进程运行时手工复制 `data.db`。
- **升级前自动快照：** 对已存在且有待执行迁移的数据库，启动时会在数据库同目录写入 `<db>.pre-migrate-<当前 schema 版本>-<UTC 时间>.bak`，默认只保留最新 3 份。新建空库和无待执行迁移的数据库不会生成快照。快照写入失败时启动会以明确的 `upgrade aborted` 错误中止，旧表结构保持不变。可用 `TRICKLE_MIGRATE_BACKUP=false` 关闭，或用 `TRICKLE_MIGRATE_BACKUP_KEEP` 调整保留份数。
- **恢复：** 停止容器，用备份替换 `/data/data.db`（修正 uid 10001 的所有者），删除残留的 `data.db-wal` / `data.db-shm`，再用对应镜像启动。若用升级前快照回滚表结构，需要同时使用旧镜像。完整步骤见[部署文档](docs/zh-CN/deployment.md#备份与恢复)。
- **数据保留：** `TRICKLE_RETENTION_DAYS`（默认 `0`，不清理）会以后台分批方式删除超过指定天数的事件与会话，累计删除量达到阈值后再执行 `VACUUM` 回收磁盘空间。软删除站点本身不会自动清理。清理状态与暂停/恢复位于**系统设置 → 数据保留与存储**，详见[配置文档](docs/zh-CN/configuration.md#数据生命周期)。

## 从源码构建

环境要求：

- Go **1.26.12**（纯 Go SQLite 驱动要求）
- Node.js **24** 和 pnpm **11**（构建仪表盘）；执行 `corepack enable` 会自动使用 `web/package.json` 中锁定的版本
- 不需要 C 编译器（`CGO_ENABLED=0` 可构建）

```bash
pnpm --dir web install
pnpm --dir web run build
go build -trimpath -ldflags "-s -w -X main.version=v0.1.0" -o bin/trickle ./cmd/trickle
./bin/trickle -db data.db
```

也可以直接运行 `make release`，它会先构建前端再生成单二进制。仓库保留了 `web/dist/.gitkeep`，所以前端尚未构建时 Go 仍可编译；此时访问 `/` 会提示仪表盘尚未构建。`make dist` 会在 `./dist` 下生成 Linux 和 Windows 的发布压缩包。

### 构建 Docker 镜像

镜像直接嵌入 `web/dist`，不再在镜像内构建前端，所以需要先构建仪表盘；`make docker` 会自动完成这两步：

```bash
pnpm --dir web install
pnpm --dir web run build
docker build -t trickle:local .
docker run --rm -p 3000:3000 -v trickle-data:/data \
  -e TRICKLE_ADMIN_PASSWORD=change-me trickle:local
```

## 开发

```bash
node scripts/dev.mjs      # API :3000 + Vite 热更新 :5173
make test                 # Go 单元 + 集成测试
make race                 # go test -race
make typecheck            # vue-tsc
pnpm --dir web run test         # 前端单元测试（Vitest）
pnpm --dir web run lint         # ESLint（Vue + TypeScript）
pnpm --dir web run format:check # Prettier 格式检查；`format` 自动修复
make e2e                  # 真实浏览器端到端测试（需要 Chrome/Edge）
make bench                # 分析查询基准
make bench-large          # 100 万事件 / 365 天分页基准（准备数据较慢）
```

开发脚本会构建临时二进制，并同时启动 API 与 Vite。测试矩阵和 PR 约定见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 文档

| 文档 | English | 中文 |
|---|---|---|
| 文档索引 | [docs/README.md](docs/README.md) | [docs/README.md](docs/README.md) |
| 部署与运维 | [Deployment](docs/en/deployment.md) | [部署](docs/zh-CN/deployment.md) |
| 配置参考 | [Configuration](docs/en/configuration.md) | [配置](docs/zh-CN/configuration.md) |
| Tracker 埋点 | [Tracking](docs/en/tracking.md) | [埋点](docs/zh-CN/tracking.md) |
| HTTP API | [API](docs/en/api.md) | [API](docs/zh-CN/api.md) |
| 从 Umami/Plausible 迁移 | [Migrating data](docs/en/migrate-from-umami.md) | [迁移数据](docs/zh-CN/migrate-from-umami.md) |

## 项目状态

Trickle 仍处于 1.0 之前。核心采集和仪表盘流程已经完成，并有单元测试、集成测试、浏览器测试和 Docker 冒烟测试覆盖。以下内容暂不在范围内：

- 团队、角色和多用户权限
- 漏斗、目标、热图和会话回放（可选浏览器错误监控已支持但默认关闭）
- 内置的定时备份（可在 cron 或 systemd timer 中调用 `trickle -backup`）
- 水平扩展，或多个副本共享同一个 SQLite 文件
- 简体中文与英文之外的更多界面语言

## 许可证

Trickle 使用 [MIT License](LICENSE)。vendored Umami tracker 和仪表盘设计参考的许可说明见 [NOTICE.md](NOTICE.md)。
