package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/Motues/trickle/internal/analytics"
)

// handleAggregateExport streams aggregate reports as CSV:
//
//	report=overview  KPI summary (optionally with comparison) plus top-10 rows
//	                 for every OverviewMetricTypes dimension.
//	report=metrics   every row of one dimension (type=...) matching the current
//	                 filters/match/search, ignoring limit/offset.
//
// All validation and query preparation happens before the CSV headers are
// written, so invalid parameters stay standard JSON 4xx errors. A failure while
// streaming after the headers are committed aborts the connection, matching
// handleExport.
func (s *Server) handleAggregateExport(w http.ResponseWriter, r *http.Request) {
	site, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}

	report := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("report")))
	aq := analytics.AggregateExportQuery{Report: report}
	switch report {
	case "overview":
		compare, ok := parseCompareParam(w, r)
		if !ok {
			return
		}
		aq.Compare = compare
	case "metrics":
		typ := strings.TrimSpace(r.URL.Query().Get("type"))
		if typ == "" {
			writeError(w, http.StatusBadRequest, "type is required")
			return
		}
		aq.Type = typ
	default:
		writeError(w, http.StatusBadRequest, "report must be overview or metrics")
		return
	}

	plan, err := s.analytics.PrepareAggregateExport(r.Context(), q, aq)
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	defer plan.Close()

	filename := aggregateExportFilename(site.ID, report)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if err := plan.Stream(w); err != nil {
		s.log.Error("aggregate export csv", "website", site.ID, "report", report, "err", err)
		// Headers and possibly some rows are already on the wire. Abort the
		// connection instead of finishing normally, so the client can tell the
		// download is incomplete.
		panic(http.ErrAbortHandler)
	}
}

func aggregateExportFilename(siteID, report string) string {
	id := siteID
	if len(id) > 8 {
		id = id[:8]
	}
	return fmt.Sprintf("trickle-%s-%s.csv", id, report)
}
