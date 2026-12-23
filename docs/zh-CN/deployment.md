# 部署与运维

**简体中文** · [English](../en/deployment.md)

Trickle 面向单机、单进程部署，每个数据库只运行一个实例。发布镜像同时推送
Docker Hub 的 `motues/trickle` 和 GitHub Container Registry 的
`ghcr.io/motues/trickle`，均支持 `linux/amd64` 和 `linux/arm64`。同一个发布
还会在 GitHub Releases 中附带 Linux 和 Windows 的自包含压缩包，见
[原生二进制](#原生二进制)。

## 环境要求

- 64 位 Linux 主机（macOS/Windows 的 Docker Desktop 可用于试用）
- Docker Engine 24+ 与 Compose v2，或直接运行原生二进制
- 本地磁盘存放 SQLite 数据库
- 可选：HTTPS 反向代理、用于地区/城市的 MaxMind 格式 GeoIP **城市**数据库（国家数据已内置）

容器以 uid/gid `10001` 运行。如果使用 bind mount 而不是命名卷，请确保目录对
`10001` 可写：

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

打开 <http://localhost:3000>。第一个账号是 `admin`，密码为 `docker-compose.yml`
中 `TRICKLE_ADMIN_PASSWORD` 的值；该值为空时，从启动日志中读取生成的密码：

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

也可以删除 `ports`，让反向代理通过共享 Docker 网络访问。不要把 3000 端口在
没有 TLS 和可信代理的情况下直接暴露到公网。

### 环境变量

全部变量见[配置文档](configuration.md)。示例 Compose 中
`TRICKLE_ADMIN_PASSWORD` 为空（自动生成随机密码并打印一次），
`TRICKLE_COOKIE_SECURE` 默认关闭；其它设置需要自行加到 `environment:` 下。
直接编辑 Compose 文件即可，不需要 `.env`。

## 原生二进制

每次发布都会在 [GitHub Releases](https://github.com/Motues/Trickle/releases)
附带自包含压缩包：仪表盘、tracker、数据库迁移和 API 都内嵌在可执行文件里，
运行时不需要 Node.js、PostgreSQL、Redis 或 Docker。构建目标为
`linux/amd64`、`linux/arm64`、`windows/amd64` 和 `windows/arm64`：

```text
trickle_<version>_linux_amd64.tar.gz
trickle_<version>_linux_arm64.tar.gz
trickle_<version>_windows_amd64.zip
trickle_<version>_windows_arm64.zip
SHA256SUMS
```

下载对应平台的压缩包和 `SHA256SUMS`，校验后解压。压缩包内包含 `trickle`
可执行文件（Windows 为 `trickle.exe`）、`LICENSE`、`NOTICE.md` 和 `README.md`：

```bash
sha256sum --check SHA256SUMS
tar -xzf trickle_0.1.0_linux_amd64.tar.gz
./trickle_0.1.0_linux_amd64/trickle -db /var/lib/trickle/data.db
```

Windows 上解压 zip 后运行 `trickle.exe -db C:\trickle\data.db`。`-db` 参数和
`TRICKLE_*` 环境变量与容器中的行为一致。进程需要对数据库所在目录有写权限，
默认监听 `:3000`，可用 `TRICKLE_ADDR` 等配置调整。一个最小的 systemd 单元：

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

只要浏览器通过 HTTPS 访问仪表盘，就应设置 `TRICKLE_COOKIE_SECURE=true`。反向
代理必须保留原始 `Host` 头，并设置 `X-Forwarded-For`（或
`TRICKLE_CLIENT_IP_HEADER` 指定的头）。

### Caddy

```caddyfile
analytics.example.com {
    reverse_proxy 127.0.0.1:3000
}
```

Caddy 会自动申请和续期证书，并设置转发头。Trickle 保持绑定
`127.0.0.1:3000` 即可。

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

如果代理在另一台主机或另一个 Docker 网络，请把它的地址/CIDR 加入
`TRICKLE_TRUSTED_PROXIES`，否则 Trickle 会忽略转发 IP，记录代理地址。

### 反向代理后的真实 IP

Trickle 只会在 TCP 对端属于 `TRICKLE_TRUSTED_PROXIES` 时，采用
`TRICKLE_CLIENT_IP_HEADER`（默认 `X-Forwarded-For`）解析出的客户端地址。代理解析不到
真实地址时，所有访客都会塌缩成代理自己：常见的是 `172.18.0.1`（Docker 网桥网关）、
`172.17.0.1`，或同机代理的 `127.0.0.1`。表现是所有流量都来自同一个国家、所有访客
共用同一个身份，日志里每条请求也是同一个 IP。

Nginx 必须设置转发头并保留原始 `Host`：

```nginx
location / {
    proxy_pass http://127.0.0.1:3000;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

`$proxy_add_x_forwarded_for` 会追加连接到 nginx 的那个地址，这正是 Trickle 期望的
形式：它从右往左读取该头并跳过受信代理，因此客户端自己伪造的
`X-Forwarded-For` 前缀无法冒充真实地址。

验证方式：设置 `TRICKLE_LOG_LEVEL=debug` 后访问一次面板。成功请求只在 debug 级别
输出，且每行同时带两个地址：

```text
level=DEBUG msg=http method=GET path=/api/auth/status status=200 ip=203.0.113.9 peer=172.18.0.1
```

`ip` 是 Trickle 实际使用的地址；`peer` 是 TCP 对端，仅在两者不同时输出。如果 `ip`
仍然是代理地址，说明转发头缺失或代理不在受信列表中。概览页的访客地图是最直观的
检查：来自各地的流量却只点亮同一个国家，就说明地址没有传进来。

私有地址（`10/8`、`172.16/12`、`192.168/16`、环回）永远不会解析出国家。只在局域网
内访问的面板，国家列会为空，这是预期行为。

## 备份与恢复

数据库是 `/data` 卷中的单个 SQLite 文件。复制前请先停止容器，确保 WAL 已完成
checkpoint，得到一致的快照。

```bash
mkdir -p backups
docker compose stop trickle
docker compose cp trickle:/data/data.db "backups/data-$(date +%F-%H%M%S).db"
docker compose start trickle
```

把备份放在 Docker 卷之外，并复制到其他机器。备份包含密码哈希和分析数据，请按
敏感文件保护。

### 恢复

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

用 `curl -fsS http://127.0.0.1:3000/healthz` 和登录验证恢复结果。

如果使用 bind mount，停止容器后按同样方式备份宿主目录。

## 升级

```bash
# 先备份
docker compose stop trickle
docker compose cp trickle:/data/data.db "backups/pre-upgrade-$(date +%F).db"
docker compose start trickle

docker compose pull
docker compose up -d
docker compose logs -f trickle
```

启动时会自动执行迁移。正常运行时迁移只向前；如果迁移改变了表结构，仅回滚镜像
不够，必须同时恢复升级前的数据库备份和旧镜像。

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

镜像同时构建 `linux/amd64` 和 `linux/arm64`，发布工作流还会附带 SBOM 和
provenance 证明，并发布上文所述的原生压缩包。

## 发布镜像

发布工作流位于 [.github/workflows/release.yml](../../.github/workflows/release.yml)，
会把容器镜像推送到两个仓库，并把原生压缩包附加到 GitHub Release：

```text
ghcr.io/motues/trickle
motues/trickle
```

Docker Hub 需要两个仓库 secret：

| Secret | 值 |
|---|---|
| `DOCKERHUB_USERNAME` | 拥有 `motues/trickle` 的 Docker Hub 账号 |
| `DOCKERHUB_TOKEN` | 具有读写权限的 Docker Hub access token |

在 **Settings → Secrets and variables → Actions** 中添加。Docker Hub 上必须存在
`motues` 命名空间和 `trickle` 仓库；如果 token 有权限，首次推送也可以创建仓库。

GHCR 使用工作流自带的 `GITHUB_TOKEN` 和 `packages: write` 权限，不需要额外
secret。首次推送后，如果希望匿名拉取，需要到 **Package settings → Change
visibility** 把 package 设为 public；私有 package 需要先 `docker login ghcr.io`。

推送 semver 标签即可发布稳定版：

```bash
git tag v0.1.0
git push origin v0.1.0
```

工作流会：

1. 运行格式检查、lint、类型检查、单元测试和 i18n 校验，并只构建一次前端，
   同时提供给容器镜像和原生压缩包；
2. 运行 `gofmt`、`go vet`、Go 测试和 `govulncheck`；
3. 用 `GITHUB_TOKEN` 登录 GHCR，用两个 secret 登录 Docker Hub；
4. 在同一个 buildx 任务中构建 `linux/amd64` 和 `linux/arm64`，直接复用前端
   产物，不再在镜像内重新编译；
5. 打包 Linux 和 Windows 的 `amd64`/`arm64` 压缩包和 `SHA256SUMS`，附加到
   GitHub Release；
6. 向两个仓库推送 `0.1.0`、`0.1` 和 `latest`。

预发布标签（例如 `v0.2.0-rc.1`）会发布版本号和二进制压缩包，但不会移动
`latest` 或次版本标签，GitHub Release 也会标记为预发布。

需要手动构建时，进入 **Actions → Release → Run workflow**。版本留空会发布
`sha-<short>` 且不创建 GitHub Release；填写 `0.1.3` 之类的版本则会一并发布该
版本及其二进制压缩包。只有确认要提升该构建时才勾选 “Also update the latest
tag”。

验证两个仓库：

```bash
docker pull motues/trickle:0.1.0
docker pull ghcr.io/motues/trickle:0.1.0
docker run --rm ghcr.io/motues/trickle:0.1.0 -version
```

## GeoIP

Trickle 把一份国家级数据库编译进二进制（DB-IP Lite，CC BY 4.0），开箱即可用，
无需挂载或配置。内置库只提供国家，地区与城市为空。

需要地区与城市时，下载 MaxMind 格式的城市库（DB-IP Lite City 或 GeoLite2），放到
主机目录并只读挂载：

```yaml
services:
  trickle:
    volumes:
      - trickle-data:/data
      - ./geoip:/geoip:ro
    environment:
      TRICKLE_GEOIP_DB: /geoip/GeoLite2-City.mmdb
```

配置的文件优先；文件缺失或格式错误时，Trickle 会记录警告并回退到内置国家库，而不是
在缺少地理信息的情况下启动。

内置库在编译时嵌入。更新方式：`node scripts/fetch-geoip.mjs` 后重新编译；详见
[配置](configuration.md)。设置 `TRICKLE_GEOIP_EMBEDDED=false` 可完全移除内置库。
分发数据库前请确认其许可。

## 健康检查、日志与资源

```bash
docker compose ps
docker compose logs --tail=200 trickle
curl -fsS http://127.0.0.1:3000/healthz
```

只有 SQLite 正常时，`/healthz` 才返回 HTTP 200：

```json
{"ok":true,"version":"v0.1.0","uptimeSeconds":42,"database":"/data/data.db",
 "ingest":{"queueDepth":0,"enqueued":120,"written":120,"batches":2,"failed":0}}
```

镜像内置 `HEALTHCHECK`；启动完成后 Compose 会显示 `healthy`。通常设置一个简单的
内存上限即可：

```yaml
services:
  trickle:
    deploy:
      resources:
        limits:
          memory: 256M
```

如果 `queueDepth` 长期接近 `TRICKLE_QUEUE_SIZE`，或者 `failed` 持续增长，请检查
磁盘 I/O，并适当增大 `TRICKLE_QUEUE_SIZE` / `TRICKLE_BATCH_SIZE`。

## 常见问题

| 现象 | 检查 |
|---|---|
| 打开 `/data/data.db` 报 `permission denied` | bind mount 所有者；进程 uid 为 10001。 |
| 登录成功后会话立即失效 | 使用 HTTP 却设置了 `TRICKLE_COOKIE_SECURE=true`，或代理丢弃了 `Set-Cookie`。 |
| 所有访客都显示代理 IP | 代理没有设置 `X-Forwarded-For`，或代理地址不在 `TRICKLE_TRUSTED_PROXIES`。见[反向代理后的真实 IP](#反向代理后的真实-ip)。 |
| tracker 请求返回 `website not found` | 站点没有匹配的域名，也没有传 `data-website-id`。 |
| 仪表盘提示静态资源未构建 | 构建 Go 二进制时没有 `web/dist`；使用 `make release`，或在 `docker build` 前先执行 `make web-build`。 |
| 恢复后容器不健康 | 残留 `data.db-wal` / `data.db-shm`、文件所有者错误，或备份损坏。 |
