// Package diskusage reports filesystem capacity for a path.
package diskusage

import "errors"

// Usage describes the filesystem holding a path.
type Usage struct {
	TotalBytes uint64 `json:"total_bytes"`
	FreeBytes  uint64 `json:"free_bytes"` // available to unprivileged users
}

// FreePercent is the available share of the filesystem (0–100).
func (u Usage) FreePercent() float64 {
	if u.TotalBytes == 0 {
		return 0
	}
	return float64(u.FreeBytes) * 100 / float64(u.TotalBytes)
}

// ErrUnsupported is returned on platforms without statfs.
var ErrUnsupported = errors.New("disk usage is not supported on this platform")
