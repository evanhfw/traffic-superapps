package netsafe

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// Response size limits (spec §10: playlist 1 MiB, segment 20 MiB; over the limit is an error).
const (
	MaxPlaylistBytes = 1 << 20
	MaxSegmentBytes  = 20 << 20
)

// ErrTooLarge is returned by ReadLimited when the body exceeds the limit.
var ErrTooLarge = errors.New("response too large")

// IsBlockedIP reports whether outbound connections to ip are forbidden (spec §10).
func IsBlockedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.Is4() {
		b := ip.As4()
		// CGNAT 100.64.0.0/10
		if b[0] == 100 && b[1] >= 64 && b[1] <= 127 {
			return true
		}
		// 0.0.0.0/8 (only 0.0.0.0 is IsUnspecified)
		if b[0] == 0 {
			return true
		}
	}
	return false
}

// NewClient returns the only http.Client go-core may use for outbound requests (spec §10).
func NewClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout: timeout,
		// Control runs after DNS resolution, so the check sees the IP actually connected to.
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil {
				return err
			}
			if IsBlockedIP(ip) {
				return fmt.Errorf("netsafe: blocked address %s", ip)
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:       nil, // a proxy would bypass the dialer check
			DialContext: dialer.DialContext,
		},
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) > 3 {
				return fmt.Errorf("netsafe: too many redirects (%d)", len(via))
			}
			return nil
		},
	}
}

// ReadLimited reads all of r; more than limit bytes yields ErrTooLarge.
func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}
