# HTTP API

**简体中文** · [English](../en/api.md)

同一个二进制同时提供仪表盘、管理 API 和采集端点。本文是管理 API 与 Umami 兼容采集 API 的公开契约。

- 所有 JSON 端点都在 `/api` 下。
- `/api/send`、`/api/batch` 是公开端点，不需要登录。
- 请求参数 `startAt` / `endAt` 是 Unix **毫秒**；响应中的范围和时间桶也是毫秒，但事件的 `createdAt` 与 tracker/数据库一致，是 Unix **秒**。
- 时间范围语义是 `[startAt, endAt)`。
- 错误格式：`{"error":{"code":"400","message":"..."},"requestId":"..."}`，HTTP 状态码同时表达类别。`requestId` 是新增字段，与响应头 `X-Request-ID` 一致。
- 每个响应都带 `X-Request-ID`。格式合法的入站值会被复用，让关联 ID 能跨反向代理传递；否则生成随机的 128 位十六进制 ID。
- 所有 `/api` 下的写请求（包括登录、双因素验证和登出）都必须带 `X-Trickle-Client: dashboard`；如果带 `Origin`，其 host 必须与请求 host 一致。只有 `/api/send` 和 `/api/batch` 例外。
- 仪表盘使用 HttpOnly Cookie `trickle_session`（`SameSite=Lax`；有效期由 `TRICKLE_SESSION_TTL` 控制，默认 30 天、最长 90 天）鉴权。签名 token 内带随机 `jti`，指向 `auth_session` 表的一行；只有该行存在、未撤销且未过期时请求才算已登录。退出登录、退出所有设备、修改密码或用户名、启用或关闭双因素认证、重新生成恢复码都会撤销对应会话（后三者会为当前浏览器重发 Cookie），撤销状态持久化在 SQLite 中，重启后仍然有效。同源浏览器请求会自动携带该 Cookie。
- 过期的 `auth_session` 行会在登录和退出登录时顺带清理；已撤销的行保留到其原本的过期时间，这样重启后仍能看到撤销状态。
- 只读 API 令牌（`trickle_ro_...`）用于只读统计端点与徽章端点：既可通过 `Authorization: Bearer` 传给 API，也可在 README 徽章中放在 `token` 查询参数里。令牌在 `/api/tokens` 下用管理员会话 Cookie 管理，服务端只保存 SHA-256 哈希，可以限定单个站点、设置过期时间或撤销。详见第 5 节。

## 1. 鉴权

| 方法 | 路径 | 鉴权 | 说明 |
|---|---|---|---|
| GET | `/api/auth/status` | 否 | 当前登录状态 + 是否已有账号 |
| POST | `/api/auth/login` | 否 | 密码登录；未启用 2FA 时返回 `204` 并设置 Cookie，已启用时返回 `200` 和一次性 challenge |
| POST | `/api/auth/login/2fa` | 否 | 用 challenge + TOTP 验证码或恢复码完成双因素登录；成功返回 `204` 并设置 Cookie |
| POST | `/api/auth/logout` | 否 | 撤销当前会话并清除 Cookie，总是返回 `204` |
| POST | `/api/auth/logout-all` | 是 | 撤销当前用户的全部会话并清除 Cookie |
| GET | `/api/auth/me` | 是 | 当前用户 |
| PATCH | `/api/auth/me` | 是 | 修改当前用户名 |
| POST | `/api/auth/password` | 是 | 修改当前密码 |
| GET | `/api/auth/2fa` | 是 | 当前账号的双因素认证状态 |
| POST | `/api/auth/2fa/setup` | 是 | 开始设置 TOTP，返回待确认密钥与二维码 |
| POST | `/api/auth/2fa/enable` | 是 | 校验待确认 TOTP 并启用，一次性返回 10 个恢复码 |
| POST | `/api/auth/2fa/disable` | 是 | 关闭双因素认证（需当前密码或有效验证码） |
| POST | `/api/auth/2fa/recovery-codes` | 是 | 重新生成恢复码（需当前密码或有效验证码） |

### `GET /api/auth/status`

```json
{
  "authenticated": true,
  "hasUsers": true,
  "user": {
    "id": "...",
    "username": "admin",
    "role": "admin",
    "mustChangePassword": false,
    "createdAt": 1736500000,
    "updatedAt": 1736500000
  }
}
```

未登录时 `authenticated=false`，且没有 `user` 字段。`hasUsers=false` 只会出现在首次启动尚未创建管理员时；正常启动会立即创建。

`mustChangePassword` 在使用日志中打印的随机首次启动密码创建账号时为 `true`。该标记为 `true` 时，除 `GET /api/auth/me`、`POST /api/auth/logout`、`POST /api/auth/logout-all` 和 `POST /api/auth/password` 外，所有需要鉴权的管理/只读端点都返回 `403`，错误码为 `password_change_required`（双因素认证管理端点同样被禁止）。成功改密后会清除该标记；显式配置的密码和已有账号默认为 `false`。

### `POST /api/auth/login`

```http
POST /api/auth/login
Content-Type: application/json
X-Trickle-Client: dashboard

{"username":"admin","password":"..."}
```

- 未启用双因素认证：`204 No Content`，并返回 `Set-Cookie: trickle_session=...; Path=/; HttpOnly; SameSite=Lax`。
- 已启用双因素认证：`200 OK`，响应体为 `{"twoFactorRequired":true,"challenge":"..."}`，且不下发会话 Cookie。`challenge` 5 分钟内有效、成功验证一次即失效；需要再调用 `POST /api/auth/login/2fa` 提交 TOTP 验证码或恢复码换取会话。同一账号再次完成密码登录会清除尚未使用的旧 challenge。
- `401` 用户名或密码错误，响应不区分具体是哪个错。
- `429` 失败次数过多：默认同一 IP 15 分钟内失败 5 次后锁定 15 分钟；此外全部 IP 的失败登录在 5 分钟窗口内合计达到 50 次时会全局锁定 5 分钟。响应带 `Retry-After` 秒数。双因素验证失败也计入同一登录限流。
- `400` body 非法，或用户名/密码为空。
- `403` 缺少客户端头，或 `Origin` 与请求 host 不匹配。

```bash
curl -i -c cookies.txt http://127.0.0.1:3000/api/auth/login \
  -H 'Content-Type: application/json' \
  -H 'X-Trickle-Client: dashboard' \
  -d '{"username":"admin","password":"change-me"}'
```

### `POST /api/auth/login/2fa`

无需会话，但和所有写请求一样需要 `X-Trickle-Client: dashboard`（受 CSRF 保护）。

```http
POST /api/auth/login/2fa
Content-Type: application/json
X-Trickle-Client: dashboard

{"challenge":"...","code":"123456"}
```

- `challenge` 是密码登录返回的一次性 challenge；`code` 为 6 位 TOTP 验证码或一次性恢复码。两者缺一返回 `400`。
- TOTP 遵循 RFC 6238（HMAC-SHA1、6 位、30 秒步长），接受当前步及前后各 1 步。同一 TOTP 步长只能成功使用一次（包括启用 2FA 时确认的那一步），服务端会原子推进最后使用的步长以防止重放。
- 成功返回 `204 No Content`，设置 `trickle_session` Cookie；challenge 成功使用一次即失效。
- `401`：`invalid verification code`（验证码或恢复码错误）或 `invalid or expired login challenge`（challenge 不存在、已过期或已使用）。失败会计入登录限流。
- `429` 并带 `Retry-After`：`too many failed login attempts`（登录限流，见上文）或 `too many failed verification attempts`（该账号 15 分钟内失败 5 次）。后者是按账号独立的 TOTP 限流，独立于 IP/全局登录限流，验证成功后清零；它自身也有 5 分钟 50 次失败的全局上限。
- `500`：TOTP 密钥因 `TRICKLE_SECRET` 变更而无法解密时返回 `two-factor authentication is unavailable; use a recovery code or reset it offline`。此时一次性恢复码仍然可以登录，或使用 `trickle -reset-2fa <username>` 离线关闭双因素认证。

### `POST /api/auth/logout`

- 撤销 `trickle_session` Cookie 对应的服务端会话，并清除 Cookie。
- 总是返回 `204`：没有 Cookie、Cookie 无效或已过期时不会撤销任何会话，只清除 Cookie。
- 和所有写请求一样需要 `X-Trickle-Client: dashboard`。
- 退出前复制的旧 Cookie 访问任何受保护端点都会得到 `401`。撤销状态持久化在 SQLite 中，重启后仍然生效。

### `POST /api/auth/logout-all`

```http
POST /api/auth/logout-all
X-Trickle-Client: dashboard
```

- 需要已登录。
- 撤销当前账号的全部有效会话（包括发起本次请求的会话），并清除当前 Cookie。
- 成功返回 `204`。当前浏览器和其他浏览器上的旧 Cookie 都会得到 `401`。
- 未登录返回 `401`。
- 怀疑密码或 Cookie 泄露时使用：所有其他浏览器都必须重新登录；撤销状态重启后仍然有效。

### `GET /api/auth/me`

返回 `User` 对象，密码哈希永不返回。未登录返回 `401`。

### `PATCH /api/auth/me`

```http
PATCH /api/auth/me
Content-Type: application/json
X-Trickle-Client: dashboard

{"username":"new-name"}
```

- `200`，返回更新后的 `User`。会话 token 内含用户名，因此该账号的所有旧会话都会被撤销；响应会为当前浏览器重新下发 `trickle_session`，并创建新的 `auth_session` 行。其他会话的 Cookie 访问受保护端点会得到 `401`，且撤销状态重启后仍然有效。
- `400` 用户名为空或超过 255 字节。
- `409` 用户名已被其他账号占用。

### `POST /api/auth/password`

```http
POST /api/auth/password
Content-Type: application/json
X-Trickle-Client: dashboard

{"currentPassword":"old","newPassword":"new"}
```

- `204`，同时撤销该用户的全部旧会话，并为当前浏览器下发新 Cookie、创建新的 `auth_session` 行。旧 Cookie 访问受保护端点会得到 `401`，重启后仍然无效。
- 改密成功后会清除 `mustChangePassword`。
- `400` 新密码短于 8 位。
- `401` 当前密码错误。

### 双因素认证管理

双因素认证使用 TOTP（RFC 6238）和 10 个一次性恢复码。以下端点均需要管理员会话和 `X-Trickle-Client: dashboard`；`mustChangePassword` 为 `true` 时会被拒绝并返回 `403 password_change_required`。

通用约定：

- TOTP 密钥使用由 `TRICKLE_SECRET` 经 HMAC-SHA256 域分离派生的 AES-256-GCM 密钥加密存储，使用随机 nonce，密文编码为无填充标准 Base64 的 `nonce||ciphertext||tag`；密钥从不明文保存，也不会在接口中返回（`setup` 返回的明文密钥仅用于本次绑定）。
- 恢复码共 10 个、一次性，服务端只保存 SHA-256 哈希，仅在启用或重新生成时一次性返回。输入时归一化忽略大小写、空格和连字符。
- 设置流程分两步：`setup` 生成待确认密钥，`enable` 用该密钥的 TOTP 验证码确认后才会启用。待确认期间不会要求双因素登录；重复调用 `setup` 会替换未确认的密钥，旧密钥生成的验证码随即失效。
- 启用、关闭或重新生成恢复码成功后，会撤销该账号的所有其他会话，并通过响应 `Set-Cookie` 为当前浏览器重新下发 `trickle_session`。
- `setup` 的当前密码校验与 `enable`、`disable`、`recovery-codes` 的凭据校验共用按账号的限流：15 分钟内失败 5 次后返回 `429` 和 `Retry-After`（`too many failed verification attempts`）。成功验证后该账号的计数清零。该限流器与登录限流器实现相同，另带全局上限：5 分钟内 50 次失败会全局锁定验证 5 分钟。

#### `GET /api/auth/2fa`

返回当前账号状态：

```json
{"enabled":false,"pending":false,"recoveryCodesRemaining":0}
```

- `pending` 表示已调用 `setup` 但尚未 `enable`。
- `recoveryCodesRemaining` 只在已启用时统计剩余未使用恢复码数量。

#### `POST /api/auth/2fa/setup`

```http
POST /api/auth/2fa/setup
Content-Type: application/json
X-Trickle-Client: dashboard

{"currentPassword":"..."}
```

- `200`，返回 `{"secret","otpauthUri","qrCode"}`：`secret` 是用于手动输入的 Base32 TOTP 密钥，`otpauthUri` 可用于生成二维码，`qrCode` 是 `data:image/svg+xml;base64,...` 形式的二维码数据 URL。三者都只用于本次设置。
- 已启用双因素认证时返回 `409`；重复调用会生成新密钥并覆盖尚未确认的待确认密钥。
- `400` 缺少 `currentPassword`；`401` 当前密码错误；密码校验失败计入上述按账号限流，超限返回 `429`。

#### `POST /api/auth/2fa/enable`

```http
POST /api/auth/2fa/enable
Content-Type: application/json
X-Trickle-Client: dashboard

{"code":"123456"}
```

- 只接受待确认密钥生成的 6 位 TOTP 验证码。成功返回 `200 {"recoveryCodes":[...]}`，包含 10 个带连字符分组的恢复码；这是完整恢复码唯一一次显示的机会。
- 启用时使用的 TOTP 步长会被记为已使用，不能再次用于登录。
- 成功后会撤销该账号的其他会话，并为当前浏览器重发 Cookie。
- `400` 验证码缺失，或尚未调用 `setup`（`two-factor authentication setup has not started`）；`401` 验证码错误；`409` 已启用；`429` 超过按账号限流；`500` TOTP 密钥无法解密（例如 `TRICKLE_SECRET` 已变更）。

#### `POST /api/auth/2fa/disable`

```http
POST /api/auth/2fa/disable
Content-Type: application/json
X-Trickle-Client: dashboard

{"currentPassword":"..."}
```

- 请求体传 `currentPassword`、验证码（TOTP 或恢复码）`code`，或两者都传；至少提供一项。任一凭据有效即可关闭双因素认证。
- 成功返回 `204`，删除 TOTP 密钥、全部恢复码和未使用的登录 challenge，撤销该账号的其他会话并重发当前浏览器 Cookie。
- `400` 两项都缺失（`current password or verification code is required`）或双因素认证未启用；`401` 凭据无效；`429` 超过按账号限流；`500` 仅使用 TOTP 凭据且密钥无法解密。只提供 `currentPassword` 时不受 TOTP 密钥解密影响。

#### `POST /api/auth/2fa/recovery-codes`

```http
POST /api/auth/2fa/recovery-codes
Content-Type: application/json
X-Trickle-Client: dashboard

{"currentPassword":"..."}
```

- 请求体与 `disable` 相同（`currentPassword` 和/或 `code`），至少提供一项；需要双因素认证已启用。
- 成功返回 `200 {"recoveryCodes":[...]}`，包含 10 个新恢复码，旧恢复码立即全部失效；新恢复码仅此一次显示。同时撤销该账号的其他会话并重发当前浏览器 Cookie。
- 错误状态与 `disable` 相同（`400`/`401`/`429`/`500`）。

## 2. 站点与实例设置

### 2.1 实例设置（IP 归属地）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/settings/geoip` | 当前 IP 归属地配置与本地数据库状态 |
| PUT | `/api/settings/geoip` | 修改来源或 IPinfo token，立即生效 |
| POST | `/api/settings/geoip/test` | 用已保存的配置查询一个公网 IP |
| GET | `/api/settings/geoip/local` | 本地库状态、下载进度与下载源模板 |
| GET | `/api/settings/geoip/local/latest` | 探测最新发布版本（`refresh=1` 忽略缓存） |
| PUT | `/api/settings/geoip/local/source` | 修改下载源模板 |
| POST | `/api/settings/geoip/local/download` | 下载城市库并自动挂载，异步返回（支持断点续传） |
| POST | `/api/settings/geoip/local/upload` | 上传 MaxMind 文件并挂载（`multipart/form-data`） |
| POST | `/api/settings/geoip/local/remove` | 移除托管城市库，回退到内置国家库 |

`GET` 返回（token 只返回是否存在和掩码，不回显明文）：

```json
{
  "provider": "local",
  "tokenConfigured": false,
  "tokenHint": "",
  "allowInsecure": false,
  "localSource": "embedded",
  "localCityAvailable": false,
  "updatedAt": 0
}
```

- `provider`：`local`、`ipinfo` 或 `ipapi`；`allowInsecure` 记录调用 ip-api.com 明文 HTTP 所需的显式确认。
- `localSource`：`embedded`（内置国家库）、`file`（挂载的 MaxMind 文件）或 `none`。
- `localCityAvailable`：本地库是否提供省市；本地已经返回省市时不会调用在线服务。

`PUT` body：

```json
{"provider":"ipinfo","token":"可选","clearToken":false,"allowInsecure":false}
```

- `token` 省略或为空时保留已保存的 token，仪表盘不需要回传密钥。
- `clearToken=true` 清除 token 并把来源重置为 `local`。
- `400`：provider 不受支持、IPinfo 缺少 token，或 token 超过 512 字节。
- `provider=ipapi` 时必须显式发送 `allowInsecure=true`，否则返回 `400`；未确认时不会发起明文 HTTP 查询，而是回退到本地数据库。
- token 以未加密形式保存在 `data.db` 的 `app_setting` 表；响应只包含 `tokenConfigured` 和 `tokenHint`（例如 `••••abcd`），日志不会包含 token；备份会包含该 token，请妥善保护数据库与备份。

`POST /api/settings/geoip/test` body `{"ip":"8.8.8.8"}` 返回：

```json
{
  "ip": "8.8.8.8",
  "country": "US",
  "region": "California",
  "city": "Los Angeles",
  "source": "local",
  "latencyMs": 3
}
```

- `source`：`local`、`ipinfo` 或 `ipapi`。
- `400`：IP 非法或不是公网地址。
- `502`：配置的在线来源查询失败；错误信息不会包含 token。

#### 本地城市库

`GET /api/settings/geoip/local` 返回本地库的实际状态，供设置页展示与轮询：

```json
{
  "source": "managed",
  "managed": true,
  "path": "/var/lib/trickle/geoip/dbip-city-lite.mmdb",
  "cityAvailable": true,
  "databaseType": "DBIP-City-Lite",
  "buildTime": 1764547200,
  "sizeBytes": 191234567,
  "urlTemplate": "https://download.db-ip.com/free/dbip-city-lite-{month}.mmdb.gz",
  "defaultUrlTemplate": "https://download.db-ip.com/free/dbip-city-lite-{month}.mmdb.gz",
  "installedMonth": "2026-12",
  "latestMonth": "2027-01",
  "latestCheckedAt": 1766188800,
  "updateAvailable": true,
  "resume": { "month": "2027-01", "bytes": 31457280, "totalBytes": 59488534 },
  "download": {
    "state": "idle",
    "month": "",
    "downloadedBytes": 0,
    "totalBytes": 0,
    "startedAt": 0,
    "finishedAt": 0,
    "error": ""
  }
}
```

- `source`：`embedded`（内置国家库）、`file`（`TRICKLE_GEOIP_DB` 挂载）、`managed`（在设置页下载或上传）或 `none`。
- `managed=true` 表示该库可以移除；`file` 来源的库需要改环境变量。
- `buildTime`、`sizeBytes` 来自数据库元数据，未知时为 `0`。
- `installedMonth` 是托管库的发布月份（上传的库为空）；`latestMonth` 是最近一次检查到的最新发布月份，`updateAvailable=true` 表示本地版本落后。
- `resume` 只在存在中断的下载时出现，`bytes` 已落盘、`totalBytes` 为整包大小。
- `download.state`：`idle`、`downloading`、`validating`、`ready`、`failed`；下载期间轮询该接口即可获得进度，`totalBytes=0` 表示服务端未给出长度。

`GET /api/settings/geoip/local/latest`：从当前月份向前探测（HEAD，最多回溯 3 个月）最新已发布的版本，结果缓存 15 分钟。返回结构与上面的状态接口相同，额外带 `latestMonth`、`latestCheckedAt`、`latestError`。`?refresh=1` 忽略缓存重新探测；探测失败仍返回 `200`，失败原因在 `latestError` 里（设置页的 `GET .../local` 不会联网，只有这个接口会）。

`PUT /api/settings/geoip/local/source` body `{"urlTemplate":"https://.../{month}.mmdb.gz"}`：模板必须包含 `{month}`，只接受 `http`/`https`，最长 512 字节；传空字符串恢复默认。

`POST /api/settings/geoip/local/download` body `{"month":"2026-12","force":false}`（两个字段都可省略）：没有该月份时自动回退到更早的可用版本。成功返回 `202` 与上面的结构，`download.state` 为 `downloading`。

- `month` 省略时下载最新版本；若该版本已挂载，返回 `409` 与 `{"error":{"code":"geo_already_current"}}`，不会重复下载整包。
- `force=true` 跳过上面的判断，强制重新下载（用于修复或显式重装）。
- 下载中断（连接断开、进程退出）会保留 `.part` 与描述它的 `.part.json`，下一次下载同一版本时用 `Range` 从断点继续；服务端不支持或文件已被重新发布时自动从头开始。
- `409`：已有下载任务在执行（`code` 为 `409`）。
- `400`：`month` 不是 `YYYY-MM`。

`POST /api/settings/geoip/local/upload`：`multipart/form-data`，字段名 `file`，支持 `.mmdb` 与 `.mmdb.gz`，上限 512 MB；校验通过后立即热挂载。

`POST /api/settings/geoip/local/remove`：删除托管文件并回退到内置库（若配置了 `TRICKLE_GEOIP_DB` 则回退到该文件）。

### 2.2 数据保留与存储

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/settings/system/storage` | 数据库大小、行数、事件时间范围与清理状态 |
| POST | `/api/settings/system/storage/pause` | 暂停自动清理，返回更新后的状态 |
| POST | `/api/settings/system/storage/resume` | 恢复自动清理，返回更新后的状态 |

三个接口都需要仪表盘会话；`POST` 还需要 `X-Trickle-Client: dashboard`。响应只包含大小、行数、时间与清理状态，不返回任何文件系统路径。

`GET` 返回如下结构（`pause` / `resume` 执行成功后返回同样结构）：

```json
{
  "retentionDays": 30,
  "enabled": true,
  "intervalSeconds": 3600,
  "batchSize": 2000,
  "vacuumThreshold": 50000,
  "databaseBytes": 892928,
  "walBytes": 0,
  "totalBytes": 892928,
  "events": 1200,
  "sessions": 340,
  "oldestEventAt": 1736500000,
  "newestEventAt": 1736590000,
  "running": false,
  "paused": false,
  "lastCleanupAt": 1736589600,
  "lastCleanupDurationMs": 42,
  "lastCleanupEvents": 100,
  "lastCleanupSessions": 20,
  "totalEventsDeleted": 100,
  "totalSessionsDeleted": 20,
  "lastVacuumAt": 0,
  "vacuumCount": 0
}
```

- `enabled` 在 `TRICKLE_RETENTION_DAYS` 大于 0 时为 true；`retentionDays`、`intervalSeconds`、`batchSize`、`vacuumThreshold` 是启动时读取的运行配置，不能通过 API 修改。`vacuumThreshold=0` 表示关闭自动 `VACUUM`。
- `databaseBytes` 是 SQLite 文件大小，`walBytes` 是当前 WAL 大小，`totalBytes` 为两者之和。`events`、`sessions`、`oldestEventAt`、`newestEventAt` 是某一时刻的统计；时间戳为 Unix 秒，`0` 表示没有事件。
- `running` 表示当前正在执行清理或 `VACUUM`；`paused` 是持久化的暂停标志。`lastCleanupAt` 为 Unix 秒（首次运行前为 `0`），`lastCleanupDurationMs` 是耗时，`lastCleanupEvents` / `lastCleanupSessions` 是上次清理删除的行数。`totalEventsDeleted` / `totalSessionsDeleted` 是本次进程启动以来的累计值。`lastVacuumAt` 为 Unix 秒（未执行为 `0`），`vacuumCount` 是本次进程内完成的 `VACUUM` 次数。
- 只有上次清理或空间回收失败时才会出现 `lastCleanupError`；上下文取消或暂停不算错误。
- 暂停后不会开始新的清理，进行中的清理会在当前批次后停止。暂停标志保存在 `app_setting` 中，重启后保持；恢复后会尽快安排一次清理，不必等满一个间隔。
- 未登录返回 `401`，`POST` 缺少客户端头返回 `403`，服务端未配置保留管理器时返回 `503`。
- 清理只删除过期事件与会话；软删除站点本身不会自动清理，备份文件也不会被修改。

### 2.3 站点

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/websites` | 站点列表，含今日 PV / 访客 |
| POST | `/api/websites` | 新建站点 |
| GET | `/api/websites/{id}` | 站点详情 |
| PATCH | `/api/websites/{id}` | 修改名称/域名/时区 |
| DELETE | `/api/websites/{id}` | 移入回收站（软删除），返回 `204` |
| GET | `/api/websites/deleted` | 列出回收站中的已删除站点 |
| POST | `/api/websites/{id}/restore` | 恢复软删除的站点 |
| POST | `/api/websites/{id}/purge` | 彻底删除回收站站点及其数据 |
| POST | `/api/websites/{id}/reset` | 清空该站点事件与会话，返回 `204` |

`Website`：

```json
{
  "id": "6d1c...",
  "name": "My Blog",
  "domain": "example.com",
  "timezone": "Asia/Shanghai",
  "createdAt": 1736500000,
  "updatedAt": 1736500000
}
```

`GET /api/websites` 返回：

```json
{
  "data": [
    { "...Website": "...", "pageviews": 123, "visitors": 45 }
  ]
}
```

`domain` 既用于展示，也是省略 `data-website-id` 时解析站点的依据。它可以是多个域名（逗号、分号或空白分隔），也支持 `*.example.com` 通配符。修改后域名索引会立即失效。

`pageviews` / `visitors` 是**站点时区当天**（00:00 起）的值。

`POST /api/websites` body（`timezone` 可省略，默认 `UTC`）：

```json
{"name":"My Blog","domain":"example.com","timezone":"Asia/Shanghai"}
```

- `201` + `Website`。
- `400` 名称为空、名称超过 100 字符、域名超过 500 字符，或时区无效。

`PATCH` 只传要改的字段（`name` / `domain` / `timezone`），返回更新后的 `Website`。

`DELETE` 是软删除：站点离开实时列表和仪表盘并进入回收站，但其事件、会话、分享链接和限定该站点的 API 令牌都保留在数据库中。自动数据保留会清理过期的事件和会话，但不会自动恢复或删除站点行本身。

`GET /api/websites/deleted` 返回回收站的 `{"data":[Website...]}`，每项带 `deletedAt`（Unix 秒）。已删除站点访问 `GET /api/websites/{id}` 仍返回 `404`。

`POST /api/websites/{id}/restore` 返回 `200` 和恢复后的 `Website`，站点带着保留的全部数据回到实时列表；id 不在回收站时返回 `404`。

`POST /api/websites/{id}/purge` 在一个事务中永久删除回收站站点的事件、会话、分享链接和限定该站点的 API 令牌（全局令牌保留），随后尽力执行 `VACUUM` 释放磁盘空间，返回 `200`：

```json
{"eventsDeleted": 1200, "sessionsDeleted": 300, "tokensDeleted": 1}
```

对在线或不存在的站点返回 `404`（需先软删除），并清空分析响应缓存。

`POST /api/websites/{id}/reset` 会永久删除该站点的事件和会话，并清空分析响应缓存。

## 3. 分析查询

公共查询参数：

| 参数 | 说明 |
|---|---|
| `startAt` / `endAt` | Unix 毫秒，缺省为最近 24 小时 |
| `unit` | `hour` / `day` / `week` / `month`；缺省按范围自动选择 |
| `filter` | 可重复，格式 `field:op:value`，最多 10 条 |
| `match` | `all`（默认）或 `any`；仅控制 `filter` 条件之间的 AND/OR，时间、站点、搜索与其他条件仍为 AND |
| `compare` | `prev` 或 `yoy`，分别对比上一周期和去年同期；省略时不返回对比 |

`filter` 的 `op`：

- `eq` / `neq`：精确匹配。
- `contains`：`LIKE %value%`，对值做转义。
- `not_contains`：`NOT LIKE %value%`，对值做转义。
- `in`：逗号分隔，最多 20 个值。

可用 `field`（白名单，其它值或非法 `match` 返回 `400`）：

- 事件与会话：`path`、`query`（事件 `url_query`）、`title`（事件 `page_title`）、`referrer`、`channel`、`country`、`region`、`city`、`browser`、`os`、`device`、`screen`、`language`、`hostname`、`event`、`tag`、`utm_source`、`utm_medium`、`utm_campaign`、`utm_content`、`utm_term`、`gclid`、`fbclid`、`msclkid`、`ttclid`、`li_fat_id`、`twclid`、`distinct_id`（会话 `distinct_id`）。
- 访问入口/退出页：`entry_page`、`exit_page` 匹配访问首个/最后一个页面浏览（与 `metrics` 的 `entry`/`exit` 算法一致，忽略自定义事件与性能事件）。`entry`/`exit` 本身仍不能作为筛选字段（返回 `400`）。
- AI 流量：`ai_provider`、`ai_channel`、`ai_detection`；非 AI 访问为空字符串。
- 广告点击 ID：`gclid`（Google Ads）、`fbclid`（Meta Ads）、`msclkid`（Microsoft Advertising）、`ttclid`（TikTok Ads）、`li_fat_id`（LinkedIn Ads）与 `twclid`（X Ads）。筛选与指标使用访问入口点击 ID（缺失时回退到事件自身的值），因此同一次访问的后续页面浏览仍匹配落地页的点击 ID。这些值始终从原始 URL 派生，不受 `TRICKLE_QUERY_PARAMS` 影响；指标中空值显示为 `(not set)`。点击 ID 不改变渠道分类。
- 自定义事件属性 `prop.<key>` 与会话属性 `sprop.<key>`（读取会话的 `props` JSON）。嵌套写法如 `filter=prop.meta.tier:eq:gold` 或 `filter=sprop.plan:eq:pro`。最多 3 层，用点分隔；每层 1–40 个字母、数字或下划线，非法路径返回 `400`。属性通过 SQLite JSON 函数读取，并在上述白名单校验后安全嵌入 SQL。

这些字段与 `match` 在 `stats`、`pageviews`、`metrics`、`events`、`sessions`、`vitals`、`overview`、`/properties`、`/properties/analysis`、`/ai`、`/visitors` 和导出中语义一致；需要会话列的字段会自动关联 `session`。`match=any` 只把 `filter` 条件包成 OR 组，不会放宽站点、时间、搜索或其它固定约束。

示例：

```text
?startAt=1736500000000&endAt=1736586400000&filter=path:eq:/pricing&filter=country:in:CN,US
```

约束：`endAt > startAt`，最大范围 5 年；非法参数返回 `400`。

性能说明：站点与时间条件始终保留，事件表可按 `(website_id, created_at)` 索引先缩小候选集；`path`、`query`、`title`、`distinct_id`、`utm_*`、点击 ID 与 AI 标记是普通列比较。`prop.*`/`sprop.*` 使用 `json_extract`，JSON 没有索引，需要逐候选行计算；`entry_page`/`exit_page` 通过访问内首/末页面浏览的相关子查询计算，访客量很大时成本随候选事件数增长。`match=any` 只是在同一 SQL 中把最多 10 个条件拼成 OR 组，不增加查询次数；没有可用的筛选索引时性能取决于站点与时间范围先筛出的行数，建议同时限定时间范围。`stats`、`pageviews`、`metrics`、`vitals`、`overview`、`ai`、`properties/analysis` 的响应还会缓存 30 秒。

### 3.1 `GET /api/websites/{id}/stats`

```json
{
  "pageviews": 1234,
  "visitors": 567,
  "visits": 890,
  "bounces": 321,
  "totaltime": 45678,
  "comparison": {
    "pageviews": 1100,
    "visitors": 500,
    "visits": 800,
    "bounces": 300,
    "totaltime": 40000
  },
  "comparisonRange": {
    "startAt": 1736413600000,
    "endAt": 1736500000000,
    "unit": "day",
    "timezone": "Asia/Shanghai"
  },
  "range": {
    "startAt": 1736500000000,
    "endAt": 1736586400000,
    "unit": "day",
    "timezone": "Asia/Shanghai"
  }
}
```

- `totaltime` 单位为秒；平均停留时长为 `totaltime / visits`。
- 未带 `compare`（或为空）时 `comparison` 与 `comparisonRange` 均省略/为 `null`；`compare=prev` 或 `compare=yoy` 时两者都存在，`comparisonRange` 描述实际用于对比的窗口。非法 `compare` 返回 `400`。

对比窗口规则（`prev` 与 `yoy` 共用，`/pageviews` 和 `/overview` 与 `/stats` 完全一致）：

- **进行中判定**：`endAt` 与服务器当前时间相差不超过 **5 分钟**（含前后）时视为进行中；否则按历史范围处理。
- **历史 `compare=prev`**：保持原有行为，取紧邻的等长窗口 `[start - (end - start), start)`。
- **历史 `compare=yoy`**：把 `start` 与 `end` 分别按站点时区的本地日期回退一年，保留本地时分秒；2 月 29 日归到 2 月 28 日。
- **进行中 `compare=prev`**：若 `start` 是站点时区的本地日/月/年边界，对比窗口从上一个本地日/月/年起算；任意自定义区间仍用 `start - duration` 等长平移。结束时间为对比开始加“已过时长向下取整到整小时”的结果；已过时长不足 1 小时时保留实际时长。
- **进行中 `compare=yoy`**：开始时间为本地日期回退一年（2 月 29 日归 2 月 28 日），结束时间同样为开始时间加向下取整到整小时的已过时长（不足 1 小时取实际时长）。
- 对比窗口的聚合、排序与分桶使用站点时区；`pageviews` 的 `comparison` 是 `SeriesResult`，自带用于对比的 `range`，`overview` 中 KPI 与趋势共用同一 `compare` 窗口。

### 3.2 `GET /api/websites/{id}/pageviews`

```json
{
  "unit": "hour",
  "series": [
    {"t": 1736500000000, "pageviews": 10, "sessions": 4},
    {"t": 1736503600000, "pageviews": 0, "sessions": 0}
  ],
  "range": {
    "startAt": 1736500000000,
    "endAt": 1736586400000,
    "unit": "hour",
    "timezone": "Asia/Shanghai"
  }
}
```

- 返回范围内**连续**的桶，没有数据的桶补 0。
- `t` 是桶起点，单位毫秒。
- `sessions` 是该桶内 `COUNT(DISTINCT session_id)`。
- 桶按站点时区的本地日历边界划分：天/周（周一起）/月桶从当地午夜开始。夏令时切换日可能为 23 或 25 小时；小时桶在春季前拨时跳过不存在的小时，在秋季回拨时对重复出现的小时各保留一个桶。

### 3.3 `GET /api/websites/{id}/metrics`

查询参数：`type`（必填）、`limit`（默认 20，最大 100）、`offset`（默认 0）、`search`（对值做模糊匹配）。

`type` 取值：

| type | 含义 | 值示例 |
|---|---|---|
| `path` | 页面路径 | `/pricing` |
| `entry` | 访问入口页 | `/` |
| `exit` | 访问退出页 | `/checkout` |
| `referrer` | 来源域名 | `google.com` |
| `channel` | 渠道分类 | `Organic Search`、`LLM`、`Paid Search` |
| `country` / `region` / `city` | 地区 | `CN` / `Beijing` |
| `browser` / `os` / `device` / `screen` / `language` | 客户端 | `Chrome` |
| `hostname` | 主机名 | `example.com` |
| `event` | 自定义事件名 | `signup` |
| `tag` | 事件标签 | `docs` |
| `utm_source` / `utm_medium` / `utm_campaign` / `utm_content` / `utm_term` | UTM | `newsletter` |
| `gclid` / `fbclid` / `msclkid` / `ttclid` / `li_fat_id` / `twclid` | 广告点击 ID（访问入口归因） | `test-click` |
| `prop.<key>` | 自定义事件属性值（最多 3 层路径） | `pro` |

响应：

```json
{
  "type": "path",
  "values": [
    {"value": "/", "count": 100, "visitors": 50},
    {"value": "/pricing", "count": 40, "visitors": 30}
  ]
}
```

- `count` 是事件数；`entry`/`exit` 是访问数。
- `visitors` 是去重访客数。
- 空值统一显示为 `(not set)`；没有外部来源的访问，`referrer` 显示 `(direct)`。
- `referrer`、`channel` 以及 `referrer` 筛选使用访问的进入来源，同一访问内的后续站内页面沿用进入时的来源。
- 渠道新增 `LLM`：只包含 AI 助手（`AI assistant`）带来的访问；AI 搜索（`AI search`）仍归 `Organic Search`，付费 AI（`Paid AI`）在没有付费媒介规则时归 `Paid Search`。无标记的访问仍归 `Direct`。
- `entry`/`exit` 不能作为 `filter` 字段（返回 `400`）；需要按入口页/退出页筛选时使用 §3 的 `entry_page`/`exit_page`，两者语义与 `entry`/`exit` 指标一致。

### 3.4 `GET /api/websites/{id}/events`

查询参数：`cursor`（上一页响应给出的不透明 keyset 游标）、`page`（1 起，默认 1，兼容用的 offset 模式）、`pageSize`（默认 50，最大 200）、`event`（精确事件名）、`search`（路径/标题/事件名/来源），以及公共范围/筛选参数。把响应中的 `nextCursor` 作为 `cursor` 传入即可获取下一页；存在 `cursor` 时优先于 `page`，列表按 `(createdAt, id)` keyset 分页而不再使用 `OFFSET`。`page` 参数继续兼容，返回相同结果。

```json
{
  "data": [
    {
      "id": 42,
      "websiteId": "6d1c...",
      "sessionId": "...",
      "visitId": "...",
      "createdAt": 1736500000,
      "eventType": 1,
      "urlPath": "/pricing",
      "urlQuery": "",
      "pageTitle": "Pricing",
      "hostname": "example.com",
      "referrerPath": "/",
      "referrerDomain": "google.com",
      "utmSource": "",
      "utmMedium": "",
      "utmCampaign": "",
      "utmContent": "",
      "utmTerm": "",
      "gclid": "",
      "fbclid": "",
      "msclkid": "",
      "ttclid": "",
      "li_fat_id": "",
      "twclid": "",
      "eventName": "",
      "tag": "",
      "props": "{}",
      "lcp": 1.2,
      "inp": 80,
      "cls": 0.01,
      "fcp": 0.8,
      "ttfb": 0.3
    }
  ],
  "page": 1,
  "pageSize": 50,
  "total": 123,
  "nextCursor": "eyJ0IjoxNzM2NTAwMDAwLCJpIjo0Mn0",
  "range": {
    "startAt": 1736500000000,
    "endAt": 1736586400000,
    "unit": "day",
    "timezone": "Asia/Shanghai"
  }
}
```

- `createdAt` 是 Unix 秒；前端按站点时区格式化。
- `props` 是 JSON 字符串，前端自行解析。
- 性能字段可能为 `null`。
- `referrerDomain` 和 `referrerPath` 使用访问的进入来源，因此同一访问内的站内后续页面也会保留进入时的来源。
- `gclid` 等点击 ID 字段是本次事件 URL 上的原始值；空字符串表示该 URL 未携带该点击 ID。报表使用的访问入口点击 ID 不会在事件对象中重复返回。
- 只有还有下一页时才返回 `nextCursor`；它是不透明字符串，不应自行解析。非法游标返回 `400`。

属性浏览：`GET /api/websites/{id}/properties?event=signup`（附带公共范围/筛选参数）返回某个自定义事件的属性键与 Top 值。`event` 必填（为空返回 `400`），`limit` 默认 20、最多 50 个键，每个键最多 10 个值：

```json
{
  "event": "signup",
  "keys": [
    {"key":"plan","count":2,"visitors":2,"values":[
      {"value":"pro","count":1,"visitors":1},
      {"value":"free","count":1,"visitors":1}
    ]}
  ]
}
```

- 只统计 `eventType=2` 且 `props` 为合法 JSON 对象的自定义事件。
- 嵌套对象值按其 JSON 文本显示；指标维度中缺失值显示为 `(not set)`。

### 3.5 `GET /api/websites/{id}/sessions`

查询参数：`cursor`（上一页响应给出的不透明 keyset 游标）、`page`、`pageSize`（默认 20，最大 100）、`search`，以及公共范围/筛选参数。游标按会话列表的 `(lastAt, session id)` 排序位置推进；存在时优先于 `page`，避免深分页的 `OFFSET` 扫描。

```json
{
  "data": [
    {
      "id": "abc...",
      "browser": "Chrome",
      "os": "Windows",
      "device": "Desktop",
      "screen": "1920x1080",
      "language": "zh-CN",
      "country": "CN",
      "region": "Beijing",
      "city": "Beijing",
      "distinctId": "",
      "props": "{}",
      "createdAt": 1736500000,
      "lastAt": 1736503600,
      "pageviews": 3,
      "events": 1,
      "visits": 2,
      "duration": 3600
    }
  ],
  "page": 1,
  "pageSize": 20,
  "total": 2,
  "nextCursor": "eyJ0IjoxNzM2NTAzNjAwLCJpIjoiYWJjIn0",
  "range": {
    "startAt": 1736500000000,
    "endAt": 1736586400000,
    "unit": "day",
    "timezone": "Asia/Shanghai"
  }
}
```

- 只统计范围内有事件的会话。
- `createdAt` 是会话创建时间，`lastAt` 是范围内最后一次事件时间。
- `events` 是自定义/性能事件数，`pageviews` 是浏览页数；`duration = lastAt - 范围内首个事件时间`（秒，不小于 0）。
- 只有还有下一页时才返回 `nextCursor`；非法游标返回 `400`。

### 3.6 `GET /api/websites/{id}/sessions/{sessionId}`

```json
{
  "session": {
    "id": "abc...",
    "websiteId": "...",
    "browser": "Chrome",
    "os": "Windows",
    "device": "Desktop",
    "screen": "1920x1080",
    "language": "zh-CN",
    "country": "CN",
    "region": "Beijing",
    "city": "Beijing",
    "distinctId": "",
    "props": "{}",
    "createdAt": 1736500000
  },
  "visits": [
    {
      "id": "v1...",
      "startAt": 1736500000,
      "endAt": 1736500300,
      "pageviews": 2,
      "events": 1,
      "entry": "/",
      "exit": "/about"
    }
  ],
  "events": [{"...Event": "..."}]
}
```

- `events` 按时间升序，最多 1000 条。
- 会话不属于该站点时返回 `404`。

### 3.6.1 `DELETE /api/websites/{id}/sessions/{sessionId}`

为隐私删除请求永久删除一个访客会话。这是管理员写操作：需要仪表盘会话 Cookie、`X-Trickle-Client: dashboard`，以及存在时的同源 `Origin`。只读 API 令牌会被拒绝并返回 `401`。

删除在单个事务内完成：删除该会话的全部事件与浏览器错误（不受查询时间范围限制）、会话行、不再被任何事件引用的访问 `visit_source` 行，以及最后一条错误已被删除的 `error_issue` 状态。同一 distinct ID 的其他会话和其他站点不受影响。删除前服务端会刷新摄入队列，避免已接收事件在删除后落库；刷新超时返回 `503 ingest queue unavailable` 且不删除任何数据。同一浏览器之后继续访问会产生新数据。

`200 OK` 返回级联计数：

```json
{"eventsDeleted":4,"errorsDeleted":1,"visitSourcesDeleted":2,"errorIssuesDeleted":1}
```

- 未知会话或属于其他站点的会话返回 `404`，不删除任何内容。
- 部分读接口响应缓存 30 秒；删除成功会立即清空响应缓存。统计由剩余行实时计算，因此删除提交后访客数、访问数、页面浏览、跳出率与平均时长立即下降（公开分享页同步）。不保留历史 UV 快照。
- 这是事务内的硬删除，不是立即的取证级擦除：SQLite 空闲页、WAL 与备份可能短期保留旧字节，接口不会执行 `VACUUM`。

### 3.7 `GET /api/websites/{id}/realtime`

查询参数：`minutes`（1–60，默认 5）。

```json
{
  "visitors": 3,
  "pageviews": 12,
  "series": [
    {"t": 1736500000000, "pageviews": 2, "sessions": 1}
  ],
  "pages": [{"value": "/", "count": 5, "visitors": 2}],
  "referrers": [{"value": "google.com", "count": 3, "visitors": 2}],
  "countries": [{"value": "CN", "count": 3, "visitors": 2}],
  "updatedAt": 1736503600000
}
```

- 计数窗口为最近 `minutes` 分钟。
- `series` 固定是最近 **30 个 1 分钟桶**（补 0）。
- `pages` / `referrers` / `countries` 各取前 5。

### 3.7.1 `GET /api/websites/{id}/realtime/stream`

Server-Sent Events 端点，认证/只读 scope 与 `minutes` 参数同 §3.7。连接后先发送 `retry: 3000`，随后立即发送一个 `event: realtime` 帧，并在之后每 5 秒发送一个，`data` 为与 §3.7 相同的 JSON 快照。响应头包含 `Content-Type: text/event-stream; charset=utf-8`、`Cache-Control: no-cache` 与 `X-Accel-Buffering: no`。连接没有整体写超时，但每次写入有 5 秒超时，慢客户端会被关闭以释放资源；客户端断线后重连，多次失败时回退到轮询。仪表盘优先使用该 SSE 连接，并保留实时轮询端点作为降级方案。

### 3.8 `GET /api/websites/{id}/export`

查询参数：公共范围/筛选参数 + `type`（`all` 默认 / `pageview` / `custom` / `performance`）+ `event`（精确事件名）。

返回 `text/csv; charset=utf-8`，带 UTF-8 BOM（方便 Excel 打开中文）。列固定为：

```text
created_at,date,url_path,url_query,page_title,referrer_domain,country,region,city,
browser,os,device,screen,language,event_type,event_name,tag,session_id,visit_id,props,
gclid,fbclid,msclkid,ttclid,li_fat_id,twclid
```

- `date` 是站点时区的 RFC3339 时间。
- 流式输出，不设行数上限。

### 3.8.1 `GET /api/websites/{id}/export/aggregate`

按当前筛选流式导出聚合 CSV，而不是事件明细。查询参数：公共范围/筛选/`search` 参数，加上 `report`（`overview` 或 `metrics`，必填；其他值返回 `400`）。

- `report=overview` 导出当前范围 5 项 KPI 与概览 10 个维度各自的 Top 10。支持 `compare=prev|yoy`；不传时 `previous`/`change` 为空。列：

```text
section,key,value,count,visitors,previous,change,unit
```

  KPI 行 `section=kpi`，`key` 为 `pageviews`、`visitors`、`visits`、`bounceRate`、`avgDuration`，`unit` 为 `count`、`ratio`、`seconds`，有对比数据时填充 `previous`/`change`。`bounceRate = visits > 0 ? bounces / visits : 0`（比例，4 位小数）；`avgDuration` 为秒（4 位小数）；`change` 为相对上一周期的百分比（2 位小数）。维度行 `section=dimension`，`key` 为 `path`、`referrer`、`browser`、`os`、`device`、`country`、`region`、`city`、`channel`、`event`，`value` 为行标签，`count`/`visitors` 为数值；`country` 也只取 Top 10。文本单元格已做公式注入防护，文件以 UTF-8 BOM 开头。

- `report=metrics` 必填 `type`（与 `GET /api/websites/{id}/metrics` 相同，包括 `prop.*` 与六个点击 ID）。导出当前筛选、`match` 与 `search` 下的**全部**匹配行，忽略 `limit`/`offset`；按 count 降序、value 升序排列。列：

```text
dimension,value,count,visitors
```

  `dimension` 重复请求的 type，`value` 已做公式注入防护；`search` 按与 `/metrics` 相同的“维度值 LIKE”语义过滤。

- 成功返回 `text/csv; charset=utf-8`（UTF-8 BOM）、`Content-Disposition: attachment`、`Cache-Control: no-store` 与 `X-Content-Type-Options: nosniff`；文件名为 `trickle-<websiteID 前缀>-overview.csv` 或 `trickle-<websiteID 前缀>-metrics.csv`。所有校验在写响应头之前完成，非法范围、筛选、compare、report 或 type 返回 JSON `400`；写入阶段失败会中止连接，避免产生截断但看似成功的 CSV。只读令牌与仪表盘会话均可调用。

### 3.9 `GET /api/websites/{id}/vitals`

按范围聚合性能事件（`event_type = 5`）中的 Core Web Vitals。除公共范围、`filter`、`search` 参数外，还接受：

| 参数 | 说明 |
|---|---|
| `limit` | 返回的页面数，默认 10，最大 50 |
| `minSamples` | 页面进入列表所需的最少性能样本数，默认 5，最大 1000 |

```json
{
  "range": {
    "startAt": 1736500000000,
    "endAt": 1736586400000,
    "unit": "day",
    "timezone": "Asia/Shanghai"
  },
  "overall": {
    "lcp": {"p75": 2150, "samples": 42, "rating": "good"},
    "inp": {"p75": 250, "samples": 38, "rating": "needs-improvement"},
    "cls": {"p75": 0.3, "samples": 42, "rating": "poor"},
    "fcp": {"p75": 1400, "samples": 42, "rating": "good"},
    "ttfb": {"p75": 900, "samples": 44, "rating": "needs-improvement"}
  },
  "pages": [
    {
      "value": "/",
      "samples": 30,
      "metrics": {
        "lcp": {"p75": 2100, "samples": 30, "rating": "good"},
        "inp": {"p75": 180, "samples": 26, "rating": "good"},
        "cls": {"p75": 0.05, "samples": 30, "rating": "good"},
        "fcp": {"p75": 1200, "samples": 30, "rating": "good"},
        "ttfb": {"p75": 600, "samples": 30, "rating": "good"}
      }
    }
  ],
  "devices": [
    {
      "value": "desktop",
      "samples": 40,
      "metrics": {
        "lcp": {"p75": 2050, "samples": 40, "rating": "good"},
        "inp": {"p75": 210, "samples": 36, "rating": "needs-improvement"},
        "cls": {"p75": 0.04, "samples": 40, "rating": "good"},
        "fcp": {"p75": 1300, "samples": 40, "rating": "good"},
        "ttfb": {"p75": 620, "samples": 40, "rating": "good"}
      }
    }
  ],
  "browsers": [
    {
      "value": "Chrome",
      "samples": 35,
      "metrics": {
        "lcp": {"p75": 2100, "samples": 35, "rating": "good"},
        "inp": {"p75": 230, "samples": 31, "rating": "needs-improvement"},
        "cls": {"p75": 0.05, "samples": 35, "rating": "good"},
        "fcp": {"p75": 1250, "samples": 35, "rating": "good"},
        "ttfb": {"p75": 650, "samples": 35, "rating": "good"}
      }
    }
  ]
}
```

- 每个指标的结构为 `{"p75": number|null, "samples": number, "rating": string|null}`。`samples` 只统计该指标的非空值；每个指标有独立的样本集合，缺少 LCP 的事件仍会计入 INP。
- `p75` 采用 nearest-rank（最近秩）计算：将 `n` 个非空样本升序排列后，取 1-based 排名 `ceil(0.75 * n)` 的值（即 0-based 下标 `ceil(0.75 * n) - 1`）。`samples` 为 0 时 `p75` 与 `rating` 均为 `null`。
- 单位与 tracker 上报一致：LCP、INP、FCP、TTFB 为毫秒，CLS 无量纲。
- 质量分级采用 Core Web Vitals 阈值：
  - LCP：良好 `<= 2500` ms，较差 `> 4000` ms
  - INP：良好 `<= 200` ms，较差 `> 500` ms
  - CLS：良好 `<= 0.10`，较差 `> 0.25`
  - FCP：良好 `<= 1800` ms，较差 `> 3000` ms
  - TTFB：良好 `<= 800` ms，较差 `> 1800` ms

  介于良好与较差之间为 `needs-improvement`。
- `overall` 覆盖筛选后的全部性能事件。`pages` 只保留性能样本数（至少含一个非空指标的事件数）不少于 `minSamples` 的页面，按样本数降序、路径升序排列，最多返回 `limit` 行。`devices` 与 `browsers` 返回所有至少有一个样本的分组，排序规则相同；空值统一归为 `(not set)`。
- 分组行的 `samples` 统计至少含一个非空指标的事件数；`metrics` 内每个指标各自拥有独立的 `samples`。
- 只有性能事件（`event_type = 5`）参与统计。`filter` 与 `search` 的匹配方式与其他分析端点一致，并同时作用于所有分组。
- 与 `stats`、`pageviews`、`metrics` 一样缓存 30 秒。

### 3.10 `GET /api/websites/{id}/overview`

一次返回仪表盘概览所需的全部数据。查询参数：公共范围/筛选参数、`unit`、`search`，以及 `compare`（`prev` 时 `stats` 附带上一等长周期）。

```json
{
  "stats": {
    "pageviews": 1234,
    "visitors": 567,
    "visits": 890,
    "bounces": 321,
    "totaltime": 45678,
    "comparison": null,
    "range": {"startAt": 1736500000000, "endAt": 1736586400000, "unit": "day", "timezone": "Asia/Shanghai"}
  },
  "pageviews": {
    "unit": "day",
    "series": [{"t": 1736500000000, "pageviews": 10, "sessions": 4}],
    "range": {"startAt": 1736500000000, "endAt": 1736586400000, "unit": "day", "timezone": "Asia/Shanghai"}
  },
  "kpiSeries": [
    {"t": 1736500000000, "pageviews": 10, "visitors": 4, "visits": 5, "bounces": 2, "totaltime": 360}
  ],
  "metrics": {
    "path": [{"value": "/", "count": 100, "visitors": 50}],
    "referrer": [],
    "browser": [],
    "os": [],
    "device": [],
    "country": [{"value": "CN", "count": 80, "visitors": 40}],
    "region": [],
    "city": [],
    "channel": [],
    "event": []
  },
  "countries": [
    {"value": "CN", "count": 80, "visitors": 40}
  ]
}
```

- `stats` 与同一查询下的 `GET /stats` 完全一致；带 `compare=prev|yoy` 时包含 `comparison` 与 `comparisonRange`。
- `pageviews` 与 `GET /pageviews` 完全一致。
- `kpiSeries` 是五项 KPI sparkline 的零填充分桶序列（每桶一个点，范围/筛选/`search` 与 `stats` 一致）：pageviews、visitors、visits、bounces、totaltime，定义与 `stats` 相同，但只统计该桶内的事件。它不带对比数据；每个桶独立计算，跨桶的访问会在各桶分别计入该访问在该桶内的时长。
- `metrics` 始终包含概览的十个维度（`path`、`referrer`、`browser`、`os`、`device`、`country`、`region`、`city`、`channel`、`event`），每个只取前 10；`search` 的过滤语义与 `/metrics` 相同。
- `countries` 是完整国家列表（`limit=100`，与 `/metrics?type=country` 行一致）。地图使用这份数据，国家卡片复用其前 10 行，因此国家维度只查询一次。
- `events`、`sessions`、`realtime` 没有对应的组合形式。

### 3.11 `GET /api/websites/{id}/visitors`

按站点内一个 `distinct_id` 聚合只读访客视角。它只关联同一站点内的会话，不合并 `session` 行，也不改变 UV、访问或原会话接口的口径；空 `distinct_id` 不建立档案。

查询参数：公共范围/筛选参数（`filters` 与 `match` 作用于关联会话和合并时间线）、`search`（事件搜索）、`distinctId`（必填，去除首尾空白后最多 200 字节，空值或超长返回 `400`），以及独立分页：

| 参数 | 说明 |
|---|---|
| `page` / `pageSize` | 关联会话分页；`page` 默认 1，`pageSize` 默认 20、最大 100 |
| `timelinePage` / `timelinePageSize` | 合并活动时间线分页；`timelinePage` 默认 1，`timelinePageSize` 默认 20、最大 100 |

```json
{
  "distinctId": "user-1234",
  "range": {"startAt": 1736500000000, "endAt": 1736586400000, "unit": "day", "timezone": "Asia/Shanghai"},
  "totals": {
    "sessions": 2,
    "visits": 3,
    "pageviews": 8,
    "events": 2,
    "firstSeen": 1736500000,
    "lastSeen": 1736580000
  },
  "sessions": [
    {
      "id": "abc...", "browser": "Chrome", "os": "Windows", "device": "desktop",
      "screen": "1920x1080", "language": "zh-CN", "country": "CN", "region": "Beijing", "city": "Beijing",
      "distinctId": "user-1234", "props": "{}", "createdAt": 1736500000, "lastAt": 1736503600,
      "pageviews": 3, "events": 1, "visits": 2, "duration": 3600
    }
  ],
  "sessionPage": 1,
  "sessionPageSize": 20,
  "sessionTotal": 2,
  "timeline": [
    {
      "id": 42, "websiteId": "...", "sessionId": "abc...", "visitId": "v1...",
      "createdAt": 1736503600, "eventType": 1, "urlPath": "/pricing", "urlQuery": "",
      "pageTitle": "Pricing", "hostname": "example.com", "referrerPath": "", "referrerDomain": "chatgpt.com",
      "utmSource": "", "utmMedium": "", "utmCampaign": "", "utmContent": "", "utmTerm": "",
      "eventName": "", "tag": "", "props": "{}", "lcp": null, "inp": null, "cls": null, "fcp": null, "ttfb": null
    }
  ],
  "timelinePage": 1,
  "timelinePageSize": 20,
  "timelineTotal": 10
}
```

- `sessions` 与 §3.5 的会话行同构，按最后活动时间倒序；`sessionTotal` 是有事件的关联会话数。
- `timeline` 合并所有关联会话的事件（包含页面浏览、自定义事件与性能事件），按 `(createdAt, id)` 倒序；`timelineTotal` 是范围内全部事件数。
- `totals`：`sessions` 为去重会话数，`visits` 为去重访问数，`pageviews` 为页面浏览事件数，`events` 为其他事件数，`firstSeen`/`lastSeen` 为事件时间（Unix 秒）。
- `distinctId` 永远作为外层 AND 约束生效，不能通过 `match=any` 或其它筛选扩大范围；未识别（空 distinct ID）的会话不会出现。
- 响应不缓存。读取可用管理员会话或只读 API 令牌（仍受站点范围约束）。`distinct_id` 由站点提供，建议使用内部 ID 或哈希，不要发送邮箱、手机号等直接标识。

### 3.12 `GET /api/websites/{id}/ai`

返回 AI 流量报告：AI 访客、AI 访问、占比、跳出率、平均访问时长，以及按提供商、入口页、AI 渠道和检测方式拆分的明细。

查询参数：公共范围/筛选参数（含 `search`）与 `limit`（每个拆分返回的行数，默认 10、最大 100；越界值按边界处理）。

```json
{
  "range": {"startAt": 1736500000000, "endAt": 1736586400000, "unit": "day", "timezone": "Asia/Shanghai"},
  "totals": {
    "aiVisitors": 40,
    "aiVisits": 55,
    "allVisits": 500,
    "aiBounces": 20,
    "aiTotalTime": 13200,
    "shareOfVisits": 0.11,
    "bounceRate": 0.36363636363636365,
    "avgDuration": 240
  },
  "series": [
    {"t": 1736500000000, "visits": 5, "allVisits": 60}
  ],
  "providers": [
    {"value": "ChatGPT", "visits": 30, "visitors": 22, "share": 0.5454545454545454}
  ],
  "entryPages": [
    {"value": "/pricing", "visits": 12, "visitors": 10, "share": 0.21818181818181817}
  ],
  "channels": [
    {"value": "AI assistant", "visits": 40, "visitors": 30, "share": 0.7272727272727273}
  ],
  "detections": [
    {"value": "referrer", "visits": 35, "visitors": 26, "share": 0.6363636363636364}
  ]
}
```

- 计数单位是访问：每个 `(sessionId, visitId)` 只计一次，且只统计范围内至少有一个页面浏览的访问；每个访问的 AI 标记来自该访问入口事件的派生结果。
- `aiVisitors` 是产生 AI 访问的去重会话数；`allVisits` 是同一筛选范围内的全部访问数；`aiBounces` 是仅有一个页面浏览且没有自定义事件的 AI 访问数；`aiTotalTime` 是 AI 访问内首末事件时间差之和（秒）。
- `shareOfVisits = aiVisits / allVisits`，`bounceRate = aiBounces / aiVisits`，`avgDuration = aiTotalTime / aiVisits`（秒）。分母为 0 时对应比率为 0。
- `series` 按访问起始时间在站点时区内的桶聚合，`t` 为桶起点（Unix 毫秒），没有数据的桶补 0；`visits` 是 AI 访问数，`allVisits` 是全部访问数。
- 四个拆分数组按访问数降序、值升序排列，最多 `limit` 行；`share` 是该值占全部 AI 访问的比例。入口页取访问内首个页面浏览的 `url_path`，空值记为 `(not set)`。
- 检测规则在服务端维护（13 个提供商，大小写不敏感的域名子域匹配与精确 UTM 匹配）：入口外部 referrer 命中 AI 提供商时以 referrer 为准（与 UTM 同一提供商记 `referrer_utm`，与另一 AI 提供商冲突记 `conflicting_utm`，均不改变提供商）；没有 AI referrer 时，`googsrc=ai-*` 记 `google_tag`（提供商 `Google`），非空 `oppref` 记 `ad_reference`（提供商 `ChatGPT`），无外部 referrer 且 `utm_source` 命中时记 `utm_source`。不满足条件的访问不计入 AI。
- AI 渠道：`AI assistant`（助手类来源）、`AI search`（Google AI 点击）、`Paid AI`（付费媒介或 `oppref` 广告）；主渠道报表另按 §3.3 归入 `LLM`/`Organic Search`/`Paid Search`。
- `ai_provider`、`ai_channel`、`ai_detection` 来自入口 UTM 与检测标记；`utm_*`、`googsrc`、`oppref` 从原始 URL 派生，具体派生规则见[配置文档](configuration.md#trickle_query_params-与-trickle_query_param_allowlist)与[埋点文档](tracking.md#隐私边界与查询串)。
- 响应缓存 30 秒；公开分享不暴露 AI 报告、访客档案或属性分析端点。

### 3.13 `GET /api/websites/{id}/properties/analysis`

对某个自定义事件的一个属性键做详细分析：出现次数、覆盖访客、类型、值的 Top 100 与其他值汇总、数值摘要和零填充趋势。属性值分布与 §3.4 的 `GET /properties` 保持一致。

查询参数：公共范围/筛选参数（含 `search`、`match`、`unit` 覆盖分桶粒度）、`event`（必填，去除首尾空白后最多 200 字节）、`key`（必填，原始键名不 trim、最多 255 字节）、`limit`（Top 值数量，默认与最大均为 100；非正数按默认、超过上限按 100 处理）。缺少 `event`/`key`、`key` 超长、非法 `unit` 或 `limit` 非整数返回 `400`。

```json
{
  "event": "purchase",
  "key": "amount",
  "count": 5,
  "visitors": 4,
  "type": "number",
  "typeCounts": {"integer": 3, "real": 1, "text": 1},
  "values": [
    {"value": "20", "count": 2, "visitors": 2},
    {"value": "10", "count": 1, "visitors": 1}
  ],
  "other": {"count": 0, "visitors": 0},
  "numeric": {"min": 5.5, "max": 20, "avg": 11.833333333333334, "sum": 35.5, "samples": 4, "nonNumeric": 1},
  "series": [
    {"t": 1736500000000, "count": 3}
  ],
  "unit": "day",
  "range": {"startAt": 1736500000000, "endAt": 1736586400000, "unit": "day", "timezone": "Asia/Shanghai"}
}
```

- 只统计 `event_type = 2`（自定义事件）、`props` 为合法 JSON 对象且不是空对象 `{}` 的事件；事件名与属性键按字面匹配，所有参数都以绑定参数传入 SQL。
- `count` 是携带该键的事件数，`visitors` 是这些事件的去重会话数。`values` 按 `count DESC, value ASC` 排序，使用与 `/properties` 相同的显示值：JSON null 为 `(not set)`，布尔为 `1`/`0`，数组/对象为序列化 JSON 文本。
- `other` 是超出 `limit` 的其余不同值的汇总：`count` 为这些事件数，`visitors` 为这些事件的去重会话数；未截断时为 0。始终满足 `count = Σvalues[].count + other.count`。
- `type` 为 `string`、`number`、`boolean`、`date`、`array`、`object`、`mixed` 或 `unknown`。SQLite 原始类型聚合在 `typeCounts`（`text`、`integer`、`real`、`true`、`false`、`array`、`object`、`null`）；`integer`/`real` 归 `number`，文本匹配 ISO 日期/时间样式归 `date`（否则 `string`），出现多个类别为 `mixed`，只有 null 为 `unknown`。日期样式要求长度 10–40、`YYYY-MM-DD` 前缀且 `strftime` 可解析，拒绝非法日期与尾部垃圾。
- `numeric` 仅在至少有一个数值样本（`integer`/`real`）时返回；`samples` 是数值样本数，`nonNumeric = count - samples`（包含 null、文本、布尔、数组与对象），`min`/`max`/`avg`/`sum` 只基于数值样本。
- `series` 按站点时区与 `unit` 分桶，`t` 为 Unix 毫秒，空桶补 0。
- 查询计划：事件条件可命中 `(website_id, event_name, created_at)` 的部分索引；JSON 属性没有索引，`json_each` 需要按候选事件行展开，成本与候选事件数 × 每事件键数成正比，Top 值之外有剩余值时额外扫描一次。响应缓存 30 秒。

## 4. 采集与健康检查

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/send` | tracker 采集，CORS，无需登录；`website` 可省略 |
| POST | `/api/batch` | 离线补发，最多 500 条 |
| GET | `/script.js` | 内嵌 tracker 脚本（ETag） |
| GET | `/healthz` | 最小存活探针 |
| GET | `/readyz` | 就绪探针（数据库、schema、写入队列） |
| GET | `/metrics` | Prometheus 指标（Bearer token 或管理员会话） |

### 4.1 `/api/send`

```http
POST /api/send
Content-Type: application/json
x-umami-cache: <opaque>        # 首次请求没有

{"type":"event","payload":{"website":"<uuid>","url":"https://example.com/","title":"Home"}}
```

```json
{"cache":"v1....","sessionId":"...","visitId":"..."}
```

- 必须返回 `200` + JSON，tracker 才会保留 cache token。
- `400` 表示载荷非法或站点不存在。
- `429` 表示该客户端 IP 超出采集预算，`Retry-After` 给出等待秒数。
- `503` 表示实例达到在途请求上限，或正在关闭。
- 机器人请求返回 `200 {"beep":"boop"}`，不会入库。

`payload.website` 为空时，服务端按 hostname 解析站点：

- 优先取 `payload.url` 的 hostname；取不到则用 `payload.hostname`。
- 规范化 hostname：转小写，去掉协议/端口/路径/查询串、结尾的点，以及开头的 `www.`。
- 站点 `domain` 字段支持多个域名，也支持 `*.example.com` / `.example.com` 通配符（匹配根域名和任意子域名）。
- 多个站点匹配同一 hostname 时，创建时间最早的优先。
- 域名索引缓存 60 秒；站点变更后主动失效。
- 没有匹配时返回 `400 {"error":{"code":"400","message":"website not found"},"requestId":"..."}`。

`x-umami-website-id` / `x-umami-hostname` 请求头仍然兼容，但服务端以 payload 为准。

### 4.2 `/api/batch`

```http
POST /api/batch
Content-Type: application/json

[{"type":"event","payload":{...}}, ...]
```

- 最多 500 条请求、2 MiB body。
- 返回 `204`；单条非法请求只记录日志并跳过，不影响其它条目。
- 无需鉴权。

### 4.3 `/healthz`

```json
{"ok": true}
```

存活端点只表示进程仍能响应 HTTP，不检查数据库或队列；服务器运行期间始终返回 `200`，避免依赖短暂故障触发重启循环。端点无需认证，响应刻意保持最小；依赖状态请看 `/readyz`，写入计数器请看 `/metrics`。

### 4.4 `/readyz`

```json
{
  "ok": true,
  "version": "v0.1.0",
  "uptimeSeconds": 42,
  "checks": {
    "database": {"ok": true},
    "schema": {"ok": true, "version": 2, "expectedVersion": 2},
    "ingest": {
      "ok": true,
      "queueDepth": 0,
      "queueSize": 8192,
      "failed": 0,
      "recentFailures": 0,
      "recentFailureWindowSeconds": 60
    }
  }
}
```

所有检查通过返回 `200`，任一失败返回 `503`。该端点供编排器使用，无需认证，但响应绝不会包含文件路径、配置值或原始错误字符串；详细信息只写入服务端日志。

- `database`：SQLite ping；失败时为 `{"ok":false,"status":"database unavailable"}`。
- `schema`：把已应用的 goose schema 版本与二进制内嵌的最新迁移比较；状态可能是 `migrations pending`、`database schema is newer than this binary` 或 `database unavailable`。
- `ingest`：报告 `queueDepth` 与 `queueSize`、累计 `failed` 以及最近 60 秒内观察到的 `recentFailures`。窗口内出现过写入失败时 `status` 为 `recent write failures`，队列达到上限时 `status` 为 `queue full`。即使之后写入成功，窗口未结束前就绪状态仍为失败。

存活探针使用 `/healthz`，就绪探针和容器健康检查使用 `/readyz`。

### 4.5 `/metrics`

Prometheus 文本输出格式（`text/plain; version=0.0.4`）。访问受保护：

- 设置 `TRICKLE_METRICS_TOKEN` 后，发送 `Authorization: Bearer <token>`（常量时间比较）。
- 也接受已登录管理员会话 Cookie。
- token 未设置时只接受管理员会话，不存在未认证的本机例外。
- 未授权返回 `401` 与常规 JSON 错误结构（包含 `requestId`）；配置了 token 时响应还带 `WWW-Authenticate: Bearer`。

指标族：

| 指标 | 类型 | 标签 | 含义 |
|---|---|---|---|
| `trickle_build_info` | gauge | `version` | 恒为 `1`，版本在标签中。 |
| `trickle_uptime_seconds` | gauge | | 服务启动以来的秒数。 |
| `trickle_ingest_queue_depth` | gauge | | 写入队列中等待的事件数。 |
| `trickle_ingest_queue_capacity` | gauge | | 配置的队列容量。 |
| `trickle_ingest_enqueued_total` | counter | | 进入写入队列的事件总数。 |
| `trickle_ingest_written_total` | counter | | 已写入 SQLite 的事件总数。 |
| `trickle_ingest_batches_total` | counter | | 成功的写入批次数。 |
| `trickle_ingest_failed_total` | counter | | 失败的写入批次和 identify 更新次数。 |
| `trickle_ingest_dropped_total` | counter | | 重试耗尽后被永久丢弃的事件数。 |
| `trickle_ingest_retried_total` | counter | | 因瞬时存储错误重试的写入次数。 |
| `trickle_ingest_recent_failures` | gauge | | 就绪窗口内观察到的写入失败次数。 |
| `trickle_http_requests_total` | counter | `method`、`route`、`status` | HTTP 请求计数。 |
| `trickle_http_request_duration_seconds` | histogram | `method`、`route` | HTTP 请求耗时。 |
| `trickle_query_duration_seconds` | histogram | `query` | 分析查询端点耗时。 |
| `trickle_geoip_upstream_requests_total` | counter | `provider` | 在线 GeoIP 查询尝试次数。 |
| `trickle_geoip_upstream_errors_total` | counter | `provider` | 在线 GeoIP 查询失败次数。 |

`route` 是 chi 路由模板（例如 `/api/websites/{websiteID}/stats`），始终不是原始路径，因此站点 ID 和资源文件名不会成为标签值。`query` 取值为 `stats`、`pageviews`、`metrics`、`events`、`sessions`、`session`、`realtime` 或 `export`，耗时包含缓存查找与响应渲染。`provider` 取值为 `ipinfo` 或 `ipapi`；本地查询不计数。直方图桶范围 5 ms 到 10 s，另含 `+Inf`。

## 5. 只读 API 令牌与徽章

只读 API 令牌让脚本、看板和 README 徽章在不需要管理员会话的情况下读取统计数据，但不能修改数据或设置。令牌前缀为 `trickle_ro_`，完整明文只在创建或轮换时返回一次；`api_token` 表只保存 SHA-256 十六进制摘要和不可还原的展示前缀，因此拿到数据库副本也无法还原令牌。

### 5.1 管理令牌

令牌管理必须使用管理员会话 Cookie：Bearer 令牌访问这些端点会被拒绝，写操作与其它 `/api` 写请求一样需要 `X-Trickle-Client: dashboard` 请求头。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/tokens` | 列出令牌（仅元数据） |
| POST | `/api/tokens` | 创建令牌，明文只返回一次 |
| POST | `/api/tokens/{id}/rotate` | 替换令牌哈希，新明文只返回一次 |
| DELETE | `/api/tokens/{id}` | 撤销令牌（`204`） |

`GET /api/tokens` 返回 `{"data": [...]}`，每个 `APIToken` 形如：

```json
{
  "id": "53d1...",
  "name": "README badge",
  "prefix": "trickle_ro_AbCdEf",
  "websiteId": "",
  "createdAt": 1736500000,
  "lastUsedAt": null,
  "expiresAt": 1739092000,
  "revokedAt": null
}
```

- `websiteId` 为 `""` 表示可读取全部存活站点，否则只能读取该站点。
- 所有时间戳均为 Unix **秒**；`lastUsedAt`、`expiresAt`、`revokedAt` 未设置时为 `null`。
- 列表响应绝不包含明文令牌或其哈希。

创建令牌：

```http
POST /api/tokens
Content-Type: application/json
X-Trickle-Client: dashboard

{"name":"README badge","websiteId":"<website-id>","expiresAt":1739092000}
```

- `name` 会去除首尾空白，必填（1–100 字节）；`websiteId` 可省略或传 `""` 表示全部站点，非空时必须指向一个存活站点；`expiresAt` 可选，必须是未来的 Unix 秒。省略或传 `null` 表示永不过期。
- `201`，返回 `APIToken` 字段以及 `"token": "trickle_ro_..."`——这是明文唯一一次出现在响应中。
- 请求体非法、名称为空或过长、`expiresAt` 不在未来返回 `400`；`websiteId` 不存在或已删除返回 `404`；没有管理员会话返回 `401`；缺少客户端请求头返回 `403`。

```bash
curl -i -b cookies.txt https://analytics.example.com/api/tokens \
  -H 'Content-Type: application/json' \
  -H 'X-Trickle-Client: dashboard' \
  -d '{"name":"README badge","websiteId":"<website-id>"}'
```

`POST /api/tokens/{id}/rotate` 为同一行生成新的明文令牌：名称、站点范围和过期时间保持不变，新哈希替换旧哈希，旧令牌立即开始返回 `401`。成功返回 `200`，响应包含 `APIToken` 字段和新的 `token`（只显示一次）。轮换不存在的令牌返回 `404`；轮换已撤销或已过期的令牌返回 `409`，消息分别为 `"token is revoked"` / `"token is expired"`。

`DELETE /api/tokens/{id}` 将令牌标记为已撤销（写入 `revokedAt`）并返回 `204`。撤销立即生效且幂等：重复撤销仍返回 `204` 并保留最初的 `revokedAt`；未知 ID 返回 `404`。之后使用该令牌的请求均返回 `401`。

鉴权成功会更新 `lastUsedAt`。为了避免读请求把单写 SQLite 拖成写放大，同一令牌最多每分钟写入一次时间戳，因此使用较少的令牌显示的时间最多可能滞后约一分钟；但每次请求仍会查询数据库，所以撤销与过期立即生效。

校验时对摘要做常量时间比较，不会区分未知、已撤销或已过期的凭证。令牌不会写入日志：访问日志只记录路径，不记录查询串或 `Authorization` 请求头。

### 5.2 使用只读令牌

在请求头中携带 `Authorization: Bearer <token>`：

```bash
curl -H 'Authorization: Bearer trickle_ro_...' \
  'https://analytics.example.com/api/websites/<website-id>/stats?startAt=1736500000000&endAt=1736586400000'
```

以下端点同时支持仪表盘会话 Cookie 与只读令牌，且都支持 `GET` 和 `HEAD`：

- `GET /api/websites`——限定站点的令牌只会看到自己的站点
- `GET /api/websites/{id}`
- `GET /api/websites/{id}/stats`
- `GET /api/websites/{id}/overview`
- `GET /api/websites/{id}/pageviews`
- `GET /api/websites/{id}/metrics`
- `GET /api/websites/{id}/vitals`
- `GET /api/websites/{id}/ai`
- `GET /api/websites/{id}/events`
- `GET /api/websites/{id}/sessions`
- `GET /api/websites/{id}/sessions/{sessionId}`
- `GET /api/websites/{id}/visitors`
- `GET /api/websites/{id}/realtime`
- `GET /api/websites/{id}/realtime/stream`
- `GET /api/websites/{id}/properties`
- `GET /api/websites/{id}/properties/analysis`
- `GET /api/websites/{id}/export`
- `GET /api/websites/{id}/export/aggregate`
- `GET /api/websites/{id}/annotations`
- `GET /api/websites/{id}/errors`
- `GET /api/websites/{id}/errors/{fingerprint}`

响应体与 Cookie 登录时完全一致。有效的会话 Cookie 仍可用于任何端点；请求同时带有有效 Cookie 和令牌时，使用 Cookie 对应的管理员身份。

其余端点仍然只允许管理员会话：除公开的状态、登录、登出外，`/api/auth/*`、`/api/settings/*`、`/api/tokens*` 以及所有写方法（`POST`、`PATCH`、`PUT`、`DELETE`）对仅带 Bearer 令牌的请求返回 `401`。公开采集端点 `/api/send` 与 `/api/batch` 保持公开，不使用令牌。限定站点的令牌访问其他站点 ID 时返回 `404`，与访问不存在的站点相同，避免探测其他站点是否存在。缺失、格式错误、未知、已撤销或已过期的令牌统一返回 `401 {"error":{"code":"401","message":"unauthorized"}}`。

只读 HTTP 接口同时提供 OpenAPI 3.1 契约 `docs/openapi.yaml` 与 Go 薄客户端 `client/`（导入路径 `github.com/Motues/trickle/client`）。客户端接收 BaseURL 与只读令牌，为每个只读端点提供一个方法，并让 CSV/SSE 响应保持流式读取；它不覆盖本文档中其余仅管理员/会话可用的写接口。

### 5.3 徽章端点

`GET /badge/{websiteId}.svg`（也支持 `HEAD`）返回站点统计徽章 SVG。它不需要管理员会话，但仍要求携带对该站点有权限的只读令牌。令牌可以放在 `Authorization: Bearer <token>` 请求头中，也可以为了 GitHub README 放在 `token` 查询参数里：

```markdown
![Pageviews](https://analytics.example.com/badge/<website-id>.svg?token=trickle_ro_...)
```

两者同时存在时以 `Authorization` 请求头为准。查询参数：

| 参数 | 取值 | 默认 | 说明 |
|---|---|---|---|
| `metric` | `pageviews`、`visitors` | `pageviews` | 徽章显示的指标 |
| `period` | `today`、`24h`、`7d`、`30d` | `today` | 时间范围 |
| `label` | 最多 64 个字符 | `Pageviews` / `Visitors` | 可选自定义标签 |

- `today` 按站点时区的本地日（当地零点到次日零点，自动处理夏令时）计算，复用 `analytics.Today`，与站点列表和概览的“今日”口径一致。
- `24h`、`7d`、`30d` 是截止到服务端当前时间（包含当前秒）的滚动窗口，复用概览相同范围的 `Stats` 统计口径。
- 数值以原始整数展示（不做缩写）。SVG 是合法 XML，带 `role="img"`、`<title>` 和 `aria-label`；自定义 `label` 会做 XML 转义，包含控制字符或非法 UTF-8 时返回 `400`。
- `200` 响应带 `Content-Type: image/svg+xml; charset=utf-8`、`Cache-Control: public, max-age=60` 和 `Vary: Authorization`。由于响应最多可能被缓存 60 秒，徽章数字最多可能比仪表盘晚约一分钟。

错误使用统一的 JSON 错误格式：

| 状态码 | 触发条件 |
|---|---|
| `400` | `metric` / `period` 不在上述取值内，或 `label` 过长、包含控制字符 |
| `401` | 令牌缺失、格式错误、未知、已撤销或已过期 |
| `403` | 令牌限定的是其他站点（响应不会泄露目标站点是否存在或其名称） |
| `404` | 令牌允许访问但站点不存在 |
| `405` | 方法不是 `GET` 或 `HEAD` |
| `429` | 超出按 IP 的徽章限流；`Retry-After` 给出等待秒数 |

徽章请求按客户端 IP 令牌桶限流，默认 **120 次/分钟**（突发 120）；只有来自受信任代理的 `X-Forwarded-For` 才会被采信。限流状态保存在内存中，重启后计数清零。

由于 README 徽章把令牌放在查询串里，请把徽章 URL 当作机密：它可能出现在浏览器历史、反向代理日志或 GitHub 渲染的页面中。Trickle 自己的访问日志不记录查询串和 `Authorization` 请求头，但其他代理未必如此。脚本调用请优先使用 `Authorization: Bearer`，Trickle 应部署在 HTTPS 之后；徽章 URL 泄露时应轮换或撤销对应令牌。每个令牌只保存哈希，因此数据库泄露也不会直接暴露可用令牌。

## 6. 只读分享链接

分享链接为单个站点提供公开、只读的聚合仪表盘。它不需要管理端会话，不返回事件或会话明细、自定义事件属性、访客标识或 CSV 导出，并在服务端对每次查询强制执行创建者保存的筛选条件。

### 6.1 管理端点

所有管理端点都需要已登录的管理端会话和 `X-Trickle-Client: dashboard` 请求头（带 `Origin` 时还需同源）。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/websites/{id}/shares` | 列出分享链接（`{"data":[...]}`） |
| POST | `/api/websites/{id}/shares` | 创建分享链接；一次性返回完整链接 |
| POST | `/api/websites/{id}/shares/{shareId}/rotate` | 轮换令牌；旧链接立即失效 |
| DELETE | `/api/websites/{id}/shares/{shareId}` | 撤销链接（`204`，幂等） |

分享对象：

```json
{
  "id": "...",
  "name": "Weekly report",
  "prefix": "trickle_sh_AbCdEf12",
  "filters": ["path:eq:/pricing", "country:in:CN,US"],
  "match": "all",
  "expiresAt": 1736586400000,
  "hasPassword": true,
  "createdAt": 1736500000000,
  "lastUsedAt": null,
  "revokedAt": null
}
```

`createdAt`、`expiresAt`、`lastUsedAt`、`revokedAt` 均为 Unix 毫秒；`expiresAt`、`lastUsedAt`、`revokedAt` 缺省时为 `null`。列表接口绝不返回令牌、令牌哈希或密码哈希；`prefix` 仅用于展示。令牌格式为 `trickle_sh_` + 32 字节随机数的 base64url 编码，数据库只保存其 SHA-256 十六进制哈希。

创建请求：

```json
{
  "name": "Weekly report",
  "filters": ["path:eq:/pricing", "country:in:CN,US"],
  "match": "all",
  "expiresAt": 1736586400000,
  "password": "at-least-8-bytes"
}
```

- `name`：必填，去除首尾空白，最长 100 字节。
- `filters`：可选，最多 10 条 `field:op:value`，字段与操作符同 §3。由分析解析器校验后按规范形式存储，并在每次公开查询中按保存的 `match` 模式强制应用。
- `match`：可选，`all`（默认）或 `any`，只影响 `filters` 条件之间的组合；旧分享与省略值按 `all` 处理，非法值返回 `400`。调用方不能覆盖保存的 `match`。
- `expiresAt`：可选 Unix 毫秒，必须严格晚于当前时间（数据库以 Unix 毫秒保存）。
- `password`：可选，8–1024 字节（与改密规则一致），以 PBKDF2-SHA256 哈希保存；留空或省略表示无密码。
- 响应：`201`，返回分享对象以及一次性的 `token` 与 `link`（`http(s)://<host>/#/share/<token>`）。明文令牌和完整 URL 仅在创建和轮换响应中出现一次，之后无法再次获取。
- 错误：校验失败（名称为空/过长、非法筛选、筛选超过 10 条、过期时间不在未来、密码过短/过长、请求体非法）返回 `400`；未登录返回 `401`；缺少客户端头返回 `403`；站点不存在、已软删除或分享属于其他站点返回 `404`。
- 轮换返回 `200`、更新后的分享对象和新的 `token`/`link`，旧链接立即无法解析；轮换已撤销或已过期的分享返回 `409`；分享不存在返回 `404`。
- 撤销返回 `204`（已撤销时同样幂等成功），之后公开请求返回 `410`；撤销不存在的分享返回 `404`。

### 6.2 公开端点

| 方法 | 路径 | 鉴权 | 说明 |
|---|---|---|---|
| GET | `/api/public/share/{token}` | 链接（有密码时需 grant） | 最小元数据 |
| POST | `/api/public/share/{token}/unlock` | 链接 | 用密码换取 grant |
| GET | `/api/public/share/{token}/stats` | 链接（有密码时需 grant） | 汇总指标 |
| GET | `/api/public/share/{token}/pageviews` | 链接（有密码时需 grant） | 时间序列 |
| GET | `/api/public/share/{token}/metrics` | 链接（有密码时需 grant） | 聚合维度 |

这些路由无需登录，也不读取管理端会话。只有 `POST .../unlock` 豁免 CSRF 客户端头，其它非 GET 路径仍按常规 CSRF 规则校验。公开前缀下不存在 `/events`、`/sessions`、`/export`、`/realtime`、`/reset` 或任何写操作。

链接状态与错误：

- 令牌缺失、格式错误、未知，或分享所属站点已软删除：`404`，错误码 `share_not_found`。
- 已撤销：`410`，错误码 `share_revoked`；已过期：`410`，错误码 `share_expired`。每次请求都重新检查状态（公开响应不缓存），因此立即生效。
- 受密码保护但未携带有效 grant：所有公开端点（包括元数据）都返回 `401`，错误码 `password_required`，不会泄露任何统计。
- 所有公开响应均带 `Cache-Control: no-store`。

元数据响应（不含令牌/哈希或管理字段）：

```json
{
  "websiteName": "Example",
  "timezone": "Asia/Shanghai",
  "filters": ["path:eq:/pricing"],
  "match": "all",
  "hasPassword": true,
  "expiresAt": 1736586400000
}
```

密码流程：

1. `POST /api/public/share/{token}/unlock`，请求体 `{"password":"..."}`。
2. 成功返回 `200`：`{"grant":"sg1....","expiresAt":1736503600000}`（Unix 毫秒，有效期 1 小时）。后续公开请求需携带请求头 `X-Trickle-Share-Grant: <grant>`。grant 使用服务端密钥做 HMAC-SHA256 签名，绑定单个分享 ID，1 小时后失效（或链接撤销/过期时一并失效），不能用于其他分享。
3. 密码错误返回 `401` 错误码 `invalid_password`；空密码返回 `400`；对无密码链接调用解锁返回 `400` 错误码 `password_not_required`。
4. 解锁失败按客户端 IP 限流（与登录同类的独立限流器）：同一 IP 连续失败 5 次后被封锁 15 分钟，期间返回 `429` 和 `Retry-After`。

公开分析查询参数：`startAt`/`endAt`（Unix 毫秒，默认最近 24 小时，要求 `endAt > startAt`，范围最多 5 年）、`unit`（`hour`/`day`/`week`/`month`）、`compare=prev|yoy`、`search`（最多 200 个字符）。分享保存的筛选条件始终按保存的 `match` 生效；调用方传入的 `filter` 或 `match` 参数会被直接拒绝（`400`，`filter is fixed by the share link` / `match is fixed by the share link`），无法扩大范围；非法 `compare` 返回 `400`。分桶按站点时区计算。

响应结构与 §3.1–§3.3 的聚合结构一致（`compare=prev|yoy` 遵循 §3.1 的对比窗口规则）。公开 `metrics` 只接受聚合维度类型（`path`、`entry`、`exit`、`referrer`、`channel`、`country`、`region`、`city`、`browser`、`os`、`device`、`screen`、`language`、`hostname`、`event`、`tag`、`utm_*`、`gclid`、`fbclid`、`msclkid`、`ttclid`、`li_fat_id` 与 `twclid`），`limit` 范围 1–100，`offset >= 0`；未知类型或越界分页返回 `400`。响应只包含聚合值、计数与访客数，不包含事件/会话明细、`sessionId`、`props`、IP 信息或导出；公开前缀不提供 `visitors`、`ai`、`properties`、`properties/analysis` 等扩展端点。成功公开访问会更新链接的 `last_used_at`（每个链接每分钟最多写入一次；首次使用必定记录）。

## 7. 缓存与性能

- `stats` / `pageviews` / `metrics` / `vitals` / `overview` / `ai` / `properties/analysis` 的 200 响应在内存中缓存 **30 秒**，key 为完整路径 + 查询串。站点创建/修改/删除/重置与单会话删除会清空缓存，其它写入不会主动失效。
- `events` / `sessions` / `visitors` / `realtime` / `export` / `export/aggregate` 不缓存（访客档案包含跨会话明细与分页，始终读取最新数据）。
- `events` 和 `sessions` 的游标页使用 keyset（`nextCursor` / `cursor`）而不是 `OFFSET`；`page` 继续作为旧的 offset 兼容模式。在 100 万事件 / 365 天的基准数据上运行 `make bench-large`：事件首页约 56 ms，keyset 深页约 53 ms，同样深度的旧 `offset` 页约 125 ms。此规模下会话列表对全范围事件的聚合占主导（keyset 与 offset 均约 1.6 s），游标主要省去额外的 offset 扫描。
- EXPLAIN QUERY PLAN 回归测试断言两种游标列表查询都使用 `idx_event_site_time`，且不出现 `SCAN event` / `SCAN session`。
- 目标：30 天范围、1 万事件量级，P95 < 400 ms。


## 8. 仪表盘扩展接口

以下接口未特别说明时均需要管理员会话。实体时间戳返回 Unix 毫秒，分析分桶时间戳与其余 API 保持一致。

### 8.1 保存分段

分段是命名筛选条件集合，可绑定单个站点（`websiteId`）或全局（`websiteId: null`）。

| 方法 | 路径 | 说明 |
|---|---|---|
| `GET` | `/api/segments?websiteId={id}` | 返回站点分段 + 全局分段；省略 `websiteId` 只返回全局分段。 |
| `POST` | `/api/segments` | 请求体 `{"name","websiteId"?,"filters":["field:op:value", ...],"match"?}`，返回 `201`。 |
| `PATCH` | `/api/segments/{segmentId}` | 局部更新 `{"name"?,"filters"?,"match"?}`，至少提供一项。 |
| `DELETE` | `/api/segments/{segmentId}` | 返回 `204`。 |

筛选条件语法与分享链接相同（最多 10 条），`match` 为 `all`（默认）或 `any`，非法值返回 `400`；旧分段默认 `all`。同一作用域内分段名称大小写不敏感唯一，重复返回 `409`；非法名称、筛选或 `match` 返回 `400`。

### 8.2 事件注释与趋势对比

`GET /api/websites/{id}/pageviews` 与 overview 的 `pageviews` 字段支持 `compare=prev|yoy`；返回的 `comparison` 是同一对比窗口的 `SeriesResult`（与 `stats` 使用相同的 §3.1 对比规则），因此趋势图叠加与 KPI 对比描述相同的两个窗口。非法 `compare` 返回 `400`。

注释接口：

| 方法 | 路径 | 说明 |
|---|---|---|
| `GET` | `/api/websites/{id}/annotations` | 可选 `startAt`/`endAt`（毫秒）；两者都不传返回全部。只读 API 令牌也可读取。 |
| `POST` | `/api/websites/{id}/annotations` | 请求体 `{"title","description"?,"category"?,"at"}`；`category` 为 `deployment`、`release`、`marketing` 或 `other`，`at` 为 Unix 毫秒。返回 `201`。 |
| `PATCH` | `/api/websites/{id}/annotations/{annotationId}` | 局部更新标题/说明/类型/时间。 |
| `DELETE` | `/api/websites/{id}/annotations/{annotationId}` | 返回 `204`。 |

分享链接默认隐藏注释。创建时可传 `includeAnnotations: true`；对有效分享调用 `PATCH /api/websites/{id}/shares/{shareId}` 并传 `{"includeAnnotations": true|false}` 可切换。公开元数据包含 `includeAnnotations`。只有开启后，`GET /api/public/share/{token}/annotations`（grant 规则与时间范围参数同其他公开接口）才返回注释，否则返回 `403`，错误码 `annotations_disabled`。

### 8.3 Webhook 通知

通过 `/api/settings/webhooks` 管理出站 Webhook：

| 方法 | 路径 | 说明 |
|---|---|---|
| `GET` | `/api/settings/webhooks` | 列出端点；绝不返回密钥（只返回 `hasSecret`）。 |
| `POST` | `/api/settings/webhooks` | 请求体 `{"name","url","secret"?,"events":[...],"enabled"?,"maxRetries"?,"timeoutSeconds"?}`；省略 `secret` 时生成 64 位十六进制密钥，响应一次性返回 `secret`。 |
| `PATCH` | `/api/settings/webhooks/{id}` | 局部更新名称、URL、事件、启用状态、maxRetries（0–5）、timeoutSeconds（1–60）。 |
| `DELETE` | `/api/settings/webhooks/{id}` | 返回 `204`。 |
| `POST` | `/api/settings/webhooks/{id}/rotate-secret` | 一次性返回新 `secret`。 |
| `POST` | `/api/settings/webhooks/{id}/test` | 仅尝试一次发送测试事件，返回 `{ok,statusCode,attempts,error,durationMs}`。 |

可订阅事件：`summary.daily`、`summary.weekly`、`alert.write_failure`、`alert.geoip_failure`、`alert.disk`、`alert.database`、`traffic.spike`。事件信封为 `{"id","type","createdAt","version":1,"data":...}`，不包含 IP 或会话明细；摘要包含各站点总计与热门页面。

请求头包含 `X-Trickle-Event`、`X-Trickle-Delivery`、`X-Trickle-Timestamp`（Unix 秒）与 `X-Trickle-Signature`。校验算法：

```text
signature = "sha256=" + hex(HMAC-SHA256(secret, timestamp + "." + raw_body))
```

失败按 `maxRetries` 重试（退避 2s、10s、60s），每次尝试使用 `timeoutSeconds` 超时；不跟随重定向。投递日志会脱敏 URL 查询串、密钥与凭据。内置轻量调度器按站点时区生成每日/每周摘要、检查磁盘与数据库健康并检测流量突增，无需外部队列或 worker。

### 8.4 浏览器错误监控

默认关闭。设置 `TRICKLE_ERRORS_ENABLED=true` 开启；保留期通过 `TRICKLE_ERROR_RETENTION_DAYS` 单独设置（默认 30，`0` 关闭错误清理）。关闭时 `type=error` 采集请求保持历史 no-op 响应，错误列表返回空结果（各数组为空，含 `environments: []`），详情和状态更新端点返回 `404`。

开启后采集器接受 tracker 错误载荷（`type:"error"`），写入 `error_event`，按站点每分钟限流（默认 60 条），按 `eventId`（或派生键）对重试去重，并限制字段长度（name 100、message 500、stack 8000、page 500、release 100、environment 50，最多 20 个 tag）。服务端与 tracker 都会清理邮箱、JWT、Bearer 令牌、密钥类键值、URL 查询串与卡号样式数字。错误按指纹分组：优先使用显式 tracker 指纹，否则由 name/message/首帧堆栈/页面/release/environment 计算。

每个 `(website_id, fingerprint)` 在 `error_issue` 表中最多有一行处置状态：`unresolved`（默认）、`resolved` 或 `ignored`。迁移会为已有 fingerprint 回填 `unresolved`；新事件只为新的 fingerprint 创建 `unresolved` 记录，不会改写已有 `resolved`/`ignored` 状态。状态只影响问题列表的筛选与展示，不停止采集，也不阻止新事件归入该问题；新发生的事件不会自动重开或改写状态。错误保留清理删除事件后，会一并移除已无任何事件引用的 `error_issue` 行，之后相同 fingerprint 再次出现时按新的 `unresolved` 问题处理。

| 方法 | 路径 | 说明 |
|---|---|---|
| `GET` | `/api/websites/{id}/errors` | 查询参数 `startAt`/`endAt`/`unit`，可选 `fingerprint`、`release`、`page`、`browser`、`environment`、`status`、`search`、`limit`（1–100）、`offset`，可自由组合。`status` 为 `unresolved`、`resolved` 或 `ignored`（区分大小写，非法值返回 `400`）。返回总计、指纹分组（`groups[].status` 为当前状态）、趋势序列，以及 `releases`/`pages`/`browsers`/`environments` 分布数组（每项 `{value,count,sessions}`）。 |
| `GET` | `/api/websites/{id}/errors/{fingerprint}` | 返回分组（含当前 `status`）、趋势与最多 50 条最近发生记录（含 `sessionId`、脱敏后堆栈与标签）。 |
| `PATCH` | `/api/websites/{id}/errors/{fingerprint}` | 设置问题处置状态。请求体 `{"status":"unresolved|resolved|ignored"}`；成功返回 `200 {"fingerprint","status","updatedAt"}`，`updatedAt` 为 Unix 毫秒。需要管理员会话，只读 API 令牌不可写。 |

`PATCH` 请求体非法、`status` 缺失或不在允许值内（区分大小写）时返回 `400`；站点不存在或已软删除、错误监控关闭、fingerprint 没有任何错误事件、fingerprint 为空或超过 128 字节时返回 `404`。只读 API 令牌仍可读取上面的 `GET` 端点。

### 8.5 流量过滤规则

按 IP/CIDR、路径前缀、国家或 User-Agent 子串排除或保留流量。站点规则只影响所属站点；全局规则（`websiteId: null`）影响所有站点。启用的规则按优先级从高到低匹配；同优先级时站点规则先于全局规则，首个命中规则的动作生效（`exclude` 丢弃采集，`include` 保留）。被排除的请求仍得到正常的 `200` no-op 采集响应，但不写入事件。

| 方法 | 路径 | 说明 |
|---|---|---|
| `GET` | `/api/filter-rules?websiteId={id}` | 返回站点 + 全局规则；省略 `websiteId` 返回全部规则。 |
| `POST` | `/api/filter-rules` | 请求体 `{"websiteId"?,"name","type","value","action"?,"priority"?,"enabled"?}`；`type` 为 `ip`、`path_prefix`、`country` 或 `user_agent`；priority 范围 -10000..10000。返回 `201`。 |
| `PATCH` | `/api/filter-rules/{ruleId}` | 局部更新。 |
| `DELETE` | `/api/filter-rules/{ruleId}` | 返回 `204`。 |
| `POST` | `/api/filter-rules/preview` | 请求体 `{"websiteId","type","value","action"?,"startAt"?,"endAt"?}`，返回 `{supported,matched,reason,startAt,endAt}`。路径前缀与国家规则可统计历史命中事件数；IP/CIDR 与 User-Agent 规则因不存储原始 IP/UA 而返回 `supported:false`。 |

规则增删改会立即清空采集器的规则缓存。
