package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// nonFlusherWriter hides http.Flusher like a naive middleware
// wrapper that only forwards Header/Write/WriteHeader.
type nonFlusherWriter struct {
	http.ResponseWriter
}

func (w nonFlusherWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func TestSentinelResponseFlusherUnwrapsMiddleware(t *testing.T) {
	rr := httptest.NewRecorder()
	if f := sentinelResponseFlusher(rr); f == nil {
		t.Fatal("expected flusher for plain Recorder")
	}
	if f := sentinelResponseFlusher(nonFlusherWriter{rr}); f == nil {
		t.Fatal("expected flusher through Unwrap() chain")
	}
	// A wrapper with neither Flush nor Unwrap yields nil.
	type bare struct{ http.ResponseWriter }
	if f := sentinelResponseFlusher(bare{rr}); f != nil {
		t.Fatal("expected nil flusher for bare non-Flusher wrapper")
	}
}
