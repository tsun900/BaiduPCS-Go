// SPDX-License-Identifier: Apache-2.0
// Tests for adaptive routing in the tsun900 fork.

package pcsdownload

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

const mib = 1 << 20

func TestSmartSelection(t *testing.T) {
	primary := &url.URL{Scheme: "https", Host: "a.baidupcs.com"}
	var links []*url.URL
	for _, host := range []string{"a.baidupcs.com", "nb.cache.baidupcs.com", "badbaidupcs.com", "b.baidupcs.com", "B.baidupcs.com", "c.baidu.com", "d.baidu.com"} {
		links = append(links, &url.URL{Scheme: "https", Host: host})
	}
	got := alternateLinks(primary, links)
	if fmt.Sprint(got) != "[https://b.baidupcs.com https://c.baidu.com]" {
		t.Fatal(got)
	}
}

func tick(s *smartTransport, n int, speed int64) {
	for i := 0; i < n; i++ {
		s.observe(speed, 512*mib)
	}
}

func TestSmartWindows(t *testing.T) {
	s := newSmartTransport(&http.Transport{}, "a", []string{"b", "c"}, mib*512, mib*4)
	tick(s, 5, 0)
	tick(s, 14, mib)
	tick(s, 1, 16*mib)
	if s.active != 0 {
		t.Fatal("recovered dip caused a switch")
	}
	tick(s, 15, mib)
	if s.active != 1 {
		t.Fatal("no trial")
	}
	tick(s, 20, mib)
	if s.started || s.active != 1 {
		t.Fatal("evaluated before new range started")
	}
	s.started = true
	tick(s, 11, 8*mib)
	if s.stable != 1 {
		t.Fatal("faster alternative not retained")
	}
	tick(s, 15, mib)
	if s.active != 2 {
		t.Fatal("missing next candidate")
	}
	s.started = true
	tick(s, 11, mib)
	if s.active != 1 {
		t.Fatal("no rollback")
	}
	s.started = true
	tick(s, 60, 0)
	if s.active != 1 {
		t.Fatal("exhausted routes reused")
	}
}

func TestSmartTailAndEarlyRollback(t *testing.T) {
	s := newSmartTransport(&http.Transport{}, "a", []string{"b"}, 512*mib, 4*mib)
	for i := 0; i < 30; i++ {
		s.observe(0, 32*mib)
	}
	if s.active != 0 {
		t.Fatal("unexpected switch near EOF")
	}
	tick(s, 20, 3*mib)
	s.started = true
	for i := 0; i < 6; i++ {
		s.observe(0, 32*mib)
	}
	if s.active != 0 {
		t.Fatal("severe slowdown near EOF did not roll back")
	}
}

func TestSmartRanges(t *testing.T) {
	data := bytes.Repeat([]byte("abcdefghijklmnopqrstuvwxyz"), 128)
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "fixture", time.Time{}, bytes.NewReader(data))
	}))
	defer primary.Close()
	for _, mode := range []string{"ok", "wrong-offset", "denied", "ignored-range", "short", "wrong-size"} {
		t.Run(mode, func(t *testing.T) {
			backup := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" {
					t.Error("primary headers leaked")
				}
				if r.Header.Get("Range") != "bytes=1024-2047" {
					t.Error("range changed")
				}
				w.Header().Set("Set-Cookie", "unexpected=x")
				w.Header().Set("X-Backup", "yes")
				switch mode {
				case "ok":
					http.ServeContent(w, r, "fixture", time.Time{}, bytes.NewReader(data))
				case "denied":
					w.WriteHeader(http.StatusForbidden)
				case "ignored-range":
					w.Write(data)
				default:
					header := fmt.Sprintf("bytes 1024-2047/%d", len(data))
					if mode == "wrong-offset" {
						header = fmt.Sprintf("bytes 0-1023/%d", len(data))
					}
					if mode == "wrong-size" {
						header = "bytes 1024-2047/9999"
					}
					w.Header().Set("Content-Range", header)
					w.WriteHeader(http.StatusPartialContent)
					if mode == "short" {
						w.Write([]byte("x"))
					} else {
						w.Write(data[:1024])
					}
				}
			}))
			defer backup.Close()
			s := newSmartTransport(&http.Transport{}, primary.URL, []string{backup.URL}, int64(len(data)), 4*mib)
			s.alternate.Transport = backup.Client().Transport
			defer s.CloseIdleConnections()
			client := http.Client{Transport: s}
			got := new(bytes.Buffer)
			for i := 0; i < 3; i++ {
				if i == 1 {
					tick(s, 20, mib)
				}
				req, _ := http.NewRequest(http.MethodGet, primary.URL, nil)
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", i*1024, i*1024+1023))
				req.Header.Set("Cookie", "private=x")
				req.Header.Set("Authorization", "test")
				req.Header.Set("Referer", "https://example.invalid")
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_, err = io.Copy(got, resp.Body)
				resp.Body.Close()
				if err != nil || resp.Header.Get("Set-Cookie") != "" {
					t.Fatal("body or cookie failure", err)
				}
				if i == 1 && (resp.Header.Get("X-Backup") == "yes") != (mode == "ok") {
					t.Fatal("unexpected server")
				}
				if i == 1 && mode == "ok" {
					tick(s, 11, mib)
					tick(s, 3, mib)
				}
			}
			if !bytes.Equal(got.Bytes(), data[:3072]) {
				t.Fatal("corrupted concatenated ranges")
			}
		})
	}
}

func TestSmartConcurrent(t *testing.T) {
	s := newSmartTransport(&http.Transport{}, "a", []string{"b", "c"}, mib*512, mib*4)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); tick(s, 100, mib) }()
	}
	wg.Wait()
	if s.active != 1 {
		t.Fatal("trial was not serialized")
	}
}
