//go:build !windows

package webhook

import "syscall"

// diskUsage returns the used percentage, free bytes and total bytes of the
// filesystem containing path.
func diskUsage(path string) (float64, uint64, uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, 0, err
	}
	bsize := uint64(stat.Bsize)
	total := stat.Blocks * bsize
	free := stat.Bavail * bsize
	if total == 0 {
		return 0, free, total, nil
	}
	used := total - free
	return float64(used) / float64(total) * 100, free, total, nil
}
