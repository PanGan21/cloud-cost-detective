package retry

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func get(t *testing.T, tr *Transport, url string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return tr.RoundTrip(req)
}

func fast(tr *Transport) *Transport {
	tr.Waits = []time.Duration{time.Millisecond, time.Millisecond}
	return tr
}

func TestRetriesAndStripsRetryAfter(t *testing.T) {
	tests := []struct {
		name     string
		statuses []int
		want     int
		tries    int32
	}{
		{"503 then 200", []int{503, 200}, 200, 2},
		{"429 three times", []int{429, 429, 429}, 429, 3},
		{"404 has no new try", []int{404, 200}, 404, 1},
		{"500 has no new try", []int{500, 200}, 500, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tries atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := tries.Add(1)
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(tt.statuses[n-1])
				io.WriteString(w, "body")
			}))
			defer srv.Close()
			res, err := get(t, fast(New(http.DefaultTransport)), srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(res.Body)
			if res.StatusCode != tt.want || tries.Load() != tt.tries || string(b) != "body" {
				t.Errorf("got status %d after %d tries, body %q", res.StatusCode, tries.Load(), b)
			}
			if res.Header.Get("Retry-After") != "" {
				t.Error("the answer has a Retry-After header")
			}
		})
	}
}

func TestLimits(t *testing.T) {
	var tries atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tries.Add(1)
		switch r.URL.Path {
		case "/slow":
			time.Sleep(200 * time.Millisecond)
		case "/redirect":
			http.Redirect(w, r, "http://example.com/", http.StatusFound)
		case "/large":
			io.Copy(w, io.LimitReader(zeros{}, MaxBody+1))
		}
	}))
	defer srv.Close()
	tests := []struct {
		path string
		want error
	}{
		{"/slow", ErrTimeout},
		{"/redirect", ErrRedirect},
		{"/large", ErrTooLarge},
	}
	for _, tt := range tests {
		tries.Store(0)
		tr := fast(New(http.DefaultTransport))
		if tt.path == "/slow" {
			tr.Timeout = 50 * time.Millisecond
		}
		_, err := get(t, tr, srv.URL+tt.path)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.path, err, tt.want)
		}
		if tries.Load() != 1 {
			t.Errorf("%s: got %d tries, want 1", tt.path, tries.Load())
		}
	}
}

func TestNetworkErrorTriesThreeTimes(t *testing.T) {
	var tries int
	tr := fast(New(roundTripFunc(func(*http.Request) (*http.Response, error) {
		tries++
		return nil, errors.New("connection refused")
	})))
	_, err := get(t, tr, "http://127.0.0.1:1/")
	if err == nil || !strings.Contains(err.Error(), "refused") || tries != 3 {
		t.Errorf("got %v after %d tries", err, tries)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
