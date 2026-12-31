package sys

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestHTTPGetRateLimit: a 429 answer is waited out (Hugging Face's RateLimit t=) and asked once more; a wait
// longer than rateLimitWaitMax is not waited for.
func TestHTTPGetRateLimit(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.Header().Set("RateLimit", `"api";r=0;t=0`)
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	b, err := HTTPGet(srv.URL, nil)
	if err != nil || string(b) != "ok" || n != 2 {
		t.Fatalf("after a 429: %q %v (%d requests)", b, err, n)
	}
	old := rateLimitWaitMax
	rateLimitWaitMax = 0
	defer func() { rateLimitWaitMax = old }()
	n = 0
	if _, err := HTTPGet(srv.URL, nil); err == nil || n != 1 {
		t.Fatalf("a long wait: %v (%d requests)", err, n)
	}
	h := http.Header{}
	h.Set("Retry-After", "7")
	if retryAfter(h) != 8*time.Second {
		t.Errorf("Retry-After: %v", retryAfter(h))
	}
}
