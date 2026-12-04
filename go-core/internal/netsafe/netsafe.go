package netsafe

import (
	"errors"
	"io"
	"net/http"
	"net/netip"
	"time"
)

// Response size limits (spec §10: playlist 1 MiB, segment 20 MiB; over the limit is an error).
// TODO: set the values.
const (
	MaxPlaylistBytes = 0
	MaxSegmentBytes  = 0
)

// ErrTooLarge is returned by ReadLimited when the body exceeds the limit.
var ErrTooLarge = errors.New("response too large")

// IsBlockedIP reports whether outbound connections to ip are forbidden (spec §10).
func IsBlockedIP(ip netip.Addr) bool {
	panic("not implemented")
}

// NewClient returns the only http.Client go-core may use for outbound requests (spec §10).
func NewClient(timeout time.Duration) *http.Client {
	panic("not implemented")
}

// ReadLimited reads all of r; more than limit bytes yields ErrTooLarge.
func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	panic("not implemented")
}
