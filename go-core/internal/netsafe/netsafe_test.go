package netsafe

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsBlockedIP(t *testing.T) {
	tests := []struct {
		ip      string
		blocked bool
	}{
		// loopback
		{"127.0.0.1", true}, {"127.255.255.254", true}, {"::1", true},
		// RFC1918
		{"10.0.0.1", true}, {"172.16.0.1", true}, {"172.31.255.255", true}, {"192.168.1.1", true},
		// fc00::/7
		{"fc00::1", true}, {"fd12:3456::1", true},
		// link-local
		{"169.254.169.254", true}, {"fe80::1", true},
		// CGNAT 100.64.0.0/10
		{"100.64.0.1", true}, {"100.127.255.255", true},
		// multicast
		{"224.0.0.1", true}, {"239.255.255.250", true}, {"ff02::1", true},
		// 0.0.0.0/8
		{"0.0.0.0", true}, {"0.1.2.3", true},
		// IPv4-mapped IPv6 of a blocked address is the same address
		{"::ffff:127.0.0.1", true}, {"::ffff:192.168.1.1", true},

		// public
		{"8.8.8.8", false}, {"1.1.1.1", false}, {"172.32.0.1", false}, {"172.15.255.255", false},
		{"100.63.255.255", false}, {"100.128.0.1", false}, {"192.169.0.1", false},
		{"2001:4860:4860::8888", false}, {"::ffff:8.8.8.8", false},
	}
	for _, tc := range tests {
		t.Run(tc.ip, func(t *testing.T) {
			if got := IsBlockedIP(netip.MustParseAddr(tc.ip)); got != tc.blocked {
				t.Fatalf("IsBlockedIP(%s) = %v, want %v", tc.ip, got, tc.blocked)
			}
		})
	}
}

func TestLimits(t *testing.T) {
	if MaxPlaylistBytes != 1<<20 || MaxSegmentBytes != 20<<20 {
		t.Fatalf("limits = %d/%d, want %d/%d", MaxPlaylistBytes, MaxSegmentBytes, 1<<20, 20<<20)
	}
}

func TestReadLimited(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		limit   int64
		wantErr error
	}{
		{"empty", 0, 10, nil},
		{"under", 9, 10, nil},
		{"exactly at limit", 10, 10, nil},
		{"one over", 11, 10, ErrTooLarge},
		{"playlist at 1 MiB", MaxPlaylistBytes, MaxPlaylistBytes, nil},
		{"playlist over 1 MiB", MaxPlaylistBytes + 1, MaxPlaylistBytes, ErrTooLarge},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := bytes.Repeat([]byte{'a'}, tc.size)
			got, err := ReadLimited(bytes.NewReader(in), tc.limit)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && !bytes.Equal(got, in) {
				t.Fatalf("got %d bytes, want %d", len(got), len(in))
			}
		})
	}
}

func TestClientRefusesPrivateTargets(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()
	port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]

	c := NewClient(5 * time.Second)
	for _, u := range []string{
		srv.URL,                    // 127.0.0.1 literal
		"http://localhost:" + port, // checked on the resolved IP at connect time
	} {
		t.Run(u, func(t *testing.T) {
			resp, err := c.Get(u)
			if err == nil {
				resp.Body.Close()
				t.Fatalf("GET %s succeeded, want refusal", u)
			}
		})
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("server was reached %d times", n)
	}
}

func TestClientRedirectLimit(t *testing.T) {
	c := NewClient(5 * time.Second)
	if c.CheckRedirect == nil {
		t.Fatal("CheckRedirect is nil (default allows 10 redirects)")
	}
	req, _ := http.NewRequest("GET", "https://example.com/", nil)
	via := func(n int) []*http.Request {
		v := make([]*http.Request, n)
		for i := range v {
			v[i] = req
		}
		return v
	}
	for n := 1; n <= 3; n++ {
		if err := c.CheckRedirect(req, via(n)); err != nil {
			t.Fatalf("redirect #%d refused: %v", n, err)
		}
	}
	if err := c.CheckRedirect(req, via(4)); err == nil {
		t.Fatal("redirect #4 allowed, want error (max 3)")
	}
}
