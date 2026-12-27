# 埋点

**简体中文** · [English](../en/tracking.md)

Trickle 在 `/script.js` 提供 vendored Umami v3.5.1 tracker。在需要统计的页面加入一个 script 标签即可：

```html
<script defer src="https://analytics.example.com/script.js"></script>
```

把 `analytics.example.com` 换成你的 Trickle 公网地址。除非设置了 `data-host-url`，tracker 会向同源的 `/api/send` 发送事件。

## 站点 ID 与域名

告诉 Trickle 事件属于哪个站点有两种方式。

### 方式 A：按域名识别（脚本里不写 ID）

1. 在仪表盘中新建站点。
2. 把站点的**域名**设为页面 hostname，例如 `example.com`。
3. 使用上面的普通 script 标签。

`payload.website` 为空时，服务端会从 `payload.url` 取 hostname（取不到则用 `payload.hostname`），再匹配站点的 `domain` 字段。

域名匹配规则：

- 忽略协议、端口、路径、查询串、结尾的点和开头的 `www.`。`example.com` 也会匹配 `https://www.example.com/path`。
- 一个站点可以填多个域名，用逗号、分号或空白分隔：`example.com, shop.example.net`。
- `*.example.com` 和 `.example.com` 是通配符，匹配根域名和任意子域名；精确域名**不**匹配子域名。
- 多个站点匹配同一个 hostname 时，创建时间最早的站点优先。一个域名下多个站点时请使用 `data-website-id`。
- 域名索引缓存 60 秒；站点创建、修改、删除后立即失效。
- 没有匹配时返回 `400 website not found`，tracker 会静默丢弃该事件。

### 方式 B：显式指定站点 ID

在仪表盘复制站点 UUID，加入 script 标签：

```html
<script defer src="https://analytics.example.com/script.js"
        data-website-id="6d1c2b3a-0000-0000-0000-000000000000"></script>
```

ID 的优先级高于域名匹配。多个站点共用 hostname，或反向代理改写了页面 URL 时，这是最可靠的方式。

## 单页应用（SPA）

tracker 会 hook `history.pushState`、`history.replaceState` 和 `popstate`，正常的 SPA 路由切换不需要额外代码。路由变化后等待 300 ms，再以新 URL 发送页面浏览，并把上一个已记录的 URL 作为站内来源路径。300 ms 内连续切换只记录最后一次；切回上一次已记录的页面不会重复计数。页面隐藏或离开时，尚未发出的页面浏览会立即补发；从浏览器 bfcache 恢复时会重新记录一次页面浏览。

只改变 hash 的 `popstate` 会被忽略。如果路由使用 hash 模式，并且希望把每个 hash 当成独立页面，可以手动调用 `window.umami.track()`，或使用自定义事件。

## 来源归因

每次访问（30 分钟无活动后开启新访问）的第一个外部来源会作为该访问的来源。之后站内跳转、SPA 路由切换虽然不再携带外部 referrer，概览的来源维度、渠道分类、筛选条件、事件列表和导出仍使用进入时的来源。直接访问、书签、地址栏、来源站设置了 `Referrer-Policy: no-referrer` 等没有外部 referrer 的访问仍记为 `(direct)`。

## 自定义事件

### 声明式点击事件

在元素上添加 `data-umami-event`。任意 `data-umami-event-*` 属性都会成为事件属性：

```html
<button
  data-umami-event="signup"
  data-umami-event-plan="pro"
  data-umami-event-source="pricing">
  开始免费试用
</button>
```

事件名为 `signup`，属性为 `plan=pro`、`source=pricing`。对于同源跳转，tracker 会短暂延迟导航，确保事件发出。

### JavaScript API

```js
// 带属性的自定义事件
window.umami.track('checkout_started', { plan: 'pro', currency: 'USD' })

// 给后续事件关联业务侧 ID
window.umami.identify('user-1234')

// 手动发送一次页面浏览（虚拟路由）
window.umami.track()
```

`identify` 不会创建仪表盘用户，只是把 distinct ID 写入会话载荷。

### 事件数据限制

`umami.track(name, data)`、`umami.identify` 的 `data` 以及声明式点击的 `data-umami-event-*` 属性会在发送前自动规范化：

- 数字最多保留 4 位小数；
- 字符串最多 500 个字符；
- 数组会序列化为 JSON 字符串并截断到 500 个字符；
- 对象每个最多保留 50 个属性，嵌套最多 32 层；循环引用写为 `[Circular]`；
- 整个 `data` 序列化后最多 8 KB，超出时按属性顺序从后往前丢弃。

## Core Web Vitals

在 script 标签上设置 `data-performance="true"` 即可采集 Core Web Vitals：

```html
<script defer src="https://analytics.example.com/script.js"
        data-performance="true"></script>
```

页面隐藏、离开或页面打开约 10 秒后，tracker 会在观测到至少一个指标时发送一条独立的 `performance` 事件，携带观测到的 `lcp`、`inp`、`cls`、`fcp`、`ttfb`。LCP、INP、FCP、TTFB 的单位是毫秒，CLS 无量纲；浏览器未上报的指标会省略，而不是发送 0；一个指标都没有时不会发送空事件。性能事件不包含页面停留时长。

仪表盘的**性能**页面会按页面、设备、浏览器聚合这些样本，给出 p75 与 Core Web Vitals 分级。默认只有样本数不少于 5 的页面会出现在页面分组中；样本不足 5 的指标会标记提示，避免根据单次访问误判。

## Tracker 参数

所有参数都写在 script 标签上，或者在使用 `window.umamiConfig` 手动初始化时作为字段传入。

| 属性 | 默认值 | 说明 |
|---|---|---|
| `data-website-id` | 空 | 站点 UUID；优先于域名匹配。 |
| `data-host-url` | 脚本所在源 | 接收 `/api/send` 的源；脚本放在 CDN 时使用。 |
| `data-domains` | 空 | 允许统计的 hostname，逗号分隔，**精确匹配**。 |
| `data-auto-pageview` | `true` | 设为 `false` 关闭自动页面浏览。 |
| `data-auto-track` | `true` | 设为 `false` 关闭声明式点击事件。 |
| `data-do-not-track` | `false` | 设为 `true` 时，浏览器发送 DNT 就跳过统计。 |
| `data-exclude-search` | `false` | 设为 `true` 从统计 URL 中去掉查询串。 |
| `data-exclude-hash` | `false` | 设为 `true` 从统计 URL 中去掉 fragment。 |
| `data-performance` | `false` | 设为 `true` 采集 Core Web Vitals。 |
| `data-errors` | `false` | 设为 `true` 上报浏览器异常；服务端还需设置 `TRICKLE_ERRORS_ENABLED=true`。 |
| `data-tag` | 空 | 附加到事件上的标签。 |
| `data-before-send` | 空 | 发送前可修改或丢弃载荷的全局函数名。 |
| `data-fetch-credentials` | `omit` | 采集请求的 fetch credentials 模式。 |

脚本放 CDN、同时限制域名的示例：

```html
<script defer
  src="https://cdn.example.com/script.js"
  data-host-url="https://analytics.example.com"
  data-domains="example.com,www.example.com"
  data-performance="true"></script>
```

`data-domains` 由浏览器执行，使用精确 hostname 比较。服务端的域名匹配更宽松（支持通配符），两者相互独立。

`data-auto-track`（声明式点击）、`data-auto-pageview`（自动页面浏览）和 `data-performance`（性能采集）三个开关相互独立。

### `beforeSend`

```html
<script>
  window.trickleBeforeSend = function (type, payload) {
    if (payload.url && payload.url.includes('/private')) return null
    return payload
  }
</script>
<script defer src="https://analytics.example.com/script.js"
        data-before-send="trickleBeforeSend"></script>
```

返回 `null` 丢弃事件；也可以返回 Promise。

## 隐私边界与查询串

Tracker 发送的页面地址取自 `location.href`。默认情况下（`TRICKLE_QUERY_PARAMS=all`），服务端会把完整查询串保存到事件的 `url_query`，并在仪表盘事件列表/详情、API 和 CSV 导出中展示。查询串可能包含密码重置 token、OAuth `code`、登录或邀请令牌、邮件跟踪参数等，不应原样长期保存。Trickle 的隐私边界如下：

- **服务端策略（推荐）**：设置 `TRICKLE_QUERY_PARAMS=redact` 把常见敏感参数的值替换为 `redacted`，或设为 `strip` 完全丢弃查询串；也可以用 `TRICKLE_QUERY_PARAM_ALLOWLIST` 只保留分析所需参数，例如 `utm_source,utm_medium,utm_campaign,page`。策略在入库前生效，因此数据库、仪表盘、API 和导出都看不到被遮蔽或丢弃的值。组合语义见[配置文档](configuration.md)。
- **UTM 仍然可用**：`utm_source`、`utm_medium`、`utm_campaign`、`utm_content`、`utm_term` 归因列始终从原始 URL 解析；`redact` 保留这些参数原文，`strip` 或白名单只会让它们从 `url_query` 中消失，不影响 UTM 统计字段。注意即使在 `strip` 下，`utm_*` 参数的值仍会写入归因列，不要把敏感信息伪装成 UTM 参数。
- **客户端 opt-out（辅助）**：tracker 的 `data-exclude-search="true"` 会在发送前去掉查询串；`beforeSend` 可以改写或丢弃 `payload.url`。客户端处理只能约束使用该脚本的浏览器，无法阻止直接调用公开采集端点的请求，因此不能替代服务端策略。
- **其他字段不由查询串策略覆盖**：`url_path`（包括 hash/fragment）、页面标题、自定义事件属性（`data-umami-event-*` 或 `track()` 的 data）会按发送内容保存；来源地址只保存 hostname 和 path，不保存查询串。不要在标题、路径、hash、自定义属性或 Referer 中放入敏感数据；需要去掉 hash 时可设 `data-exclude-hash="true"`。
- **历史数据不会回填或清理**：修改策略只影响之后采集的事件。已有行的 `url_query`、备份和导出保持原样；如曾采集敏感参数，请在停写后手动清理数据库中的 `url_query` 并更换已泄露的令牌或密码。软删除站点也不会自动删除其事件行。

验证方式：设置 `TRICKLE_QUERY_PARAMS=redact` 后访问 `https://example.com/p?token=secret&utm_source=hn`，在事件详情或 API 中应看到 `token=redacted&utm_source=hn`；`strip` 下 `url_query` 为空，但 UTM 来源仍记为 `hn`。

## 内容安全策略（CSP）

如果网站启用了 CSP，需要允许 tracker 脚本和采集端点：

```text
script-src 'self' https://analytics.example.com;
connect-src 'self' https://analytics.example.com;
```

采集默认使用 `credentials: "omit"`，不依赖 Cookie，因此不需要为统计修改 `cookie` 指令。仪表盘自身使用 HttpOnly 会话 Cookie，通常与页面同源。

## 验证

1. 打开安装了 tracker 的网站。
2. 在浏览器开发者工具中确认 `GET /script.js` 返回 JavaScript，且 `POST /api/send` 返回 `200`。
3. 打开 Trickle 仪表盘的「实时」页面。事件通常 1 秒内出现；统计查询有 30 秒缓存，最多需要等半分钟。
4. 查看 `/api/send` 响应体，应包含 `cache`，通常还有 `sessionId` / `visitId`。

```bash
curl -fsS https://analytics.example.com/healthz
curl -fsS -o /dev/null -w '%{http_code}\n' https://analytics.example.com/script.js
```

## 排查

| 现象 | 可能原因 |
|---|---|
| 返回 `400 website not found` | 没有 `data-website-id`，且页面 hostname 不匹配任何站点域名。 |
| 浏览器里完全没有请求 | 广告拦截、CSP 阻止脚本，或 `data-domains` 不匹配。 |
| 有事件但仪表盘为空 | 选错站点、时间范围不包含事件，或查询缓存尚未过期。 |
| 开启 DNT 后没有数据 | 设置了 `data-do-not-track="true"`；不想要此行为就去掉。 |
| SPA 路由切换没有记录 | 路由只改 hash，或设置了 `data-auto-pageview="false"`。 |
| 所有访客都是代理 IP | `TRICKLE_TRUSTED_PROXIES` 不包含代理地址，或代理没有设置 `X-Forwarded-For`。 |
| localhost 的事件没有记录 | 设置了 `TRICKLE_IGNORE_LOCALHOST=true`。 |

采集失败时 tracker 会保持静默，避免影响宿主页面。排查时请使用浏览器网络面板和服务端日志。
