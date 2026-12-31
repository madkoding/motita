package gateway

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"
)

// A GATEWAY WHOSE TERMINAL IS GONE.
//
// The gateway inside a terminal's interface ends with it. When the terminal was not closed but LOST
// (an ssh connection that dropped, a window that was shut), nobody asked for the work to stop: the
// process stays while something runs in it or somebody still uses it, and ends once neither is true.
// The next `motita` finds it running and follows the same turn.

// clientUse counts the authenticated requests: the ones open now and all there ever were.
type clientUse struct {
	open, seen atomic.Int64
}

// countUse notes that a client is using the gateway. Only requests that carry a credential count:
// a probe of the port must not keep the process alive.
func (s *Server) countUse(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.use.seen.Add(1)
		s.use.open.Add(1)
		defer s.use.open.Add(-1)
		h.ServeHTTP(w, r)
	})
}

// anyRunning reports whether a turn, or a terminal of a person, holds any conversation.
func (s *Server) anyRunning() bool {
	for _, c := range s.snapshot() {
		if c.isRunning() {
			return true
		}
	}
	return false
}

// WaitQuiet returns once nothing has run and no client has asked for anything during quiet, or when
// ctx ends. It looks a few times in that period, so quiet has to be longer than the interval at which
// an idle interface asks for the sessions (15 s).
func (s *Server) WaitQuiet(ctx context.Context, quiet time.Duration) {
	tick := time.NewTicker(max(quiet/8, time.Millisecond))
	defer tick.Stop()
	last, seen := time.Now(), s.use.seen.Load()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			asked := s.use.seen.Load()
			if asked != seen || s.use.open.Load() > 0 || s.anyRunning() {
				last, seen = now, asked
				continue
			}
			if now.Sub(last) >= quiet {
				return
			}
		}
	}
}
