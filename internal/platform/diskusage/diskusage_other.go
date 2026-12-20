//go:build !unix

package diskusage

// Of is unsupported on this platform.
func Of(string) (Usage, error) { return Usage{}, ErrUnsupported }
