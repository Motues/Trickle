# 部署与运维

**简体中文** · [English](../en/deployment.md)

Trickle 面向单机、单进程部署，每个数据库只运行一个实例。发布镜像同时推送 Docker Hub 的 `motues/trickle` 和 GitHub Container Registry 的 `ghcr.io/motues/trickle`，均支持 `linux/amd64` 和 `linux/arm64`。同一个发布还会在 GitHub Releases 中附带 Linux 和 Windows 的自包含压缩包，见 [原生二进制](#原生二进制)。

## 环境要求

- 64 位 Linux 主机（macOS/Windows 的 Docker Desktop 可用于试用）
- Docker Engine 24+ 与 Compose v2，或直接运行原生二进制
- 本地磁盘存放 SQLite 数据库
- 可选：HTTPS 反向代理、用于地区/城市的 MaxMind 格式 GeoIP **城市**数据库（国家数据已内置）

容器以 uid/gid `10001` 运行。如果使用 bind mount 而不是命名卷，请确保目录对 `10001` 可写：

```bash
sudo install -d -o 10001 -g 10001 /srv/trickle
```

## Docker Compose

仓库包含 [docker-compose.yml](../../docker-compose.yml)：

```bash
git clone https://github.com/Motues/Trickle.git
cd Trickle
# 可选：首次启动前在 docker-compose.yml 中设置 TRICKLE_ADMIN_PASSWORD；
# 留空则自动生成随机密码并在日志中打印一次。
docker compose up -d
docker compose logs -f trickle
```

打开 <http://localhost:3000>。第一个账号是 `admin`，密码为 `docker-compose.yml` 中 `TRICKLE_ADMIN_PASSWORD` 的值；该值为空时，从启动日志中读取生成的密码：

```bash
docker compose logs trickle | grep password
```

生成的密码只打印一次。数据库中已有用户后，`TRICKLE_ADMIN_PASSWORD` 不再生效。

### 端口与暴露范围

示例把 `3000` 端口发布到所有网卡。反向代理在同一台主机时，建议只绑定环回地址：

```yaml
ports:
  - "127.0.0.1:3000:3000"
```

也可以删除 `ports`，让反向代理通过共享 Docker 网络访问。不要把 3000 端口在没有 TLS 和可信代理的情况下直接暴露到公网。

### 环境变量

全部变量见[配置文档](configuration.md)。示例 Compose 中 `TRICKLE_ADMIN_PASSWORD` 为空（自动生成随机密码并打印一次），`TRICKLE_COOKIE_SECURE` 默认关闭；其它设置需要自行加到 `environment:` 下。直接编辑 Compose 文件即可，不需要 `.env`。如果显式设置 `TRICKLE_SECRET`，请在备份和恢复时保持同一个值；否则已启用双因素认证的账号将无法用 TOTP 验证码登录，详见[TRICKLE_SECRET 与双因素认证](#trickle_secret-与双因素认证)。

### 容器运行面收紧

示例 Compose 以只读根文件系统运行容器，提供临时的 `/tmp` tmpfs，并使用 `cap_drop: [ALL]`、`security_opt: [no-new-privileges:true]`。进程本身已使用 uid/gid `10001`，需要持久化的状态只在 `/data`：

- `data.db`、WAL/SHM 与升级前快照位于 `/data`。
- 下载或上传的城市库默认位于 `/data/geoip`；如果把 `TRICKLE_GEOIP_DIR` 指向别处，请把该目录挂载为可写。
- `/tmp` 只是临时空间（例如 GeoIP 上传校验），不需要跨重启保留。

可用 `docker compose config` 检查最终配置，`docker compose up -d` 启动，再用 `docker compose ps` 或 `curl -fsS http://127.0.0.1:3000/readyz` 检查健康状态（容器健康检查使用 `/readyz`）。如果新增其他可写路径，请单独添加卷或 tmpfs，并保持根文件系统只读。

## 单实例数据库锁

每个服务实例都会对 SQLite 文件旁的 `<数据库>.lock` 加操作系统级独占锁（Unix 使用 flock，Windows 使用 `LockFileEx`）。在同一个数据库上启动第二个服务会以非零状态退出，并提示 `store: database is already in use by another Trickle instance: <path>.lock`。进程退出时操作系统会自动释放锁（残留的 `.lock` 文件无害），因此停止第一个实例后可以正常重新启动。短生命周期运维命令（`-backup`、`-create-user`、`-create-website`、`-list-websites`、`-reset-password`、`-reset-2fa`、`-purge-website`、`-cleanup`、`-migrate-down`）会跳过该锁，以便在运行中的数据卷上使用；在服务运行时请谨慎使用。

## 原生二进制

每次发布都会在 [GitHub Releases](https://github.com/Motues/Trickle/releases) 附带自包含压缩包：仪表盘、tracker、数据库迁移和 API 都内嵌在可执行文件里，运行时不需要 Node.js、PostgreSQL、Redis 或 Docker。构建目标为 `linux/amd64`、`linux/arm64`、`windows/amd64` 和 `windows/arm64`：

```text
trickle_<version>_linux_amd64.tar.gz
trickle_<version>_linux_arm64.tar.gz
trickle_<version>_windows_amd64.zip
trickle_<version>_windows_arm64.zip
SHA256SUMS
```

下载对应平台的压缩包和 `SHA256SUMS`，校验后解压。压缩包内包含 `trickle` 可执行文件（Windows 为 `trickle.exe`）、`LICENSE`、`NOTICE.md` 和 `README.md`：

```bash
sha256sum --check SHA256SUMS
tar -xzf trickle_0.1.0_linux_amd64.tar.gz
./trickle_0.1.0_linux_amd64/trickle -db /var/lib/trickle/data.db
```

Windows 上解压 zip 后运行 `trickle.exe -db C:\trickle\data.db`。`-db` 参数和 `TRICKLE_*` 环境变量与容器中的行为一致。进程需要对数据库所在目录有写权限，默认监听 `:3000`，可用 `TRICKLE_ADDR` 等配置调整。一个最小的 systemd 单元：

```ini
[Unit]
Description=Trickle analytics
After=network-online.target

[Service]
User=trickle
WorkingDirectory=/var/lib/trickle
ExecStart=/opt/trickle/trickle -db /var/lib/trickle/data.db
Environment=TRICKLE_ADDR=127.0.0.1:3000
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

## HTTPS 与反向代理

只要浏览器通过 HTTPS 访问仪表盘，就应设置 `TRICKLE_COOKIE_SECURE=true`。反向代理必须保留原始 `Host` 头，并设置 `X-Forwarded-For`（或 `TRICKLE_CLIENT_IP_HEADER` 指定的头）。

### Caddy

```caddyfile
analytics.example.com {
    reverse_proxy 127.0.0.1:3000
}
```

Caddy 会自动申请和续期证书，并设置转发头。Trickle 保持绑定 `127.0.0.1:3000` 即可。

### Nginx

```nginx
server {
    listen 443 ssl;
    server_name analytics.example.com;

    ssl_certificate     /etc/letsencrypt/live/analytics.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/analytics.example.com/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

如果代理在另一台主机或另一个 Docker 网络，请把它的地址/CIDR 加入 `TRICKLE_TRUSTED_PROXIES`，否则 Trickle 会忽略转发 IP，记录代理地址。

### 反向代理后的真实 IP

Trickle 只会在 TCP 对端属于 `TRICKLE_TRUSTED_PROXIES` 时，采用 `TRICKLE_CLIENT_IP_HEADER`（默认 `X-Forwarded-For`）解析出的客户端地址。代理解析不到真实地址时，所有访客都会塌缩成代理自己：常见的是 `172.18.0.1`（Docker 网桥网关）、`172.17.0.1`，或同机代理的 `127.0.0.1`。表现是所有流量都来自同一个国家、所有访客共用同一个身份，日志里每条请求也是同一个 IP。

Nginx 必须设置转发头并保留原始 `Host`：

```nginx
location / {
    proxy_pass http://127.0.0.1:3000;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

`$proxy_add_x_forwarded_for` 会追加连接到 nginx 的那个地址，这正是 Trickle 期望的形式：它从右往左读取该头并跳过受信代理，因此客户端自己伪造的 `X-Forwarded-For` 前缀无法冒充真实地址。

验证方式：设置 `TRICKLE_LOG_LEVEL=debug` 后访问一次面板。成功请求只在 debug 级别输出，每行同时带两个地址和请求 ID：

```text
level=DEBUG msg=http method=GET path=/api/auth/status status=200 duration_ms=1 ip=203.0.113.9 request_id=4f9c2a7b0d1e4f6a8b3c5d7e9f0a1b2c peer=172.18.0.1
```

`ip` 是 Trickle 实际使用的地址；`peer` 是 TCP 对端，仅在两者不同时输出。`request_id` 与响应头 `X-Request-ID` 以及 JSON 错误响应里的 `requestId` 一致。如果 `ip` 仍然是代理地址，说明转发头缺失或代理不在受信列表中。概览页的访客地图是最直观的检查：来自各地的流量却只点亮同一个国家，就说明地址没有传进来。

私有地址（`10/8`、`172.16/12`、`192.168/16`、环回）永远不会解析出国家。只在局域网内访问的面板，国家列会为空，这是预期行为。

## 备份与恢复

数据库是 `/data` 卷中的单个 SQLite 文件。服务运行时优先使用内置的在线备份：

```bash
mkdir -p backups
name="data-$(date +%F-%H%M%S).db"
docker compose exec trickle trickle -backup "/data/backups/$name"
docker compose cp "trickle:/data/backups/$name" "backups/$name"
```

`trickle -backup <path>` 打开数据库时不会执行迁移，而是通过 SQLite 的 `VACUUM INTO` 写入独立、一致的快照。运行中的服务可以继续接收写入，快照包含复制开始前已提交的数据。原生二进制使用同样的命令：

```bash
./trickle -db /var/lib/trickle/data.db -backup "/var/backups/trickle/data-$(date -u +%Y%m%d-%H%M%S).db"
```

- 成功时打印 `backup written: <path> (<bytes>)`。目标必须不存在：已存在文件或任何 I/O 失败都会以非零状态退出，脚本可以据此发现失败，备份也不会覆盖上一份。每次请使用带时间戳的新文件名。
- 备份文件权限为 `0600`。请把备份放在 Docker 卷之外，并复制到其他机器。备份包含密码哈希、双因素认证密文和分析数据，请按敏感文件保护。
- 产物是普通的 SQLite 数据库文件，不依赖服务的 WAL 或其他状态；按下面的步骤恢复后即可打开。
- `-backup` 不能与 `-create-website`、`-create-user`、`-migrate-down` 同时使用。

容器已停止，或备份 bind mount 的宿主目录时，仍可使用离线复制方式。复制前必须先停止容器，确保 WAL 已完成 checkpoint；不要在容器运行时手工复制 `data.db`，因为 `data.db-wal` 中尚未 checkpoint 的写入可能丢失：

```bash
docker compose stop trickle
docker compose cp trickle:/data/data.db "backups/data-$(date +%F-%H%M%S).db"
docker compose start trickle
```

### 定时备份

Trickle 不内置备份定时器。可用 cron 或 systemd timer 调用 `-backup`，每次使用新的目标文件名并清理旧文件，例如：

```bash
#!/bin/sh
set -eu
mkdir -p /var/backups/trickle
stamp=$(date -u +%Y%m%d-%H%M%S)
/opt/trickle/trickle -db /var/lib/trickle/data.db \
  -backup "/var/backups/trickle/data-$stamp.db"
# 保留大约两周的每日快照。
find /var/backups/trickle -name 'data-*.db' -type f -mtime +14 -delete
```

Compose 部署可执行 `docker compose exec trickle trickle -backup "/data/backups/data-<stamp>.db"`，再用 `docker compose cp` 复制出来；注意备份会先写入容器卷内。

### 恢复

替换数据库前必须先停止容器。运行中的进程会继续写入旧文件及其 WAL，因此恢复始终是离线操作。

```bash
docker compose stop trickle
docker compose cp backups/data-2026-12-11-120000.db trickle:/data/data.db
# 应用以 uid 10001 运行；docker cp 可能改变所有者，需要修正
docker compose run --rm --user root --entrypoint chown trickle 10001:10001 /data/data.db
# 清掉旧数据库残留的 WAL/SHM
docker compose run --rm --user root --entrypoint sh trickle -c \
  'rm -f /data/data.db-wal /data/data.db-shm'
docker compose start trickle
```

用 `curl -fsS http://127.0.0.1:3000/readyz`、`trickle -check` 和登录（包括已启用双因素认证账号的 TOTP 验证）验证恢复结果。备份命令生成的是独立 SQLite 文件，没有需要一起复制的 WAL/SHM；但仍必须删除旧数据库残留的 `data.db-wal` / `data.db-shm`。

如果使用 bind mount，停止容器后在宿主目录按同样方式替换文件（修正 uid 10001 的所有者，并删除旁边的残留 WAL/SHM）。

如需回滚表结构升级，把自动生成的升级前快照（`data.db.pre-migrate-<version>-<timestamp>.bak`）或手工备份恢复为 `/data/data.db`，删除残留 WAL/SHM，再启动**旧镜像**。快照名称中的版本号是升级前的 schema 版本，可按目录列表选择正确的一份。

### TRICKLE_SECRET 与双因素认证

`TRICKLE_SECRET` 除了签名仪表盘会话，还用于派生 TOTP 密钥的加密密钥，因此备份和恢复时要把它和数据库当作一对状态处理：

- `TRICKLE_SECRET` 留空（默认）时，自动生成的 secret 保存在数据库的 `app_setting` 表中。用 `trickle -backup` 备份数据库、再恢复同一个文件时，secret 和 TOTP 密文一起恢复，已启用的双因素认证无需额外操作即可继续使用。
- 显式设置了 `TRICKLE_SECRET` 时，它不在数据库里。恢复备份时必须使用与备份时相同的 `TRICKLE_SECRET` 环境变量。如果换了值，旧 TOTP 密钥无法解密：该账号仍可用一次性恢复码登录（恢复码只保存 SHA-256 哈希，不依赖 secret），但 TOTP 验证码登录会失败并提示 `two-factor authentication is unavailable`。此时可以换回原来的 secret，也可以先用恢复码登录后关闭并重新设置 2FA，或直接离线重置。
- 离线重置命令会删除目标用户的 TOTP 密钥、全部恢复码和未完成的登录 challenge，并撤销其全部仪表盘会话；之后用户用密码登录即可重新设置双因素认证：

```bash
# 服务运行中也可执行（会跳过实例锁）
docker compose exec trickle trickle -db /data/data.db -reset-2fa admin
# 原生二进制
./bin/trickle -db /var/lib/trickle/data.db -reset-2fa admin
```

成功时输出 `user_id=...`、`username=...`、`two_factor_reset=true`；加 `-json` 输出 JSON。用户不存在时命令以非零状态退出。请把同一份 `TRICKLE_SECRET` 随备份一起保存在安全位置，或从一开始就留空让它随数据库备份恢复，以避免恢复后 2FA 不可用。

## 数据保留与磁盘空间

自动数据保留默认关闭（`TRICKLE_RETENTION_DAYS=0`）。设置为天数后，后台任务会删除超过该时间窗口的事件，再删除超过同一截止时间且不再有事件引用的会话。删除按小批次进行并在批次间停顿，避免阻塞采集写入；软删除站点本身不会被清理，它的事件和会话和其他数据一样按保留期过期，但站点行仍然保留。

- 首次清理在启动后很快运行，之后每隔 `TRICKLE_RETENTION_INTERVAL`（默认 `1h`）运行。
- **系统设置 → 数据保留与存储** 展示数据库与 WAL 大小、事件/会话行数、最老/最新事件时间、保留配置以及上次清理和删除数量，并提供暂停/恢复按钮（暂停状态重启后保持）。同样的状态可通过 `GET /api/settings/system/storage` 和暂停/恢复接口获取。
- 只有自启动或上次 `VACUUM` 以来的累计删除行数达到 `TRICKLE_RETENTION_VACUUM_THRESHOLD`（默认 `50000`）时才会回收空间。`VACUUM` 执行期间会占用唯一的写连接，采集可能短暂停顿；把阈值设为 `0` 可关闭自动 `VACUUM`，改在低峰期手工执行。
- 数据保留只改写当前数据库，不会修改备份：清理前生成的备份仍包含旧数据，恢复该备份会让这些数据重新出现。请在允许清理源数据前，把备份保留足够长的时间以满足合规或恢复需求。
- 如果维护窗口需要可预测的写入延迟，可以先暂停清理，结束后再恢复。暂停标志保存在数据库中，重启容器不会悄悄恢复清理。

## 升级

对已存在且有待执行迁移的数据库，启动时会在数据库文件同目录写入快照：

```text
data.db.pre-migrate-<当前 schema 版本>-<YYYYMMDD-HHMMSS（UTC）>.bak
```

默认保留最新的 `TRICKLE_MIGRATE_BACKUP_KEEP` 份（默认 3），更旧的会自动清理。新建空库和已经执行完全部迁移的数据库不会生成快照。如果快照无法写入（例如 `/data` 只读或已满，或目标路径上存在非普通文件），启动会以明确的 `pre-migration backup ... failed (upgrade aborted)` 错误失败，表结构保持旧版本。排除原因后重新启动即可。如果由外部流程管理升级前备份，可设置 `TRICKLE_MIGRATE_BACKUP=false`。

```bash
# 可选：较大升级前额外留一份保留更久的备份
name="pre-upgrade-$(date +%F).db"
docker compose exec trickle trickle -backup "/data/backups/$name"
docker compose cp "trickle:/data/backups/$name" "backups/$name"

docker compose pull
docker compose up -d
docker compose logs -f trickle
```

启动时会自动执行迁移。正常运行时迁移只向前；如果迁移改变了表结构，仅回滚镜像不够，必须按[恢复](#恢复)步骤同时恢复升级前快照（或手工备份）和旧镜像。

生产环境建议固定版本，而不是跟随 `latest`：

```yaml
image: motues/trickle:0.1.0
# 或者：ghcr.io/motues/trickle:0.1.0
```

## 镜像标签

两个仓库使用相同的标签：

| 标签 | 含义 |
|---|---|
| `latest` | 最新稳定版；只有非预发布的 `v*` 标签才会更新。 |
| `0.1.0` | 精确版本（去掉 `v` 前缀）。 |
| `0.1` | `0.1` 系列的最新补丁。 |
| `sha-<short>` | 手动触发的工作流构建，不是正式发布。 |

镜像同时构建 `linux/amd64` 和 `linux/arm64`，发布工作流还会附带 SBOM 和 provenance 证明，并发布上文所述的原生压缩包。

## 发布镜像

发布工作流位于 [.github/workflows/release.yml](../../.github/workflows/release.yml)，会把容器镜像推送到两个仓库，并把原生压缩包附加到 GitHub Release：

```text
ghcr.io/motues/trickle
motues/trickle
```

Docker Hub 需要两个仓库 secret：

| Secret | 值 |
|---|---|
| `DOCKERHUB_USERNAME` | 拥有 `motues/trickle` 的 Docker Hub 账号 |
| `DOCKERHUB_TOKEN` | 具有读写权限的 Docker Hub access token |

在 **Settings → Secrets and variables → Actions** 中添加。Docker Hub 上必须存在 `motues` 命名空间和 `trickle` 仓库；如果 token 有权限，首次推送也可以创建仓库。

GHCR 使用工作流自带的 `GITHUB_TOKEN` 和 `packages: write` 权限，不需要额外 secret。首次推送后，如果希望匿名拉取，需要到 **Package settings → Change visibility** 把 package 设为 public；私有 package 需要先 `docker login ghcr.io`。

推送 semver 标签即可发布稳定版：

```bash
git tag v0.1.0
git push origin v0.1.0
```

工作流会：

1. 运行格式检查、lint、类型检查、单元测试和 i18n 校验，并只构建一次前端，同时提供给容器镜像和原生压缩包；
2. 运行 `gofmt`、`go vet`、Go 测试和 `govulncheck`；
3. 用 `GITHUB_TOKEN` 登录 GHCR，用两个 secret 登录 Docker Hub；
4. 在同一个 buildx 任务中构建 `linux/amd64` 和 `linux/arm64`，直接复用前端产物，不再在镜像内重新编译；
5. 打包 Linux 和 Windows 的 `amd64`/`arm64` 压缩包和 `SHA256SUMS`，附加到 GitHub Release；
6. 向两个仓库推送 `0.1.0`、`0.1` 和 `latest`。

预发布标签（例如 `v0.2.0-rc.1`）会发布版本号和二进制压缩包，但不会移动 `latest` 或次版本标签，GitHub Release 也会标记为预发布。

需要手动构建时，进入 **Actions → Release → Run workflow**。版本留空会发布 `sha-<short>` 且不创建 GitHub Release；填写 `0.1.5` 之类的版本则会一并发布该版本及其二进制压缩包。只有确认要提升该构建时才勾选 “Also update the latest tag”。

验证两个仓库：

```bash
docker pull motues/trickle:0.1.0
docker pull ghcr.io/motues/trickle:0.1.0
docker run --rm ghcr.io/motues/trickle:0.1.0 -version
```

## GeoIP

Trickle 把一份国家级数据库编译进二进制（DB-IP Lite，CC BY 4.0），开箱即可用，无需挂载或配置。内置库只提供国家，地区与城市为空。

需要地区与城市时，下载 MaxMind 格式的城市库（DB-IP Lite City 或 GeoLite2），放到主机目录并只读挂载：

```yaml
services:
  trickle:
    volumes:
      - trickle-data:/data
      - ./geoip:/geoip:ro
    environment:
      TRICKLE_GEOIP_DB: /geoip/GeoLite2-City.mmdb
```

配置的文件优先；文件缺失或格式错误时，Trickle 会记录警告并回退到内置国家库，而不是在缺少地理信息的情况下启动。

内置库在编译时嵌入。更新方式：`node scripts/fetch-geoip.mjs` 后重新编译；详见 [配置](configuration.md)。设置 `TRICKLE_GEOIP_EMBEDDED=false` 可完全移除内置库。分发数据库前请确认其许可。

## 健康检查、指标与资源

```bash
docker compose ps
docker compose logs --tail=200 trickle
curl -fsS http://127.0.0.1:3000/healthz
curl -fsS http://127.0.0.1:3000/readyz
```

`/healthz` 是最小存活（liveness）端点：只要进程还能响应 HTTP 就返回 `200 {"ok":true}`，不检查依赖；用于不应因 SQLite 短暂不可用而重启进程的存活探针。

`/readyz` 是就绪（readiness）端点：只有 SQLite 能响应、schema 与二进制内嵌的最新迁移一致、写入队列未满且最近 60 秒没有写入失败时才返回 200：

```json
{"ok":true,"version":"v0.1.0","uptimeSeconds":42,
 "checks":{"database":{"ok":true},"schema":{"ok":true,"version":2,"expectedVersion":2},
           "ingest":{"ok":true,"queueDepth":0,"queueSize":8192,"failed":0,
                     "recentFailures":0,"recentFailureWindowSeconds":60}}}
```

否则返回 `503`，失败的检查项标记 `"ok":false` 并带简短静态 `status`（例如 `database unavailable` 或 `recent write failures`）。响应不包含路径、配置或原始错误。

镜像内置的 `HEALTHCHECK`（以及 Compose 健康检查）使用 `/readyz`，因此数据库故障或持续写入失败会把容器标为不健康。Docker 本身不会因不健康而重启容器；Kubernetes 存活探针或进程守护使用 `/healthz`，就绪探针和监控面板使用 `/readyz`。启动完成后 Compose 会显示 `healthy`。

### Prometheus 指标

把 `TRICKLE_METRICS_TOKEN` 设为足够长的随机值，抓取 `/metrics` 时带 Bearer token：

```bash
curl -fsS -H "Authorization: Bearer $TRICKLE_METRICS_TOKEN" http://127.0.0.1:3000/metrics
```

```yaml
scrape_configs:
  - job_name: trickle
    metrics_path: /metrics
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/trickle-metrics-token
    static_configs:
      - targets: ["127.0.0.1:3000"]
```

如果未配置 `TRICKLE_METRICS_TOKEN`，`/metrics` 只接受已登录管理员会话，因此 Prometheus 实践中需要设置 token。所有指标族见 [API](api.md#45-metrics)。常用查询与告警：

```promql
# 队列利用率与最近写入失败
trickle_ingest_queue_depth / trickle_ingest_queue_capacity
trickle_ingest_recent_failures > 0
increase(trickle_ingest_failed_total[5m]) > 0

# GeoIP 上游错误
increase(trickle_geoip_upstream_errors_total[15m]) > 0

# 分析查询 P95 延迟
histogram_quantile(0.95,
  sum by (le, query) (rate(trickle_query_duration_seconds_bucket[5m])))
```

写入队列也可在 `/readyz` 观察。如果 `trickle_ingest_queue_depth` 长期接近 `trickle_ingest_queue_capacity`，或 `failed` 持续增长，请检查磁盘 I/O，并适当调整 `TRICKLE_QUEUE_SIZE` / `TRICKLE_BATCH_SIZE`。

### 自检

`trickle -check` 在不启动服务、不触碰数据库的前提下校验配置与安装：

```bash
docker compose run --rm trickle -db /data/data.db -check
# 原生二进制：
./bin/trickle -db /var/lib/trickle/data.db -check
```

每项检查输出一行 `OK` / `WARN` / `FAIL` / `SKIP` / `INFO`，存在关键失败时以非零状态退出。它检查配置与 `TRICKLE_SECRET`，以只读方式打开已有数据库检查 schema 版本和 `PRAGMA integrity_check`，验证内嵌仪表盘，并打开启动时会使用的 GeoIP 数据库。数据库不存在只记为警告，因为首次启动会创建并迁移；`-check` 不会创建、迁移或修改数据库。恢复后或升级前建议运行。

SQLite 页缓存上限为 `TRICKLE_DB_CACHE_MIB + TRICKLE_DB_READ_CONNS × TRICKLE_DB_READ_CACHE_MIB`（默认共 32 MiB），估算方式与实测基线见 [配置文档](configuration.md#sqlite-内存调优)。通常设置一个简单的内存上限即可：

```yaml
services:
  trickle:
    deploy:
      resources:
        limits:
          memory: 256M
```

## 常见问题

| 现象 | 检查 |
|---|---|
| 打开 `/data/data.db` 报 `permission denied` | bind mount 所有者；进程 uid 为 10001。 |
| 登录成功后会话立即失效 | 使用 HTTP 却设置了 `TRICKLE_COOKIE_SECURE=true`，或代理丢弃了 `Set-Cookie`。 |
| TOTP 验证码登录失败并提示 `two-factor authentication is unavailable` | `TRICKLE_SECRET` 与启用 2FA 时不同（更换过 secret，或恢复时用了错误的环境变量）。换回原 secret，或用恢复码登录后重新设置 2FA，或运行 `trickle -reset-2fa <username>` 离线关闭；见[TRICKLE_SECRET 与双因素认证](#trickle_secret-与双因素认证)。 |
| 验证器丢失或恢复码用尽 | 运行 `trickle -reset-2fa <username>` 离线关闭该账号的 2FA 并撤销其会话，之后用密码登录重新设置。 |
| 所有访客都显示代理 IP | 代理没有设置 `X-Forwarded-For`，或代理地址不在 `TRICKLE_TRUSTED_PROXIES`。见[反向代理后的真实 IP](#反向代理后的真实-ip)。 |
| tracker 请求返回 `website not found` | 站点没有匹配的域名，也没有传 `data-website-id`。 |
| 仪表盘提示静态资源未构建 | 构建 Go 二进制时没有 `web/dist`；使用 `make release`，或在 `docker build` 前先执行 `make web-build`。 |
| 恢复后容器不健康 | 残留 `data.db-wal` / `data.db-shm`、文件所有者错误，或备份损坏。 |
| 启动失败并提示 `pre-migration backup ... failed (upgrade aborted)` | `/data` 只读或已满，或快照路径被目录/文件占用；表结构未被修改，排除原因后重启。 |
| `-backup` 提示 `backup target already exists` | 每次调用都需要新的目标路径；请使用带时间戳的文件名，不要覆盖旧备份。 |
| `/metrics` 返回 `401` | 设置 `TRICKLE_METRICS_TOKEN` 后发送 `Authorization: Bearer <token>`，或以管理员身份登录。 |
| 容器不健康但 `/healthz` 返回 `200` | `/readyz` 失败；检查 SQLite、schema 版本或最近的写入失败。 |
