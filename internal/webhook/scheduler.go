package webhook

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/store"
)

// Start runs the periodic scheduler until ctx is canceled. It performs one
// check immediately, then repeats at SchedulerInterval.
func (m *Manager) Start(ctx context.Context) {
	if m == nil {
		return
	}
	go func() {
		m.CheckOnce(ctx)
		ticker := time.NewTicker(m.opts.SchedulerInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.CheckOnce(ctx)
			}
		}
	}()
}

// CheckOnce runs one summary, traffic-spike and infrastructure alert pass. It
// is exported so tests and operators can trigger the same logic on demand.
func (m *Manager) CheckOnce(ctx context.Context) {
	if m == nil {
		return
	}
	hooks, err := m.st.ListEnabledWebhooks(ctx)
	if err != nil {
		m.log.Warn("webhook scheduler: list hooks", "err", sanitizeError(err, "", ""))
		return
	}
	if len(hooks) == 0 {
		return
	}
	subscribed := func(eventType string) bool {
		for i := range hooks {
			if hookSubscribes(&hooks[i], eventType) {
				return true
			}
		}
		return false
	}
	now := m.now()

	if subscribed(EventSummaryDaily) || subscribed(EventSummaryWeekly) {
		m.checkSummaries(ctx, now, subscribed)
	}
	if subscribed(EventTrafficSpike) {
		m.checkTrafficSpikes(ctx, now)
	}
	if subscribed(EventAlertDisk) {
		m.checkDisk(now)
	}
	if subscribed(EventAlertDatabase) {
		m.checkDatabase(ctx, now)
	}
}

func (m *Manager) checkSummaries(ctx context.Context, now time.Time, subscribed func(string) bool) {
	sites, err := m.st.ListWebsites(ctx)
	if err != nil {
		m.log.Warn("webhook scheduler: list websites", "err", sanitizeError(err, "", ""))
		return
	}
	for i := range sites {
		site := &sites[i]
		loc, err := analytics.Location(site.Timezone)
		if err != nil {
			continue
		}
		local := now.In(loc)
		if subscribed(EventSummaryDaily) {
			key := "webhook.summary.daily." + site.ID
			todayKey := local.Format("2006-01-02")
			if m.lastSetting(ctx, key) != todayKey {
				start := time.Date(local.Year(), local.Month(), local.Day()-1, 0, 0, 0, 0, loc)
				end := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
				data, err := m.siteSummary(ctx, site, "day", start, end, loc)
				if err != nil {
					m.log.Warn("webhook scheduler: daily summary", "website", site.ID, "err", sanitizeError(err, "", ""))
				} else {
					m.Emit(ctx, EventSummaryDaily, data)
					m.setSetting(ctx, key, todayKey)
				}
			}
		}
		if subscribed(EventSummaryWeekly) {
			key := "webhook.summary.weekly." + site.ID
			back := (int(local.Weekday()) + 6) % 7
			weekStart := time.Date(local.Year(), local.Month(), local.Day()-back, 0, 0, 0, 0, loc)
			weekKey := weekStart.Format("2006-01-02")
			if m.lastSetting(ctx, key) != weekKey {
				start := time.Date(weekStart.Year(), weekStart.Month(), weekStart.Day()-7, 0, 0, 0, 0, loc)
				data, err := m.siteSummary(ctx, site, "week", start, weekStart, loc)
				if err != nil {
					m.log.Warn("webhook scheduler: weekly summary", "website", site.ID, "err", sanitizeError(err, "", ""))
				} else {
					m.Emit(ctx, EventSummaryWeekly, data)
					m.setSetting(ctx, key, weekKey)
				}
			}
		}
	}
}

type siteSummaryData struct {
	Period      string                  `json:"period"`
	WebsiteID   string                  `json:"websiteId"`
	WebsiteName string                  `json:"websiteName"`
	Timezone    string                  `json:"timezone"`
	StartAt     int64                   `json:"startAt"`
	EndAt       int64                   `json:"endAt"`
	Pageviews   int64                   `json:"pageviews"`
	Visitors    int64                   `json:"visitors"`
	Visits      int64                   `json:"visits"`
	Bounces     int64                   `json:"bounces"`
	TotalTime   int64                   `json:"totaltime"`
	TopPages    []analytics.MetricValue `json:"topPages"`
}

func (m *Manager) siteSummary(ctx context.Context, site *store.Website, period string, start, end time.Time, loc *time.Location) (siteSummaryData, error) {
	q := analytics.Query{
		WebsiteID: site.ID,
		Start:     start.Unix(),
		End:       end.Unix(),
		Loc:       loc,
	}
	stats, err := m.an.Stats(ctx, q, false)
	if err != nil {
		return siteSummaryData{}, err
	}
	pages, err := m.an.Metrics(ctx, q, analytics.MetricsQuery{Type: "path", Limit: 5})
	if err != nil {
		// A failed top-pages query should not suppress the totals summary.
		m.log.Warn("webhook scheduler: top pages", "website", site.ID, "err", sanitizeError(err, "", ""))
		pages = []analytics.MetricValue{}
	}
	if pages == nil {
		pages = []analytics.MetricValue{}
	}
	return siteSummaryData{
		Period:      period,
		WebsiteID:   site.ID,
		WebsiteName: site.Name,
		Timezone:    site.Timezone,
		StartAt:     start.UnixMilli(),
		EndAt:       end.UnixMilli(),
		Pageviews:   stats.Pageviews,
		Visitors:    stats.Visitors,
		Visits:      stats.Visits,
		Bounces:     stats.Bounces,
		TotalTime:   stats.TotalTime,
		TopPages:    pages,
	}, nil
}

func (m *Manager) checkTrafficSpikes(ctx context.Context, now time.Time) {
	sites, err := m.st.ListWebsites(ctx)
	if err != nil {
		return
	}
	window := m.opts.SpikeWindow
	for i := range sites {
		site := &sites[i]
		loc, err := analytics.Location(site.Timezone)
		if err != nil {
			continue
		}
		currentQ := analytics.Query{
			WebsiteID: site.ID,
			Start:     now.Add(-window).Unix(),
			End:       now.Unix(),
			Loc:       loc,
		}
		previousQ := currentQ
		previousQ.Start = now.Add(-2 * window).Unix()
		previousQ.End = now.Add(-window).Unix()
		current, err := m.an.Stats(ctx, currentQ, false)
		if err != nil {
			continue
		}
		previous, err := m.an.Stats(ctx, previousQ, false)
		if err != nil {
			continue
		}
		if current.Pageviews < m.opts.SpikeMinPageviews {
			continue
		}
		threshold := m.opts.SpikeFactor * math.Max(float64(previous.Pageviews), 1)
		if float64(current.Pageviews) < threshold {
			continue
		}
		if !m.cooledDown("spike:"+site.ID, now, m.opts.SpikeCooldown) {
			continue
		}
		m.Emit(ctx, EventTrafficSpike, map[string]any{
			"websiteId":         site.ID,
			"websiteName":       site.Name,
			"windowSeconds":     int64(window / time.Second),
			"currentPageviews":  current.Pageviews,
			"previousPageviews": previous.Pageviews,
			"currentVisitors":   current.Visitors,
			"previousVisitors":  previous.Visitors,
		})
	}
}

func (m *Manager) checkDisk(now time.Time) {
	path := m.st.Path()
	if path == "" {
		return
	}
	dir := filepath.Dir(path)
	usedPercent, freeBytes, totalBytes, err := diskUsage(dir)
	if err != nil {
		return
	}
	if totalBytes == 0 {
		return
	}
	if usedPercent < m.opts.DiskUsedPercent && int64(freeBytes) >= m.opts.DiskMinFreeBytes {
		return
	}
	if !m.cooledDown("disk", now, m.opts.AlertCooldown) {
		return
	}
	m.Emit(context.Background(), EventAlertDisk, map[string]any{
		"usedPercent": math.Round(usedPercent*10) / 10,
		"freeBytes":   int64(freeBytes),
		"totalBytes":  int64(totalBytes),
	})
}

func (m *Manager) checkDatabase(ctx context.Context, now time.Time) {
	if !m.cooledDown("database", now, m.opts.AlertCooldown) {
		return
	}
	var problems []string
	if err := m.st.Ping(ctx); err != nil {
		problems = append(problems, "ping failed")
	}
	if _, err := m.st.StorageStats(ctx); err != nil {
		problems = append(problems, "storage stats failed")
	}
	if len(problems) == 0 {
		return
	}
	m.Emit(ctx, EventAlertDatabase, map[string]any{
		"message": strings.Join(problems, "; "),
	})
}

func (m *Manager) lastSetting(ctx context.Context, key string) string {
	value, err := m.st.GetSetting(ctx, key)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			m.log.Warn("webhook scheduler: read setting", "key", key, "err", sanitizeError(err, "", ""))
		}
		return ""
	}
	return value
}

func (m *Manager) setSetting(ctx context.Context, key, value string) {
	if err := m.st.SetSetting(ctx, key, value); err != nil {
		m.log.Warn("webhook scheduler: save setting", "key", key, "err", sanitizeError(err, "", ""))
	}
}

// cooledDown returns true when the cooldown for key has elapsed and records
// the current attempt. The first call always returns true.
func (m *Manager) cooledDown(key string, now time.Time, cooldown time.Duration) bool {
	m.coolMu.Lock()
	defer m.coolMu.Unlock()
	if last, ok := m.cooldowns[key]; ok && now.Sub(last) < cooldown {
		return false
	}
	m.cooldowns[key] = now
	return true
}

// EmitWriteFailure is a helper for the ingester hook.
func (m *Manager) EmitWriteFailure(ctx context.Context, kind, websiteID string, events, sessions, attempts int, errMessage string) {
	if m == nil {
		return
	}
	data := map[string]any{
		"kind":     kind,
		"attempts": attempts,
	}
	if websiteID != "" {
		data["websiteId"] = websiteID
	}
	if events > 0 {
		data["events"] = events
	}
	if sessions > 0 {
		data["sessions"] = sessions
	}
	if errMessage != "" {
		data["message"] = errMessage
	}
	m.Emit(ctx, EventAlertWrite, data)
}

// EmitGeoIPFailure is a helper for the GeoIP update hook.
func (m *Manager) EmitGeoIPFailure(ctx context.Context, err error) {
	if m == nil {
		return
	}
	message := "GeoIP update failed"
	if err != nil {
		message = sanitizeError(err, "", "")
	}
	m.Emit(ctx, EventAlertGeoIP, map[string]any{"message": message})
}
