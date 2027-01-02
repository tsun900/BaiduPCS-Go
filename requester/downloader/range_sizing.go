package downloader

import (
	"errors"
	"net/http"
	"time"
)

var errRangeTooLarge = errors.New("server rejected enlarged range")

// Single-worker downloads start with a normal block. Grow only after a
// successful fast request and back off quickly if the route slows down.
type rangeSizing struct{ base, limit, next int64 }

func (s *rangeSizing) observe(elapsed time.Duration, success bool) {
	switch {
	case !success:
		s.next = s.base
	case elapsed > 10*time.Second:
		s.next = max(s.next/2, s.base)
	case elapsed < 5*time.Second:
		s.next += min(s.next, s.limit-s.next)
	}
}

// Only retry enlarged requests. The original block must still pass all
// ordinary response checks, even if the server rejects that size too.
func (s *rangeSizing) rejected(resp *http.Response, requested int64) bool {
	if requested <= s.base {
		return false
	}
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusRequestedRangeNotSatisfiable:
		return true
	case http.StatusPartialContent:
		return resp.ContentLength >= 0 && resp.ContentLength < requested
	}
	return false
}
