# 从 Umami / Plausible 迁移历史数据

Trickle 提供一个离线导入工具，用于导入事件级导出文件。它不会主动访问远程
API，不要求 Trickle 服务处于运行状态，也可以先在数据库副本上验证。

> 建议：首次导入前先执行 `trickle -backup backup.db`（或停止服务）备份数据库。
> 导入会使用与运行中服务相同的 SQLite 写连接；非常大的历史导入建议先停止服务。

## 支持的输入

### Umami JSON 导出

导入器接受包含以下数组的 JSON 对象（snake_case 与 camelCase 字段名都支持）：

```json
{
  "websites": [
    {"id": "u1", "name": "Example", "domain": "example.com", "timezone": "Asia/Shanghai"}
  ],
  "sessions": [
    {
      "session_id": "s1", "website_id": "u1", "browser": "Chrome",
      "os": "Windows", "device": "desktop", "screen": "1920x1080",
      "language": "zh-CN", "country": "CN", "region": "Beijing",
      "city": "Beijing", "created_at": 1700000000
    }
  ],
  "events": [
    {
      "event_id": 101, "website_id": "u1", "session_id": "s1", "visit_id": "v1",
      "created_at": 1700000000, "url_path": "/pricing", "url_query": "plan=pro",
      "page_title": "Pricing", "hostname": "example.com",
      "referrer_domain": "google.com", "referrer_path": "/search",
      "utm_source": "news", "utm_medium": "email", "utm_campaign": "launch",
      "event_name": "", "event_type": 1, "props": {"plan": "pro"}
    }
  ],
  "event_data": [
    {"event_id": 101, "data_key": "source", "data_value": "hero"}
  ],
  "session_data": [
    {"session_id": "s1", "data_key": "tier", "data_value": "pro"}
  ]
}
```

也支持每行一个事件对象的 JSON Lines（`.jsonl` / `.ndjson`）以及多行 JSON
事件数组。自托管 Umami 的 PostgreSQL 可以用 `psql` 导出各表，再用 `jq` 组合：

```bash
DB="postgres://umami:password@localhost:5432/umami"
psql "$DB" -Atc "SELECT json_agg(row_to_json(t)) FROM (SELECT id, name, domain, timezone FROM website) t" > websites.json
psql "$DB" -Atc "SELECT json_agg(row_to_json(t)) FROM (SELECT session_id, website_id, browser, os, device, screen, language, country, region, city, distinct_id, created_at FROM session) t" > sessions.json
psql "$DB" -Atc "SELECT json_agg(row_to_json(t)) FROM (SELECT event_id, website_id, session_id, visit_id, created_at, url_path, url_query, page_title, hostname, referrer_path, referrer_domain, utm_source, utm_medium, utm_campaign, utm_content, utm_term, event_name, event_type, tag FROM website_event) t" > events.json
psql "$DB" -Atc "SELECT json_agg(row_to_json(t)) FROM (SELECT event_id, data_key, data_value FROM event_data) t" > event_data.json
psql "$DB" -Atc "SELECT json_agg(row_to_json(t)) FROM (SELECT session_id, data_key, data_value FROM session_data) t" > session_data.json
jq -n --slurpfile websites websites.json --slurpfile sessions sessions.json \
  --slurpfile events events.json --slurpfile event_data event_data.json \
  --slurpfile session_data session_data.json \
  '{websites: $websites[0], sessions: $sessions[0], events: $events[0], event_data: $event_data[0], session_data: $session_data[0]}' \
  > umami-export.json
```

不同 Umami 版本的表名/列名可能略有差异；请将列别名为上面示例中的字段名。
空数组也可以正常导入。

### Plausible CSV 或 JSON Lines 导出

请使用事件级原始导出（`timestamp`、`site_id` 或域名、`event_name`、`path`、
`referrer`、UTM 字段、`session_id`/`visitor_id`、浏览器/系统/设备、国家、
`event_props`）。CSV 与每行一个对象的 JSONL 都支持。Plausible Stats API 返回的是
聚合数据，无法还原成事件，只能导入原始事件导出。

```bash
./trickle -db data.db -import plausible-export.csv -import-format plausible -import-dry-run
```

## 字段映射规则

- **站点：** 按源站点 ID、域名与名称匹配 Trickle 中已有站点（ID、按 tracker
  规则规范化的主机名，或名称）。缺少的站点会根据导出元数据自动创建；如果只有
  主机名，则用主机名同时作为名称和域名。可以用 `-import-website <站点ID>`
  把全部记录强制导入某个已存在的 Trickle 站点。dry-run 会列出将要创建的站点。
- **会话：** 源 `session_id` 会映射为确定性的 Trickle 会话 ID。没有独立会话行时，
  浏览器/系统/设备/国家等属性从事件行读取，会话时间取事件时间。没有会话 ID 时
  使用稳定的行号派生 ID，并产生 `missing_session_id` 警告。
- **事件：** 页面浏览、自定义事件、标签、UTM、来源、主机名、属性（`props` 与
  `event_data` 合并）以及 Core Web Vitals 字段（`lcp`、`inp`、`cls`、`fcp`、
  `ttfb`）都会映射。Umami `event_type` 1–5 映射为 Trickle 事件类型；事件名为空
  视为页面浏览，非空视为自定义事件，`pageview`/`page_view` 也按页面浏览处理。
  缺少 `visit_id` 时回退为会话 ID，使该会话的事件归入同一次访问。
- **时间：** 接受 Unix 秒、毫秒（>= 1e11）、微秒（>= 1e14）、纳秒（>= 1e17）以及
  ISO-8601/RFC3339 字符串，统一存为 UTC Unix 秒。没有时区偏移的字符串按 UTC 解析。
  分析分桶与仪表盘日期随后按映射后的 Trickle 站点时区计算；导出中的时区只在创建
  新站点时使用，已有站点保持自己的时区配置。
- **去重：** 每个导入事件生成稳定的 `source_key`（优先 Umami `event_id`、
  Plausible/其他 `event_id`，否则使用源行键）。`(website_id, source_key)` 上的
  唯一索引让重复导入保持幂等。Umami `event_data` 合并进对应事件的 `props`，
  `session_data` 合并进会话 `props`。
- **无法映射的字段：** 原始 IP、原始 User-Agent、超出 `distinct_id` 的用户/访客
  标识、`revenue`/`currency` 以及其他未列出的字段不会导入。未知字段产生
  `unmapped_field` 警告；缺失或非法时间戳、非法事件类型会产生
  `missing_timestamp`/`invalid_timestamp`/`invalid_event_type` 警告并跳过该条记录。

## 命令

```bash
# 1. 只预览，不写入（可先在副本或线上数据库运行）。
./trickle -db data.db -import umami-export.json -import-dry-run
./trickle -db data.db -import umami-export.json -import-dry-run -json

# 2. 正式导入。未指定 -import-website 时，缺失站点会自动创建。
./trickle -db data.db -import umami-export.json
./trickle -db data.db -import plausible-export.csv -import-format plausible
./trickle -db data.db -import umami-export.json -import-website <站点ID>

# 3. 导入被中断后重新运行同一命令：数据库中的检查点会从上次提交的批次之后继续。
#    使用 -import-restart 可以忽略检查点从文件开头重新扫描，去重仍会阻止重复写入。
./trickle -db data.db -import umami-export.json -import-restart
```

dry-run 会报告：识别出的格式、匹配到及将要创建的站点数、唯一会话数、已处理事件数、
新增与重复事件数、跳过记录数、检查点续传位置，以及带计数的聚合警告。`-json`
输出相同字段的 JSON。

## 时间与保留期注意事项

- 导入事件保留原始 `created_at`，不会改写成导入时间；因此日期范围图表与导出反映
  原始历史时间。
- 保留期按 `created_at` 计算。如果启用了 `TRICKLE_RETENTION_DAYS`，早于保留窗口
  的历史事件可能在导入后下一次清理时立即被删除。建议导入旧历史前临时调大保留天数
  （或设为 `0`），导入完成后再恢复原策略。
- 去重与检查点依赖源文件路径、大小、修改时间以及事件 source key。把同一文件复制到
  其他路径会生成新检查点，但事件 ID 仍会去重。如果替换了内容不同的文件，请加
  `-import-restart` 以处理变化后的记录。
- 导入不会改写已有事件或站点，只会补建/写入缺失的数据。正式写入前请先检查 dry-run
  警告。

## 验证步骤

1. 先运行 `-import-dry-run`，处理意外的 `unmapped_website`、
   `missing_timestamp`、`invalid_event_type` 或 `unmapped_field` 警告。
2. 正式导入，确认 `events_inserted` 符合预期。
3. 再次运行同一文件（或加 `-import-restart`），确认 `events_inserted` 为 0 且
   重复事件被正确统计。
4. 打开站点仪表盘：对照源工具的页面浏览/会话总数与日期范围，检查 UTM、自定义事件名
   与属性，并确认站点时区下的展示正确。
5. 如果启用了保留期，确认历史事件在下一次清理后仍然保留（按需调整
   `TRICKLE_RETENTION_DAYS`）。

