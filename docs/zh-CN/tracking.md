# 埋点

**简体中文** · [English](../en/tracking.md)

Trickle 在 `/script.js` 提供 vendored Umami v3.5.1 tracker。在需要统计的页面加入
一个 script 标签即可：

```html
<script defer src="https://analytics.example.com/script.js"></script>
```

把 `analytics.example.com` 换成你的 Trickle 公网地址。除非设置了
`data-host-url`，tracker 会向同源的 `/api/send` 发送事件。

## 站点 ID 与域名

告诉 Trickle 事件属于哪个站点有两种方式。

### 方式 A：按域名识别（脚本里不写 ID）

1. 在仪表盘中新建站点。
2. 把站点的**域名**设为页面 hostname，例如 `example.com`。
3. 使用上面的普通 script 标签。

`payload.website` 为空时，服务端会从 `payload.url` 取 hostname（取不到则用
`payload.hostname`），再匹配站点的 `domain` 字段。

域名匹配规则：

- 忽略协议、端口、路径、查询串、结尾的点和开头的 `www.`。`example.com` 也会
  匹配 `https://www.example.com/path`。
- 一个站点可以填多个域名，用逗号、分号或空白分隔：
  `example.com, shop.example.net`。
- `*.example.com` 和 `.example.com` 是通配符，匹配根域名和任意子域名；精确
  域名**不**匹配子域名。
- 多个站点匹配同一个 hostname 时，创建时间最早的站点优先。一个域名下多个站点
  时请使用 `data-website-id`。
- 域名索引缓存 60 秒；站点创建、修改、删除后立即失效。
- 没有匹配时返回 `400 website not found`，tracker 会静默丢弃该事件。

### 方式 B：显式指定站点 ID

在仪表盘复制站点 UUID，加入 script 标签：

```html
<script defer src="https://analytics.example.com/script.js"
        data-website-id="6d1c2b3a-0000-0000-0000-000000000000"></script>
```

ID 的优先级高于域名匹配。多个站点共用 hostname，或反向代理改写了页面 URL 时，
这是最可靠的方式。

## 单页应用（SPA）

tracker 会 hook `history.pushState`、`history.replaceState` 和 `popstate`，正常
的 SPA 路由切换不需要额外代码。路由变化后等待 300 ms，再以新 URL 发送页面浏览，
并把上一个 URL 作为来源。

只改变 hash 的 `popstate` 会被忽略。如果路由使用 hash 模式，并且希望把每个
hash 当成独立页面，可以手动调用 `window.umami.track()`，或使用自定义事件。

## 自定义事件

### 声明式点击事件

在元素上添加 `data-umami-event`。任意 `data-umami-event-*` 属性都会成为事件
属性：

```html
<button
  data-umami-event="signup"
  data-umami-event-plan="pro"
  data-umami-event-source="pricing">
  开始免费试用
</button>
```

事件名为 `signup`，属性为 `plan=pro`、`source=pricing`。对于同源跳转，tracker
会短暂延迟导航，确保事件发出。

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

## Tracker 参数

所有参数都写在 script 标签上，或者在使用 `window.umamiConfig` 手动初始化时作为
字段传入。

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
| `data-performance` | `false` | 设为 `true` 采集 Core Web Vitals 和页面停留时长。 |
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

`data-domains` 由浏览器执行，使用精确 hostname 比较。服务端的域名匹配更宽松
（支持通配符），两者相互独立。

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

## 内容安全策略（CSP）

如果网站启用了 CSP，需要允许 tracker 脚本和采集端点：

```text
script-src 'self' https://analytics.example.com;
connect-src 'self' https://analytics.example.com;
```

采集默认使用 `credentials: "omit"`，不依赖 Cookie，因此不需要为统计修改
`cookie` 指令。仪表盘自身使用 HttpOnly 会话 Cookie，通常与页面同源。

## 验证

1. 打开安装了 tracker 的网站。
2. 在浏览器开发者工具中确认 `GET /script.js` 返回 JavaScript，且
   `POST /api/send` 返回 `200`。
3. 打开 Trickle 仪表盘的「实时」页面。事件通常 1 秒内出现；统计查询有 30 秒
   缓存，最多需要等半分钟。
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

采集失败时 tracker 会保持静默，避免影响宿主页面。排查时请使用浏览器网络面板和
服务端日志。
