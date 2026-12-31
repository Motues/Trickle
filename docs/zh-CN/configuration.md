# 配置

**简体中文** · [English](../en/configuration.md)

Trickle 通过环境变量配置。两个命令行参数（`-db`、`-addr`）可以覆盖对应的环境变量；其余参数用于一次性管理操作，执行完即退出。

## 环境变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `TRICKLE_ADDR` | `:3000` | HTTP 监听地址。`127.0.0.1:3000` 表示只监听本机。 |
| `TRICKLE_DB` | `data.db` | SQLite 数据库文件；父目录不存在时会自动创建。 |
| `TRICKLE_SECRET` | 自动生成并保存到数据库 | 用于会话 Cookie、会话 ID 和缓存令牌的 HMAC 密钥，并作为双因素认证 TOTP 密钥加密密钥的派生根。 |
| `TRICKLE_ADMIN_PASSWORD` | 空 | 只在数据库没有用户时使用；为空时生成随机密码并打印一次。 |
| `TRICKLE_COOKIE_SECURE` | `false` | 给会话 Cookie 加 `Secure`；HTTPS 部署应设为 `true`。 |
| `TRICKLE_SESSION_TTL` | `720h` | 仪表盘会话有效期（Go duration）。必须为正数，最长 `2160h`（90 天）；只影响之后的新登录。 |
| `TRICKLE_DB_CACHE_MIB` | `16` | 写连接的 SQLite 页缓存，单位 MiB（`1`–`4096`）。 |
| `TRICKLE_DB_READ_CACHE_MIB` | `4` | 每个只读连接的 SQLite 页缓存，单位 MiB（`1`–`4096`）。 |
| `TRICKLE_DB_READ_CONNS` | `4` | 只读连接池大小（`1`–`64`）。 |
| `TRICKLE_SALT_ROTATION` | `month` | 访客身份轮换周期：`month`、`day` 或 `none`。 |
| `TRICKLE_ENABLE_CLIENT_SALT` | `false` | 开启后把 tracker 载荷中校验过的客户端 salt 混入会话 ID 的 HMAC；关闭时完全忽略，旧会话 ID 保持不变。 |
| `TRICKLE_CLIENT_IP_HEADER` | `X-Forwarded-For` | 反向代理传递真实客户端 IP 的请求头。 |
| `TRICKLE_TRUSTED_PROXIES` | 环回 + 私有网段 | 允许提供客户端 IP 头的 CIDR，逗号分隔。 |
| `TRICKLE_DISABLE_BOT_CHECK` | `false` | 关闭基于 User-Agent 的机器人过滤。 |
| `TRICKLE_IGNORE_LOCALHOST` | `false` | 丢弃来自环回/私有地址的事件。 |
| `TRICKLE_QUERY_PARAMS` | `all` | 页面 URL 查询串保留策略：`all`、`redact` 或 `strip`。 |
| `TRICKLE_QUERY_PARAM_ALLOWLIST` | 空 | 逗号分隔的查询参数名白名单；设置后只保留这些参数。 |
| `TRICKLE_GEOIP_DB` | 空 | 可选的 MaxMind 格式数据库（`.mmdb`），用于补充地区与城市。 |
| `TRICKLE_GEOIP_EMBEDDED` | `true` | 使用编译进二进制的国家数据库。 |
| `TRICKLE_GEOIP_DIR` | 数据库同目录的 `geoip/` | 设置页下载/上传的城市库存放目录。 |
| `TRICKLE_GEOIP_AUTO_UPDATE` | `false` | 定期检查并下载更新的月度城市库。 |
| `TRICKLE_GEOIP_UPDATE_INTERVAL` | `24h` | 自动更新检查发布站的间隔（正数 Go duration）。 |
| `TRICKLE_GEOIP_SHA256` | 空 | 可选：期望的下载归档文件 SHA-256（64 位十六进制）；不匹配时拒绝并保留当前库。 |
| `TRICKLE_QUEUE_SIZE` | `8192` | 等待写入的事件队列上限。 |
| `TRICKLE_BATCH_SIZE` | `512` | 单个 SQLite 事务最多写入的事件数，不能大于队列长度。 |
| `TRICKLE_FLUSH_INTERVAL` | `250ms` | 未满批次最长等待多久后提交。 |
| `TRICKLE_INGEST_RATE_PER_MIN` | `120` | 每个 IP 对 `/api/send`、`/api/batch` 的每分钟请求预算；`0` 关闭限流。 |
| `TRICKLE_INGEST_BURST` | `60` | 采集端点的令牌桶突发容量；`0` 表示与每分钟预算相同。 |
| `TRICKLE_MAX_INFLIGHT` | `512` | 同时处理的采集请求上限，超出返回 `503`；`0` 关闭。 |
| `TRICKLE_MIGRATE_BACKUP` | `true` | 对已存在且有待执行迁移的数据库先做快照；快照失败会中止升级。 |
| `TRICKLE_MIGRATE_BACKUP_KEEP` | `3` | 数据库同目录保留的升级前快照份数（最小 `1`）。 |
| `TRICKLE_RETENTION_DAYS` | `0` | 删除超过该天数的事件与会话；`0` 表示不清理，可用范围 `0`–`365000`。 |
| `TRICKLE_RETENTION_INTERVAL` | `1h` | 清理任务的运行间隔，也是启动后首次运行前的等待时间。 |
| `TRICKLE_RETENTION_VACUUM_THRESHOLD` | `50000` | 自启动或上次 `VACUUM` 以来累计删除多少行后执行一次回收空间的 `VACUUM`；`0` 关闭自动 `VACUUM`。 |
| `TRICKLE_ERRORS_ENABLED` | `false` | 是否存储 tracker 通过 `data-errors` 发送的浏览器异常。默认关闭；关闭时错误请求返回 no-op 响应。 |
| `TRICKLE_ERROR_RETENTION_DAYS` | `30` | 删除超过该天数的浏览器错误记录；独立于 `TRICKLE_RETENTION_DAYS`，`0` 关闭错误清理。只有 `TRICKLE_ERRORS_ENABLED=true` 时才执行错误清理，清理时会同时删除已无任何事件引用的 `error_issue` 状态行。 |
| `TRICKLE_LOG_LEVEL` | `info` | `debug`、`info`、`warn` 或 `error`。 |
| `TRICKLE_LOG_FORMAT` | `text` | 日志格式：`text`（`key=value`）或 `json`（每行一个 JSON 对象）。 |
| `TRICKLE_METRICS_TOKEN` | 空 | `/metrics` 的 Bearer token；为空时 `/metrics` 仅允许已登录的管理员会话访问。 |

布尔值接受 Go `strconv` 的常见形式：`true`、`false`、`1`、`0`、`t`、`f`。空值视为未设置，所以 Compose 中留空会使用默认值。

### `TRICKLE_SECRET`

为空时，Trickle 会在首次启动生成 32 字节随机密钥，并保存到 `app_setting` 表。保持密钥稳定，会话、访客身份和双因素认证才能在重启后延续。

显式设置 `TRICKLE_SECRET` 会覆盖数据库中的值，且长度必须至少 32 字节：该密钥用于签名仪表盘会话，过短或可猜测的值会让攻击者伪造管理员 Cookie，因此 Trickle 会拒绝启动而不是静默接受。更换有效密钥会使现有仪表盘会话失效，并改变访客/会话 ID 的派生方式，已有访客可能被重新计数。单实例部署通常留空即可。

双因素认证的 TOTP 密钥也依赖这个 secret：TOTP 密钥使用由 `TRICKLE_SECRET` 经 HMAC-SHA256 域分离派生的 AES-256-GCM 密钥加密存储。更换 `TRICKLE_SECRET` 后，旧 TOTP 密钥将无法解密：

- 已启用 2FA 的账号用 TOTP 验证码登录时会得到 `500`，并提示改用恢复码或离线重置。恢复码只保存 SHA-256 哈希，不依赖 secret，仍然可以登录。
- 用恢复码登录后可以关闭再重新启用 2FA；也可以直接运行 `trickle -reset-2fa <username>` 离线删除旧 TOTP 密钥、恢复码和未完成 challenge，并撤销该用户全部会话，之后只需密码登录即可重新设置。
- 默认留空时，自动生成的 secret 保存在数据库的 `app_setting` 中，备份和恢复数据库会一并保留它。显式配置 `TRICKLE_SECRET` 时，请在所有实例和备份恢复流程中保持同一个值，详见[部署文档的备份与恢复](deployment.md#备份与恢复)。

### `TRICKLE_SESSION_TTL`

仪表盘登录在服务端可撤销：每个 `trickle_session` Cookie 都是签名 token，其中的 `jti` 指向 `auth_session` 表的一行；只有该行存在、未撤销且未过期时请求才被接受。这个变量控制新登录的有效期，默认 `720h`（30 天），使用 Go duration 语法（`24h`、`720h`），必须为正数且不能超过 `2160h`（90 天）。非法或超过上限的值会让 Trickle 拒绝启动。已有会话保持签发时的过期时间，修改只影响之后的新登录。

- **退出登录**（`POST /api/auth/logout`）只撤销当前浏览器对应的会话。
- **退出所有设备**（账户设置，或 `POST /api/auth/logout-all`）撤销该账号的全部会话，包括发起请求的会话。
- 修改密码或用户名会撤销所有旧会话，并为执行修改的浏览器签发一个新会话；其他浏览器会得到 `401`。

撤销状态以 `revoked_at` 保存在 SQLite 中，因此重启后仍然有效，复制出去的旧 Cookie 在原本过期前会持续失败。恢复较旧的数据库备份也会一并恢复当时的会话状态（包括备份之后才撤销的会话）。过期的行会在登录和退出登录时清理；已撤销的行保留到原本的过期时间。没有后台清理任务。从尚未支持服务端会话的旧版本升级时，已有仪表盘 Cookie 会因为缺少 `jti` 而一次性失效，重新登录即可。

### SQLite 内存调优

写连接有独立的页缓存，每个只读连接也各有一份页缓存。页缓存预算的上限为：

```text
TRICKLE_DB_CACHE_MIB + TRICKLE_DB_READ_CONNS × TRICKLE_DB_READ_CACHE_MIB
```

默认值为 `16 + 4 × 4 = 32 MiB`，取代了此前固定的 64 MiB 写连接加 4 × 8 MiB 读连接配置，以符合“几十 MB”的内存目标。SQLite 按需分配缓存页，空闲实例通常低于预算，预算代表查询运行时的上限。除此之外还要为 Go 运行时与 HTTP/服务状态预留约 15–25 MiB；启用内置 GeoIP 国家库时再增加约 8 MiB。

这三个变量只在启动时读取，可用范围见上表。小内存 VPS 可设置 `TRICKLE_DB_CACHE_MIB=4`、`TRICKLE_DB_READ_CACHE_MIB=1`、`TRICKLE_DB_READ_CONNS=1`，将上限降到 5 MiB；数据库较大或仪表盘访问较多时可以提高缓存（例如 `64`/`8`/`4`，上限 96 MiB）。

在 Linux amd64 上对一个含 20 万条事件、72 MB 的数据库执行分组查询测得：小进程打开数据库时，`4/1/1` 约占用 21 MiB RSS，默认 `16/4/4` 约 27 MiB，`64/8/4` 约 33 MiB。完整服务还会加上仪表盘、GeoIP 与 HTTP 栈的开销（空库新启动时约 43–46 MiB RSS），规划内存上限时需要一并考虑。

### `TRICKLE_ADMIN_PASSWORD`

只有 `app_user` 表为空时才会读取这个变量。第一个管理员创建后，该变量被忽略。之后需要新增管理员时：

```bash
docker compose exec trickle trickle -db /data/data.db -create-user admin2
```

或直接运行原生二进制：

```bash
./bin/trickle -db data.db -create-user admin2 -user-password 'a-strong-password'
```

省略 `-user-password` 时，命令会打印生成的随机密码。首次启动自动生成的密码，或 `-create-user` 省略 `-user-password` 时生成的密码，只会在日志中打印一次，并把账号标记为 `mustChangePassword`：首次登录时仪表盘会强制要求改密，改密完成前管理 API 返回 `403`。显式配置的 `TRICKLE_ADMIN_PASSWORD` / `-user-password` 不会设置该标记。

### `TRICKLE_METRICS_TOKEN`

`GET /metrics` 以 Prometheus 文本格式暴露指标。把该变量设为一个足够长的随机值，抓取时带上 `Authorization: Bearer <token>`：

```bash
curl -fsS -H "Authorization: Bearer $TRICKLE_METRICS_TOKEN" http://127.0.0.1:3000/metrics
```

变量为空（默认）时 `/metrics` 仍然受保护：只接受已登录管理员会话（仪表盘 Cookie），否则返回 `401`。不存在“本机免鉴权”的例外，因为经过反向代理后所有请求看起来都来自本机。token 使用常量时间比较，且不会写入日志。即使配置了 token，管理员会话仍然可以访问。抓取配置和告警示例见[部署文档](deployment.md#prometheus-指标)。

### `TRICKLE_SALT_ROTATION`

盐值参与访客/会话身份的派生：

- `month`（默认）：每个 UTC 月更换一次。
- `day`：每个 UTC 日更换一次；更注重隐私，但跨月的访客数会变得不连续。
- `none`：使用固定盐值，访客历史保持连续。

以上服务端盐始终参与派生；可选的客户端 salt（`TRICKLE_ENABLE_CLIENT_SALT`）会在此基础上叠加，见下节和[埋点](tracking.md#客户端会话盐client-salt)。

### `TRICKLE_ENABLE_CLIENT_SALT`

默认关闭（`false`）。开启后，tracker 载荷里的客户端 salt（`data-salt` 或 `data-salt-rotation` 生成的值，对应载荷字段 `salt`）会在校验后与服务端盐一起参与会话 ID 的 HMAC；关闭时该字段被完全忽略，会话 ID 与旧版本逐字节一致。

- 服务端先去掉首尾空白，只接受 ASCII 字母、数字以及 `.`、`_`、`:`、`-`，并将有效值截断到最多 64 字节。空值或包含其他字符的 salt 会整体忽略，不报错也不丢弃事件，退回只使用服务端盐的旧算法。
- 客户端 salt 与服务端 `TRICKLE_SALT_ROTATION` 轮换叠加：任一变化都会产生新会话。站点之间仍按站点 ID 隔离，缓存 token 绑定派生出的会话，因此 salt 变化后旧 token 自然失效。
- 原始 salt 不写入数据库、不写入日志，也不出现在任何 API 响应中；它只作为 HMAC 输入参与派生会话 ID。
- tracker 侧通过 `data-salt` 使用固定 salt，或通过 `data-salt-rotation` 按 UTC 小时/日/周/月自动轮换（`data-salt` 优先）。字段和示例见[埋点](tracking.md#客户端会话盐client-salt)。
- 客户端 salt 不是身份认证，不能防止伪造请求：任何人都可以直接向公开采集端点发送任意 `salt`。不要把敏感信息放进 salt。

### `TRICKLE_TRUSTED_PROXIES`

`X-Forwarded-For` 可以被客户端伪造。只有直接连接的对端地址属于这些 CIDR 时，Trickle 才会信任该请求头。默认值：

```text
127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16
```

这覆盖同机反向代理和 Docker 网桥。如果代理从公网地址连接，请只添加那个具体地址或网段。不要添加 `0.0.0.0/0`，那等于信任所有客户端伪造的头。

如果代理使用别的请求头（例如 Cloudflare 的 `CF-Connecting-IP`），设置 `TRICKLE_CLIENT_IP_HEADER`。

代理会把与它直连的地址追加到请求头里，因此 Trickle 从右向左读取转发头，取第一个不属于可信代理的地址。客户端自己塞在最前面的伪造值会被忽略，代理无论是覆盖还是追加该头都安全。`TRICKLE_TRUSTED_PROXIES` 应尽量收窄：列表中的地址在扫描请求头时同样会被跳过。

### `TRICKLE_QUERY_PARAMS` 与 `TRICKLE_QUERY_PARAM_ALLOWLIST`

这两个变量决定事件入库时 `url_query` 字段保留什么。它们只影响页面 URL 的查询串，不影响 `url_path`、页面标题、来源路径或自定义事件属性。归因标记始终从原始 URL 解析，与这里的策略无关：既有的 `utm_source`、`utm_medium`、`utm_campaign`、`utm_content`、`utm_term` 归因列，六个广告点击 ID `gclid`、`fbclid`、`msclkid`、`ttclid`、`li_fat_id`、`twclid`，以及 AI 检测输入 `googsrc`、`oppref`。数据库只保存派生结果（入口 UTM、入口点击 ID 与派生出的 `ai_provider`、`ai_channel`、`ai_detection`），不保存原始的 `googsrc` 或 `oppref` 值。`strip` 或白名单只会移除 `url_query` 中的这些参数，不会关闭 UTM、点击 ID 或 AI 归因；`redact` 永不遮蔽 `utm_*`。广告点击 ID 即使查询串被 strip 仍会写入自己的归因列，因此不要把敏感信息放进形似点击 ID 的参数值中。

- `all`（默认）：原样保存原始查询串，与引入策略前的行为一致，便于升级兼容。代价是密码重置 token、OAuth `code`、邮件跟踪参数等也会进入数据库，并出现在事件列表、详情、API 和 CSV 导出中。公网实例建议改为 `redact` 或 `strip`。
- `redact`：解析查询串，把常见敏感参数的值替换为固定占位符 `redacted`，保留键名、参数顺序和重复参数。参数名匹配不区分大小写，并忽略 `_`、`-`、`.` 的差异（例如 `access_token`、`access-token`、`accessToken` 等价），同时识别 `token[]` 这类数组后缀。覆盖的常见名称包括 `token`、`access_token`、`refresh_token`、`id_token`、`code`、`password`、`passwd`、`secret`、`key`、`api_key`、`auth`、`session`、`sessionid`、`sid`、`signature`、`sig`、`otp`、`nonce`、`jwt`、`csrf` 等，以及以 `token`、`password`、`secret`、`key`、`signature`、`sig`、`sessionid` 等结尾的名称。`utm_*` 参数永不遮蔽。
- `strip`：完全丢弃查询串，`url_query` 为空。该模式优先于白名单，设置后白名单被忽略。

`TRICKLE_QUERY_PARAM_ALLOWLIST` 是逗号分隔的参数名白名单（忽略空白、大小写不敏感、重复项去重）；未设置、为空或只含逗号时不启用。启用后只保留白名单中的参数，其余全部丢弃。与各模式的组合语义：

| `TRICKLE_QUERY_PARAMS` | 设置白名单后的行为 |
|---|---|
| `all` | 仅保留白名单参数，值原样保存；显式列入的敏感参数也不会被遮蔽。 |
| `redact` | 先按白名单过滤，再对保留下来的敏感参数值做遮蔽；白名单不会解除遮蔽。 |
| `strip` | 仍然丢弃整个查询串，白名单被忽略。 |

`redact` 和启用白名单时会重新解析查询串：按 `&` 分隔，非法百分号转义按字面处理而不是让采集失败，空段忽略，重复键按原顺序保留，输出按规范 URL 编码并以原始参数顺序重建。`all` 且未设置白名单时原样返回，包括不合法的转义。

示例：

```yaml
environment:
  TRICKLE_QUERY_PARAMS: redact
  # 只保留分析所需参数；上面的 redact 会继续遮蔽白名单中的敏感名称
  TRICKLE_QUERY_PARAM_ALLOWLIST: utm_source,utm_medium,utm_campaign,page,ref
```

策略在事件入库前生效，只影响之后采集的事件；已有历史数据、导出和备份不会回填或清理。如需处理历史数据，请在停写后手动清理 `event.url_query` 或重建数据库。升级到包含 AI 归因与广告点击 ID 的迁移时会为历史访问补算一次派生标记，但只使用数据库中仍然保留的 referrer、UTM、点击 ID 列与 `url_query`；此前已被 `strip`/遮蔽掉或从未保存的值不会被恢复，也不会伪造标记。详见[埋点](tracking.md)。

### `TRICKLE_GEOIP_DB` 与 `TRICKLE_GEOIP_EMBEDDED`

Trickle 把一份国家级数据库编译进二进制，因此无需挂载任何文件就有国家数据。数据库为 DB-IP Lite（CC BY 4.0），只提供国家：地区与城市字段保持为空。

把 `TRICKLE_GEOIP_DB` 指向 MaxMind 格式的城市库（DB-IP Lite City 或 GeoLite2 City），即可同时填充地区与城市。数据库以只读方式打开；容器中挂载并设置路径：

```yaml
volumes:
  - ./geoip:/geoip:ro
environment:
  TRICKLE_GEOIP_DB: /geoip/GeoLite2-City.mmdb
```

配置的文件无法打开时，Trickle 会记录警告并回退到内置数据库，而不是启动失败。

设置 `TRICKLE_GEOIP_EMBEDDED=false` 可移除内置库。此时国家归属只来自 `TRICKLE_GEOIP_DB`，未配置就为空。内置库会让二进制增大约 4 MiB，运行时占用约 8 MiB 常驻内存。

DB-IP 每月发布新库，需要更新内置副本时：

```bash
node scripts/fetch-geoip.mjs   # 当月，或 --month 2026-11
make build                     # 重新编译，让 //go:embed 生效
```

### 设置页：本地城市库

顶栏 → **系统设置** → **本地城市库** 可以一键下载 DB-IP Lite City（约 60 MB，无需 token）并自动挂载，也可以上传已有的 `.mmdb` / `.mmdb.gz` 文件，适用于服务器无法访问外网的部署。挂载是热生效的：之后采集的会话立即带上省市，重启后仍然有效；已有历史数据不会回填。

- 设置页右侧目录把「IP 归属地 / 本地城市库 / 测试查询」拆成三个子页面，地址分别是 `#/settings/provider`、`#/settings/local`、`#/settings/test`，可以直接收藏或分享。
- 打开页面时会后台探测最新发布版本（结果缓存 15 分钟）；本地已是最新月份时按钮变成「已是最新版本」，不会重复下载整包，只保留一个「重新下载」用于修复。
- 下载中断（网络断开、进程退出）不会从零开始：下一次点「继续下载」会用 HTTP Range 从已下载的位置续传，界面同时显示已落盘的字节数。
- 文件保存在 `TRICKLE_GEOIP_DIR`（默认 `<data.db 所在目录>/geoip/`），文件名固定为 `dbip-city-lite.mmdb`，下载过程先写 `.part`（同名 `.part.json` 记录版本与 ETag）再原子替换。
- 启动优先级：`TRICKLE_GEOIP_DB` > 设置页托管库 > 内置国家库。设置页只能移除托管库；`TRICKLE_GEOIP_DB` 指定的文件仍需改环境变量。
- 下载源默认 `https://download.db-ip.com/free/dbip-city-lite-{month}.mmdb.gz`，在「高级：指定版本与下载源」里可以改成镜像地址；模板必须包含 `{month}`。
- 离线挂载支持点击或直接把文件拖到虚线区域，选择后显示文件名与大小，上传时显示进度条并可取消。
- 下载进度、文件大小、数据库构建时间、当前/最新版本都在同一区块展示；移除后回退到内置国家库。

容器部署时请把这个目录挂成持久卷，否则重建容器后需要重新下载：

```yaml
volumes:
  - ./data:/data          # data.db 与 geoip/ 都在这里
environment:
  TRICKLE_DB: /data/data.db
  # TRICKLE_GEOIP_DIR: /data/geoip
```

DB-IP Lite 采用 CC BY 4.0 许可，署名记录在随容器和发布包分发的 `NOTICE.md` 中；转发该数据时请遵守同样的署名要求。

### 设置页：在线 IP 归属地

仪表盘顶栏 → **系统设置** 可以配置实例级的 IP 归属地来源，不需要环境变量。保存后立即生效，适用于所有站点：

- **本地数据库**：默认选项。内置 DB-IP 国家库；`TRICKLE_GEOIP_DB` 指向城市库时优先使用本地省市，不会发起外部请求。
- **IPinfo**：需要支持城市级查询的 token。免费 Lite 套餐只返回国家；token 保存在 `data.db` 的 `app_setting` 表中（未加密），通过 HTTPS 调用；接口只返回 `••••` 掩码，不会回显明文。数据库备份会包含该 token，请把数据目录和备份当作凭据保护（服务端创建数据库时权限为 `0600`）。
- **ip-api.com**：免费、不需要 token，返回中文省市；免费额度约 45 次/分钟。服务端通过明文 HTTP 调用，因此必须在设置页显式勾选确认（API 中为 `allowInsecure: true`）才能启用。未确认时不会发送 HTTP 请求，而是回退到本地库；升级前已保存但没有确认标记的 `ipapi` 配置会在启动时记录 warning 并暂停使用。超出额度或请求失败时自动回退到本地库。

在线查询默认关闭。启用后，访客 IP 会发送给对应服务商，请先确认隐私要求。查询结果按 IP 缓存在内存中 24 小时（失败缓存 10 分钟），单次请求超时 1.2 秒；只有公网 IP 会外发。设置页的“测试查询”可以验证 token、额度与省市返回，并显示实际数据来源。

本地库已经返回省份和城市时不会调用在线服务。设置损坏、provider 不受支持或 IPinfo 缺少 token 时，启动或保存会回退到本地库并记录 warning。配置只影响之后采集的会话，已有历史数据不会回填。

威胁模型说明：服务商 token 是保存在 SQLite 文件中的机密，没有用外部密钥单独加密。任何拿到 `data.db` 或备份的人都能读取 IPinfo token；日志只输出掩码提示和错误，但请像保护凭据一样保护备份和数据卷。需要更强隔离时，请使用独占主机/卷，或给 token 最小权限，并在备份泄露时及时轮换或撤销。

### GeoIP 城市库自动更新

自动月度更新默认关闭（`TRICKLE_GEOIP_AUTO_UPDATE=false`）。开启后，服务启动时会检查发布站，之后每隔 `TRICKLE_GEOIP_UPDATE_INTERVAL` 检查一次；只有最新发布月份与已安装元数据不同时才启动与设置页相同的可续传下载，若当月尚未发布则回退到上一个已发布月份。手动与自动下载共享同一套校验路径：`.part` 文件先按 MaxMind 数据库校验，再原子重命名提升并热切换到在线解析器。任何失败（网络、数据库无效、校验和不匹配）都会保留当前已挂载的数据库，并把错误记录在任务状态中。

`TRICKLE_GEOIP_SHA256` 固定的是**从 URL 下载到的归档文件**（例如 `.mmdb.gz`）的 SHA-256；校验在下载完成之后、解压/结构校验之前进行，不匹配会删除半成品文件。由于哈希每月都会变化，需要在新版本发布时更新该值，或留空并依赖 HTTPS 与 MMDB 结构校验。设置页上传的文件不受该固定值约束。中断的下载会保留 `.part` 文件，同一版本再次下载时使用 Range 续传。

### `TRICKLE_QUEUE_SIZE`、`TRICKLE_BATCH_SIZE`、`TRICKLE_FLUSH_INTERVAL`

采集处理器把事件放入有界 channel。队列满时 HTTP 处理器会等待，而不是丢弃事件，从而对 tracker 形成反压。写入协程最多取 `TRICKLE_BATCH_SIZE` 条，或最多等待 `TRICKLE_FLUSH_INTERVAL` 后提交一个事务。

默认值（8192 / 512 / 250ms）适合个人站点。突发流量较大时可以增大队列，但需保持 `BATCH_SIZE <= QUEUE_SIZE`。

### `TRICKLE_INGEST_RATE_PER_MIN`、`TRICKLE_INGEST_BURST`、`TRICKLE_MAX_INFLIGHT`

采集端点按设计是公开的，因此按客户端 IP 限流并限制并发。超出预算返回 `429` 和 `Retry-After`；超过在途上限返回 `503`。批量请求除自身一个令牌外，每 25 个事件再计一个令牌，避免用单个大批量绕过预算。

默认值（120/分钟、突发 60、并发 512）对正常浏览没有影响，包括同一个 NAT 后的多个访客。站点流量很大或出口 IP 被大量共享时可以调高预算；只有反向代理已经限流时才建议把速率设为 `0`。

## 命令行参数

| 参数 | 说明 |
|---|---|
| `-db <path>` | 覆盖 `TRICKLE_DB`。 |
| `-addr <addr>` | 覆盖 `TRICKLE_ADDR`。 |
| `-version` | 打印构建版本并退出。 |
| `-check` | 只读自检配置、数据库、数据库结构、内嵌仪表盘和 GeoIP 后退出。 |
| `-create-website <name>` | 创建站点，打印 `website_id=<uuid>` 后退出。 |
| `-create-user <name>` | 创建管理员用户后退出。 |
| `-user-password <password>` | `-create-user` 的密码；省略时随机生成。 |
| `-backup <path>` | 将数据库一致快照写入 `<path>` 后退出；目标不能已存在。 |
| `-list-websites` | 列出在线与回收站站点，含 ID、域名、事件/会话计数与状态；支持 `-json`。 |
| `-reset-password <user>` | 重置用户密码（省略 `-user-password` 时随机生成）并撤销其会话后退出；支持 `-json`。 |
| `-reset-2fa <user>` | 关闭该用户的全部双因素认证（删除 TOTP 密钥、恢复码与待验证 challenge）并撤销其全部会话后退出；支持 `-json`。 |
| `-purge-website <id>` | 彻底删除回收站站点及其数据（需要 `-yes`）；支持 `-json`。 |
| `-cleanup` | 按 `TRICKLE_RETENTION_DAYS` 执行一次保留期清理后退出；支持 `-json`。 |
| `-import <path>` | 导入 Umami 或 Plausible 的事件级导出文件后退出；支持 `-json`。详见[从 Umami/Plausible 迁移](migrate-from-umami.md)。 |
| `-import-format <format>` | 导入格式：`auto`（默认）、`umami` 或 `plausible`。 |
| `-import-website <id>` | 将所有记录强制导入一个已存在的 Trickle 站点。 |
| `-import-dry-run` | 只预览导入（计数、重复与警告），不写入任何数据。 |
| `-import-restart` | 忽略已保存的导入检查点并从文件开头扫描；去重仍会阻止重复事件。 |
| `-verify <path>` | 以只读方式校验已有数据库文件的完整性与 schema；支持 `-json`。 |
| `-yes` | 确认 `-purge-website` 等破坏性运维命令。 |
| `-json` | 为 `-list-websites`、`-reset-password`、`-reset-2fa`、`-purge-website`、`-cleanup`、`-import`、`-verify` 输出 JSON。 |
| `-migrate-down` | 回滚**全部**迁移后退出。破坏性操作。 |

示例：

```bash
# 首次启动前先建站点
docker compose run --rm trickle -db /data/data.db -create-website "My Blog"

# 查看运行中的版本
docker compose exec trickle trickle -version

# 原生二进制，指定数据库和监听地址
./bin/trickle -db /var/lib/trickle/data.db -addr 127.0.0.1:3000

# 服务运行中在线备份（也可用于升级前）
docker compose exec trickle trickle -backup "/data/backups/data-$(date +%F-%H%M%S).db"

# 启动前或恢复后做只读自检
./bin/trickle -db /var/lib/trickle/data.db -check

# 针对运行中数据库的运维命令（会刻意跳过实例锁）
./bin/trickle -db /var/lib/trickle/data.db -list-websites
./bin/trickle -db /var/lib/trickle/data.db -list-websites -json
./bin/trickle -db /var/lib/trickle/data.db -reset-password admin
./bin/trickle -db /var/lib/trickle/data.db -reset-2fa admin
./bin/trickle -db /var/lib/trickle/data.db -purge-website <id> -yes
TRICKLE_RETENTION_DAYS=90 ./bin/trickle -db /var/lib/trickle/data.db -cleanup -json
./bin/trickle -verify /var/backups/trickle/data-latest.db
./bin/trickle -db /var/lib/trickle/data.db -import umami-export.json -import-dry-run
```

历史数据可离线从 Umami 或 Plausible 事件导出导入；导出格式、字段映射、dry-run、去重与续传细节见[从 Umami/Plausible 迁移](migrate-from-umami.md)。

```bash
# （续）确认 dry-run 结果无误后正式导入。
./bin/trickle -db /var/lib/trickle/data.db -import umami-export.json
```

动作参数 `-backup`、`-create-website`、`-create-user`、`-list-websites`、`-reset-password`、`-reset-2fa`、`-purge-website`、`-cleanup`、`-import`、`-verify`、`-migrate-down` 与 `-check` 互斥：每个参数只执行一个动作并退出。`-backup` 打开数据库时不会执行迁移，因此可安全用于运行中的实例，并保持与运行进程当前一致的表结构。备份目标必须不存在；目标已存在时命令会以非零状态退出，不会覆盖。成功时打印 `backup written: <path> (<bytes>)`。

`-migrate-down` 会删除表结构。执行前务必先备份，且没有自动回滚。

`-reset-password` 会撤销该用户的所有现有仪表盘会话。随机生成的密码只打印一次，并把 `mustChangePassword` 设为 true，下次登录必须改密。

`-reset-2fa` 是丢失验证器或更换 `TRICKLE_SECRET` 后的离线解锁方式：删除目标用户的 TOTP 密钥、全部恢复码和未使用的登录 challenge，并撤销该用户全部仪表盘会话；之后用户只需密码即可登录并重新设置 2FA。用户不存在时以非零状态退出。输出文本为 `user_id=...`、`username=...`、`two_factor_reset=true`，带 `-json` 时为 `{"userId":...,"username":...,"twoFactorReset":true}`。该命令会跳过实例锁，可在服务运行时对数据库执行。

`-purge-website` 只接受回收站中的站点，未带 `-yes` 会拒绝执行；删除后执行 `VACUUM` 释放磁盘空间。`-cleanup` 是一次性保留期清理（正常服务自带后台调度）。`-verify` 不会以读写方式打开数据库，文件缺失、损坏或没有 Trickle schema 时以非零状态退出。

`-check` 每项检查输出一行，以 `OK`、`WARN`、`FAIL`、`SKIP` 或 `INFO` 开头；存在关键失败时以非零状态退出。数据库以只读方式打开，不会创建、迁移或修改数据库。数据库文件不存在只记为警告（首次启动会创建并迁移）；未内嵌仪表盘和可选的 GeoIP 数据库不可用也是警告。配置非法、`TRICKLE_SECRET` 过短、数据库不可读或损坏、以及数据库 schema 比当前二进制更新属于失败。

## HTTP 行为

- `TRICKLE_ADDR=:3000` 监听所有网卡；如果只允许同机反向代理访问，使用 `127.0.0.1:3000`。
- 服务端读请求头超时 5 秒、空闲超时 60 秒。读/写超时按路由设置：普通 JSON API 保持 15 秒读 / 20 秒写；GeoIP 上传端点读写预算放宽到 30 分钟；CSV 导出的写预算为 30 分钟，避免长下载被截断。
- 文本响应（HTML、JS、CSS、JSON、CSV 导出、SVG）在请求带 `Accept-Encoding: gzip` 时使用 gzip 压缩，并返回 `Vary: Accept-Encoding`。图片、字体等已压缩二进制保持原样；`gzip;q=0` 表示不压缩。`/script.js` 会预压缩 tracker，并按编码区分 ETag，因此 `If-None-Match` 对匹配变体仍返回 `304 Not Modified`；`HEAD` 响应不带响应体，`304` 响应既不带响应体也不带 `Content-Encoding`。
- 收到 `SIGINT`/`SIGTERM` 后停止接收请求、排空写入队列、checkpoint WAL 后退出。HTTP 停机单独使用 10 秒预算，写入队列排空另有 30 秒预算。Compose 预留了 30 秒。
- `/healthz` 是最小存活（liveness）端点：只要进程还能响应 HTTP 就返回 `200 {"ok":true}`，不做依赖检查，因此数据库短暂故障不会触发重启循环。`/readyz` 是就绪（readiness）端点：检查 SQLite ping、schema/迁移版本、写入队列深度和最近写入失败；任一失败返回 `503`，响应中不会包含文件路径、配置值或原始错误。容器健康检查使用 `/readyz`，存活探针应使用 `/healthz`。
- `GET /metrics` 提供 Prometheus 文本格式指标（见 [API](api.md#45-metrics) 与 [部署文档](deployment.md#prometheus-指标)），由 `TRICKLE_METRICS_TOKEN` 或管理员会话保护。

## 数据生命周期

- 启动时自动执行数据库迁移。对已存在且有待执行迁移的数据库，Trickle 会先在数据库同目录写入快照：`<数据库名>.pre-migrate-<当前 schema 版本>-<YYYYMMDD-HHMMSS>.bak`（时间为 UTC）。默认只保留最新的 `TRICKLE_MIGRATE_BACKUP_KEEP` 份（默认 3），更旧的同数据库快照会被删除。新建空库和无待执行迁移的数据库不会生成快照。如果快照无法写入（目录只读、磁盘已满，或目标路径不是普通文件），启动会以明确的 `pre-migration backup ... failed (upgrade aborted)` 错误中止，表结构保持不变；排除原因后重启即可。设置 `TRICKLE_MIGRATE_BACKUP=false` 可关闭自动快照。
- 在线备份使用 `trickle -backup <path>`：服务继续写入时通过 `VACUUM INTO` 生成一致快照，不执行迁移。备份是独立的 SQLite 文件，数据保留任务不会修改它；恢复较早的备份会让之后被清理的行重新出现。备份文件权限为 `0600`。
- SQLite 中的时间戳统一为 UTC Unix 秒；仪表盘按站点配置的 IANA 时区展示。“今日”“本月”等预设、自定义日期选择器、图表分桶与导出范围文案都按站点时区计算，不受浏览器时区影响。例外是 `share_link.expires_at`，为匹配分享 API 契约而以 Unix 毫秒保存。
- 删除站点是软删除：它会立即从仪表盘和 API 消失，但数据库中的行仍然保留。软删除站点本身不会自动删除；它的事件和会话与其他数据一样按保留策略过期。
- 自动数据保留默认关闭。设置 `TRICKLE_RETENTION_DAYS=N` 后，清理任务删除超过 N 天的事件（`created_at < now - N*24h`），再删除超过同一截止时间且不再被任何事件引用的会话。删除按小批次执行（默认每批 2000 行），批次之间短暂停顿，让写入队列在唯一的写连接上仍能获得执行机会。任务在启动后很快运行一次，之后每 `TRICKLE_RETENTION_INTERVAL`（默认 `1h`）运行一次。状态查询与暂停/恢复位于 **系统设置 → 数据保留与存储** 和 API；暂停标志保存在 `app_setting` 中，重启后仍然有效。暂停时不会开始新的清理，进行中的清理会在当前批次后停止。清理不会修改站点记录或备份文件。
- 浏览器错误保留期独立运行（仅当 `TRICKLE_ERRORS_ENABLED=true` 且 `TRICKLE_ERROR_RETENTION_DAYS>0`）：删除超过保留期的 `error_event` 后，会一并删除已无任何事件引用的 `error_issue` 状态行；仍保留事件的 fingerprint 保持原状态。关闭错误监控不会删除已有数据。
- 磁盘回收：SQLite 删除行后不会自动把空闲页还给操作系统。当自启动或上次 `VACUUM` 以来的累计删除行数达到 `TRICKLE_RETENTION_VACUUM_THRESHOLD`（默认 `50000`）时，本次清理结束时会执行 `VACUUM` 并做截断 WAL 的 checkpoint，从而缩小数据库文件。`VACUUM` 期间会占用唯一的写连接（采集写入会等待，很大的数据库可能耗时数秒），因此刻意采用阈值触发，而不是每次清理都执行。将阈值设为 `0` 可关闭自动 `VACUUM`，需要时自己在维护窗口执行。`VACUUM` 不会影响备份文件。
- 当前版本没有内置的定时备份调度。请用 cron 或 systemd timer 定期调用 `trickle -backup <path>` 并使用带时间戳的新目标，然后把备份复制到其他机器。参见[部署文档](deployment.md#备份与恢复)。
- 仪表盘会话保存在 `auth_session` 表。过期的行会在下一次登录或退出登录时删除；已撤销的行保留到原本的过期时间。没有后台清理任务。
- WAL 模式要求本地磁盘。不要把数据库放在 NFS、SMB 或无法提供共享内存语义的网络块设备上。
- 每个数据库只能运行一个 Trickle 进程，不支持多个写入者。

## 只读分享链接

分享链接（管理端点 `/api/websites/{id}/shares`，公开端点 `/api/public/share/{token}`）是单个站点聚合统计的只读投影。

- **范围与数据边界。** 公开端点只返回聚合指标、时间序列桶和分组维度值，不返回事件或会话明细、自定义事件属性、访客/会话标识、IP 线索或 CSV 导出；公开前缀下不存在管理端明细端点。保存的筛选条件在创建时校验并在每次查询时由服务端强制应用，调用方无法自行传入筛选条件扩大范围。密码 grant 绑定单个分享，有效期 1 小时。
- **密钥。** 令牌为 `trickle_sh_` + 32 字节随机数，数据库只保存其 SHA-256 哈希；完整链接仅在创建/轮换时返回一次，之后无法再次获取。密码哈希采用与管理账号相同的 PBKDF2-SHA256 方案。轮换会替换令牌哈希，旧链接立即失效；列表只展示令牌前缀。
- **撤销与过期。** 撤销和过期在每次公开请求时检查且不缓存公开响应，因此立即生效（`410`）。已撤销和已过期的行会保留在分享列表中供审计，直到站点被物理删除（外键级联删除）。当前没有自动清理旧分享行的后台任务。成功访问会更新 `last_used_at`，每个链接每分钟最多写入一次。
- **传输。** 公开分享请求不依赖管理端 Cookie；链接本身携带 bearer 令牌，请通过 HTTPS 提供服务，并避免在反向代理日志中记录完整 URL。TLS 终止代理后请设置 `TRICKLE_COOKIE_SECURE=true` 并转发 `X-Forwarded-Proto`，使生成的分享 URL 使用 `https`。

## 日志

日志输出到 stderr。`TRICKLE_LOG_LEVEL` 默认 `info`，刻意保持安静，只输出需要关注的内容。`TRICKLE_LOG_FORMAT` 选择输出格式：`text`（默认，结构化 `key=value`）或 `json`（每行一个 JSON 对象，便于 Loki、Fluent Bit 或 Docker json-file 驱动采集）：

- 启动与关闭、首次启动生成的密码，以及所有 warning / error；
- 失败的请求（`4xx`/`5xx`）或耗时超过 1 秒的请求，包含方法、路径、状态码、耗时、解析后的客户端 IP 和 `request_id`；
- 采集请求的 hostname 没有匹配任何站点域名时，输出一次 `unconfigured website domain` warning，包含 host、页面路径（不含查询参数）和客户端 IP；同一 host 30 秒内只记录一次；
- 成功请求只在 `debug` 级别输出。

每个响应都会带 `X-Request-ID`。格式合法的入站值（`A-Z`、`a-z`、`0-9`、`-`、`_`、`.`、`:`，最多 128 个字符）会被复用，让同一个 ID 贯穿反向代理与 Trickle；否则生成随机的 128 位十六进制 ID。日志行使用同值字段 `request_id`，JSON 错误响应在原有 `error.code` / `error.message` 结构之外增加顶层 `requestId` 字段。

设置 `TRICKLE_LOG_FORMAT=json` 后，同类记录每行是一个 JSON 对象：

```json
{"time":"2026-12-23T12:00:00Z","level":"WARN","msg":"http","method":"GET","path":"/api/websites","status":401,"duration_ms":1,"ip":"203.0.113.9","request_id":"4f9c2a7b0d1e4f6a8b3c5d7e9f0a1b2c","peer":"172.18.0.1"}
```

```bash
docker compose logs -f trickle
```

排查采集或数据库问题时可以临时设置 `TRICKLE_LOG_LEVEL=debug`，此时会额外输出每个请求一行。调试日志可能包含请求元数据，公共实例不要长期开启。
