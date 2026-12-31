# Trickle documentation

Release documentation is available in English and Chinese.

## English

| Document | What it covers |
|---|---|
| [Deployment](en/deployment.md) | Docker Compose, native binaries, reverse proxy, HTTPS, backup/restore, upgrades, data retention, disk space, GeoIP, image tags |
| [Configuration](en/configuration.md) | Every environment variable and CLI flag, first-run behavior, data lifecycle, security |
| [Tracking](en/tracking.md) | Installing the tracker, website IDs vs. domains, SPA pages, custom events, CSP, verification |
| [HTTP API](en/api.md) | Authentication, websites, analytics queries, storage/retention, read-only API tokens and badges, collection endpoints, caching |
| [Migrating from Umami/Plausible](en/migrate-from-umami.md) | Export formats, field mapping, dry-run, dedup, resume, time/retention caveats |

## 中文

| 文档 | 内容 |
|---|---|
| [部署](zh-CN/deployment.md) | Docker Compose、原生二进制、反向代理、HTTPS、备份恢复、升级、数据保留、磁盘空间、GeoIP、镜像标签 |
| [配置](zh-CN/configuration.md) | 全部环境变量与命令行参数、首次启动、数据生命周期、安全建议 |
| [埋点](zh-CN/tracking.md) | 安装 tracker、站点 ID 与域名识别、SPA、自定义事件、CSP、验证 |
| [HTTP API](zh-CN/api.md) | 鉴权、站点、分析查询、存储与保留、只读 API 令牌与徽章、采集端点、缓存 |
| [从 Umami/Plausible 迁移](zh-CN/migrate-from-umami.md) | 导出格式、字段映射、dry-run、去重续传、时间与保留期注意事项 |

## Source layout

```text
cmd/trickle/        entrypoint: config, database, ingest pipeline, HTTP server
internal/store/     SQLite connection, migrations, CRUD, batch writes
internal/collect/   protocol parsing, sessions, cache tokens, UA/bot, GeoIP
internal/ingest/    bounded queue, single writer, batch commits
internal/analytics/ metrics, time buckets, TopN, details, realtime, CSV
internal/retention/ background expired-data cleanup, pause/resume, disk reclaim
internal/importer/  offline Umami/Plausible export importer (dry-run, dedup, resume)
internal/webhook/   signed outbound webhook delivery and summary/alert scheduler
internal/auth/      PBKDF2 passwords, signed cookies, first-run admin
internal/httpapi/   routes, CORS/CSRF, collection and management APIs, SPA
client/             generated thin Go client for the read-only HTTP API
docs/openapi.yaml   OpenAPI 3.1 contract for the read-only HTTP API
migrations/         embedded goose SQL migrations
tracker/            vendored Umami tracker sources and embedded bundle
web/                Vue 3 + Vite dashboard
e2e/                browser end-to-end tests (build tag: e2e)
scripts/dev.mjs     API + Vite development runner
scripts/openapigen/ local OpenAPI-to-Go client generator (separate Go module)
scripts/package-release.sh  Linux/Windows release archive builder
```
