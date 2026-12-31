package analytics

import (
	"fmt"
	"strings"
	"time"
)

// CompareMode selects the comparison window used by stats and pageviews.
type CompareMode string

const (
	CompareNone     CompareMode = ""
	ComparePrevious CompareMode = "prev"
	CompareYear     CompareMode = "yoy"
)

// ParseCompare validates the API compare parameter. An empty value disables
// comparison, matching the historical default.
func ParseCompare(raw string) (CompareMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return CompareNone, nil
	case string(ComparePrevious):
		return ComparePrevious, nil
	case string(CompareYear):
		return CompareYear, nil
	default:
		return "", fmt.Errorf("%w: compare must be prev or yoy", ErrInvalid)
	}
}

func validateCompareMode(mode CompareMode) error {
	switch mode {
	case CompareNone, ComparePrevious, CompareYear:
		return nil
	default:
		return fmt.Errorf("%w: compare must be prev or yoy", ErrInvalid)
	}
}

// inProgressTolerance treats a range ending within five minutes of the server
// clock as still in progress. Browser-clock and network differences are well
// below this window, while historical selections are not affected.
const inProgressTolerance = int64(5 * 60)

func isInProgress(q Query, now time.Time) bool {
	diff := q.End - now.Unix()
	if diff < 0 {
		diff = -diff
	}
	return diff <= inProgressTolerance
}

// floorWholeHours truncates an elapsed duration to whole hours, except ranges
// shorter than one hour keep their actual elapsed length instead of collapsing
// to a zero-length comparison window.
func floorWholeHours(seconds int64) int64 {
	if seconds < 0 {
		return 0
	}
	if seconds < 3600 {
		return seconds
	}
	return (seconds / 3600) * 3600
}

// shiftYearBack moves a local wall-clock instant back one calendar year in the
// website timezone. Feb 29 is clamped to Feb 28, and time.Date resolves DST
// gaps and overlaps deterministically.
func shiftYearBack(unix int64, loc *time.Location) int64 {
	local := time.Unix(unix, 0).In(loc)
	day := local.Day()
	if local.Month() == time.February && day == 29 {
		day = 28
	}
	return time.Date(local.Year()-1, local.Month(), day, local.Hour(), local.Minute(), local.Second(), 0, loc).Unix()
}

// calendarPreviousStart returns the start of the immediately preceding local
// day, month or year when the in-progress range began at that calendar
// boundary. Arbitrary custom ranges return false and use the equal-length shift.
func calendarPreviousStart(q Query, loc *time.Location) (int64, bool) {
	local := time.Unix(q.Start, 0).In(loc)
	if local.Hour() != 0 || local.Minute() != 0 || local.Second() != 0 {
		return 0, false
	}
	nextDay := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, loc)
	if q.End < nextDay.Unix() {
		prev := time.Date(local.Year(), local.Month(), local.Day()-1, 0, 0, 0, 0, loc)
		return prev.Unix(), true
	}
	if local.Day() == 1 {
		nextMonth := time.Date(local.Year(), local.Month()+1, 1, 0, 0, 0, 0, loc)
		if q.End < nextMonth.Unix() {
			prev := time.Date(local.Year(), local.Month()-1, 1, 0, 0, 0, 0, loc)
			return prev.Unix(), true
		}
		if local.Month() == time.January {
			nextYear := time.Date(local.Year()+1, time.January, 1, 0, 0, 0, 0, loc)
			if q.End < nextYear.Unix() {
				prev := time.Date(local.Year()-1, time.January, 1, 0, 0, 0, 0, loc)
				return prev.Unix(), true
			}
		}
	}
	return 0, false
}

// comparisonWindow computes the comparison range for a normalized query.
// Historical prev ranges keep the original equal-duration shift. In-progress
// prev ranges align to the previous local day/month/year (or equal-length
// shift for custom ranges) and compare the elapsed portion rounded down to
// whole hours. Year-over-year shifts local dates by one year.
func comparisonWindow(q Query, mode CompareMode, now time.Time) (start, end int64, err error) {
	if err := validateCompareMode(mode); err != nil {
		return 0, 0, err
	}
	if mode == CompareNone {
		return 0, 0, fmt.Errorf("%w: compare mode is not set", ErrInvalid)
	}
	inProgress := isInProgress(q, now)
	switch mode {
	case ComparePrevious:
		duration := q.End - q.Start
		if !inProgress {
			return q.Start - duration, q.Start, nil
		}
		prevStart := q.Start - duration
		if aligned, ok := calendarPreviousStart(q, q.Loc); ok {
			prevStart = aligned
		}
		return prevStart, prevStart + floorWholeHours(q.End-q.Start), nil
	case CompareYear:
		prevStart := shiftYearBack(q.Start, q.Loc)
		if inProgress {
			return prevStart, prevStart + floorWholeHours(q.End-q.Start), nil
		}
		return prevStart, shiftYearBack(q.End, q.Loc), nil
	default:
		return 0, 0, fmt.Errorf("%w: compare must be prev or yoy", ErrInvalid)
	}
}
