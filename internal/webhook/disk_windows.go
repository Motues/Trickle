//go:build windows

package webhook

import "errors"

// diskUsage is not implemented on Windows; the scheduler simply skips disk
// alerts there instead of failing.
func diskUsage(string) (float64, uint64, uint64, error) {
	return 0, 0, 0, errors.New("disk usage is not supported on this platform")
}
