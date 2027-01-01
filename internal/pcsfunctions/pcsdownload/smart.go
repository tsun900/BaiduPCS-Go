// SPDX-License-Identifier: Apache-2.0
// Added in the tsun900 fork for adaptive locate downloads.

package pcsdownload

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

func alternateLinks(primary *url.URL, links []*url.URL) []string {
	seen := map[string]bool{strings.ToLower(primary.Hostname()): true}
	var result []string
	for _, u := range links {
		host := strings.ToLower(u.Hostname())
		if seen[host] || u.Scheme != "https" || u.User != nil || strings.HasPrefix(host, "nb.cache") ||
			!strings.HasSuffix(host, ".baidupcs.com") && !strings.HasSuffix(host, ".baidu.com") {
			continue
		}
		seen[host] = true
		result = append(result, u.String())
		if len(result) == 2 {
			break
		}
	}
	return result
}

// Each file owns a route selector. Requests already in flight finish on the
// previous route. No additional probe, file handle or checkpoint is needed.
type smartTransport struct {
	base        http.RoundTripper
	alternate   *http.Client
	links       []string
	size, floor int64

	mu                   sync.Mutex
	active, stable, next int
	started              bool
	warmup, ticks        int
	sum, baseline        int64
	window               [15]int64
	history              [4]int64
}

// Only learn from settled routes. A few peak readings or stalls should
// neither set the reference nor keep an old peak alive indefinitely.
func (s *smartTransport) recordWindow() {
	sorted := s.window
	slices.Sort(sorted[:])
	median := sorted[len(sorted)/2]
	steady := 0
	for _, v := range sorted {
		if v >= median-median/4 && v <= median+median/4 {
			steady++
		}
	}
	copy(s.history[1:], s.history[:len(s.history)-1])
	s.history[0] = 0
	if steady >= 12 {
		s.history[0] = median
	}
}

func (s *smartTransport) slowWindow(avg, threshold int64, required int) bool {
	if avg >= threshold {
		return false
	}
	low := 0
	for i, rate := range s.window {
		if rate < threshold {
			low++
		} else if i >= len(s.window)-3 {
			return false
		}
	}
	return low >= required
}

func newSmartTransport(base *http.Transport, primary string, links []string, size, floor int64) *smartTransport {
	transport := base.Clone()
	// Verify TLS on alternate hosts. Use only the signed link, never the
	// primary client's cookie jar, authorization headers or redirects.
	transport.TLSClientConfig = nil
	return &smartTransport{
		base: base,
		alternate: &http.Client{Transport: transport, Timeout: 20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		links: append([]string{primary}, links...),
		size:  size, floor: floor, next: 1, warmup: 5, started: true,
	}
}

func (s *smartTransport) CloseIdleConnections() {
	if c, ok := s.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
	s.alternate.CloseIdleConnections()
}

func (s *smartTransport) selectRoute(index int) {
	s.active = index
	s.started = false
	s.ticks, s.sum, s.warmup = 0, 0, 3
}

// observe is called once per CLI progress tick. Require a low average AND
// slow recent samples so a short dip followed by recovery does not switch.
func (s *smartTransport) observe(speed, left int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || (s.active == s.stable && (left <= 64<<20 || s.next >= len(s.links))) {
		return
	}
	if s.warmup > 0 {
		s.warmup--
		return
	}
	s.window[s.ticks] = speed
	s.sum += speed
	s.ticks++
	if s.active != s.stable {
		// End a severe slowdown early. In-flight requests still finish.
		if s.ticks < 8 && (s.ticks < 3 || s.sum/int64(s.ticks) >= s.baseline/3) {
			return
		}
		avg := s.sum / int64(s.ticks)
		if avg >= s.baseline+s.baseline/4 && avg >= s.baseline+(256<<10) {
			s.stable = s.active
			fmt.Printf("\n[smart] 保留线路 %d (%.2f MiB/s)\n", s.active, float64(avg)/(1<<20))
			s.sum, s.ticks = 0, 0
		} else {
			fmt.Printf("\n[smart] 试用未提速，返回线路 %d\n", s.stable)
			s.selectRoute(s.stable)
		}
		return
	}
	if s.ticks < len(s.window) {
		return
	}
	avg := s.sum / int64(s.ticks)
	s.sum, s.ticks = 0, 0
	// Evaluate against earlier windows before recording this one. Trials
	// compete with the current slow average, not a historic high.
	reference := slices.Max(s.history[:])
	s.recordWindow()
	reason := "持续低速"
	if !s.slowWindow(avg, s.floor, 3) {
		if !s.slowWindow(avg, reference/2, 12) {
			return
		}
		reason = fmt.Sprintf("相对降速 (近期稳定 %.2f MiB/s)", float64(reference)/(1<<20))
	}
	s.baseline = avg
	s.selectRoute(s.next)
	s.next++
	fmt.Printf("\n[smart] %s，均速 %.2f MiB/s，下一分片试用线路 %d\n", reason, float64(avg)/(1<<20), s.active)
}

func (s *smartTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	span := req.Header.Get("Range")
	if req.Method != http.MethodGet || req.URL.String() != s.links[0] || !strings.HasPrefix(span, "bytes=") {
		return s.base.RoundTrip(req)
	}
	s.mu.Lock()
	index := s.active
	s.started = true
	s.mu.Unlock()
	if index == 0 {
		return s.base.RoundTrip(req)
	}

	alt, err := http.NewRequestWithContext(req.Context(), http.MethodGet, s.links[index], nil)
	if err == nil {
		alt.Header.Set("Range", span)
		alt.Header.Set("User-Agent", req.UserAgent())
		resp, err := s.alternate.Do(alt)
		if err == nil {
			var first, last int64
			n, scanErr := fmt.Sscanf(span, "bytes=%d-%d", &first, &last)
			if scanErr == nil && n == 2 && first >= 0 && last >= first && last < s.size &&
				resp.StatusCode == http.StatusPartialContent && resp.ContentLength == last-first+1 &&
				resp.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", first, last, s.size) {
				resp.Header.Del("Set-Cookie")
				return resp, nil
			}
			resp.Body.Close()
		}
	}
	// A late failure on a previous route must not invalidate a newer trial.
	s.mu.Lock()
	if index == s.active {
		if index == s.stable {
			s.stable = 0
		}
		s.selectRoute(s.stable)
		fmt.Printf("\n[smart] 线路 %d 请求失败或分片不符，回退并重试该分片\n", index)
	}
	s.mu.Unlock()
	return s.base.RoundTrip(req)
}
