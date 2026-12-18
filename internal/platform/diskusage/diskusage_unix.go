//go:build unix

package diskusage

import "golang.org/x/sys/unix"

// Of returns the usage of the filesystem containing path.
func Of(path string) (Usage, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return Usage{}, err
	}
	bsize := uint64(st.Bsize)                                                                      //nolint:gosec,unconvert // G115: block size is positive; its type differs by OS
	return Usage{TotalBytes: uint64(st.Blocks) * bsize, FreeBytes: uint64(st.Bavail) * bsize}, nil //nolint:unconvert // types differ by OS
}
