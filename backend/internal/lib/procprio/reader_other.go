//go:build !linux

package procprio

import "io"

// lowerReader は、Linux のほかでは r をそのまま返す。I/O の優先度は下げない。
func lowerReader(r io.Reader) io.Reader { return r }
