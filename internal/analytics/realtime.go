package analytics

import (
	"context"
	"fmt"
	"time"
)

// Realtime is the live dashboard payload.
type Realtime struct {
	Visitors  int64         `json:"visitors"`
	Pageviews int64         `json:"pageviews"`
	Series    []SeriesPoint `json:"series"`
	Pages     []MetricValue `json:"pages"`
	Referrers []MetricValue `json:"referrers"`
	Countries []MetricValue `json:"countries"`
	UpdatedAt int64         `json:"updatedAt"`
}

const (
	defaultRealtimeMinutes = 5
	maxRealtimeMinutes     = 60
	realtimeBuckets        = 30
)

// Realtime reports activity in the last minutes plus a fixed 30-minute,
// one-minute-bucket series.
func (s *Service) Realtime(ctx context.Context, websiteID string, loc *time.Location, minutes int) (*Realtime, error) {
	if minutes <= 0 {
		minutes = defaultRealtimeMinutes
	}
	if minutes > maxRealtimeMinutes {
		minutes = maxRealtimeMinutes
	}
	if loc == nil {
		loc = time.UTC
	}

	now := s.now()
	end := now.Unix() + 1 // include events stamped in the current second
	q, err := Query{
		WebsiteID: websiteID,
		Start:     end - int64(minutes)*60,
		End:       end,
		Unit:      UnitHour,
		Loc:       loc,
	}.normalized()
	if err != nil {
		return nil, err
	}

	totals, err := s.totals(ctx, q)
	if err != nil {
		return nil, err
	}

	anchor := (now.Unix()/60)*60 - int64(realtimeBuckets-1)*60
	rows, err := s.st.Reader().QueryContext(ctx,
		`SELECT ((e.created_at - ?) / 60) AS bucket,
		        COUNT(*) AS pv,
		        COUNT(DISTINCT e.session_id) AS sessions
		 FROM event e
		 WHERE e.website_id = ? AND e.created_at >= ? AND e.created_at < ?
		   AND e.event_type NOT IN (2, 5)
		 GROUP BY bucket
		 ORDER BY bucket`,
		anchor, websiteID, anchor, end,
	)
	if err != nil {
		return nil, fmt.Errorf("analytics: realtime series: %w", err)
	}
	defer rows.Close()

	points := make([]SeriesPoint, realtimeBuckets)
	for i := range points {
		points[i] = SeriesPoint{T: (anchor + int64(i)*60) * 1000}
	}
	for rows.Next() {
		var idx int64
		var pv, sessions int64
		if err := rows.Scan(&idx, &pv, &sessions); err != nil {
			return nil, fmt.Errorf("analytics: scan realtime series: %w", err)
		}
		if idx >= 0 && idx < realtimeBuckets {
			points[idx].Pageviews = pv
			points[idx].Sessions = sessions
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("analytics: realtime series: %w", err)
	}

	pages, err := s.Metrics(ctx, q, MetricsQuery{Type: "path", Limit: 5})
	if err != nil {
		return nil, err
	}
	referrers, err := s.Metrics(ctx, q, MetricsQuery{Type: "referrer", Limit: 5})
	if err != nil {
		return nil, err
	}
	countries, err := s.Metrics(ctx, q, MetricsQuery{Type: "country", Limit: 5})
	if err != nil {
		return nil, err
	}

	return &Realtime{
		Visitors:  totals.Visitors,
		Pageviews: totals.Pageviews,
		Series:    points,
		Pages:     pages,
		Referrers: referrers,
		Countries: countries,
		UpdatedAt: now.Unix() * 1000,
	}, nil
}
