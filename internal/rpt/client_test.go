package rpt

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AbrahamCete/transparencia-cli/internal/rpttest"
)

// fetchErr reads one index page, which takes exactly one request.
func fetchErr(c *Client) error { return fetchContext(context.Background(), c) }

func fetchContext(ctx context.Context, c *Client) error {
	_, _, err := c.page(ctx, LandingPath, "x")
	return err
}

func TestValidateLoopbackBaseURL(t *testing.T) {
	good := map[string]string{
		"http://localhost:8080":     "http://localhost:8080",
		"http://LOCALHOST:8080/":    "http://localhost:8080",
		" http://127.0.0.1:1 ":      "http://127.0.0.1:1",
		"https://[::1]:443":         "https://[::1]:443",
		"http://[::ffff:127.0.0.1]": "http://127.0.0.1",
	}
	for in, want := range good {
		if got, err := ValidateLoopbackBaseURL(in); err != nil || got != want {
			t.Errorf("%q = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "  ", "localhost:80", "ftp://localhost", "http://example.com", "http://localhost.example.com",
		"http://127.0.0.1.nip.io", "http://user:pw@localhost", "http://localhost/path", "http://localhost?x=1",
		"http://localhost#f", "http://localhost:", "http://localhost:0", "http://localhost:99999", "http://10.0.0.1",
		"http://0.0.0.0", "http://loc\u202ealhost", "http://\u212aocalhost", "https://transparencia.gob.es",
	} {
		var bad *ValidationError
		if got, err := ValidateLoopbackBaseURL(in); !errors.As(err, &bad) {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}

func TestInvalidBaseURLOptionFailsClosed(t *testing.T) {
	var bad *ValidationError
	if err := fetchErr(NewClient(WithBaseURL("http://example.com"))); !errors.As(err, &bad) {
		t.Fatalf("err = %v", err)
	}
}

func TestRequestShape(t *testing.T) {
	c, srv := newTestClient(t)
	srv.Before = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet || r.Header.Get("User-Agent") != UserAgent || r.Header.Get("Accept-Encoding") != "identity" || r.Header.Get("Cookie") != "" {
			t.Errorf("request = %s %v", r.Method, r.Header)
		}
		http.SetCookie(w, &http.Cookie{Name: "cookiesession1", Value: "x"})
		return false
	}
	if err := fetchErr(c); err != nil {
		t.Fatal(err)
	}
}

func TestLoopbackIgnoresProxyAndAcceptsMixedCaseLocalhost(t *testing.T) {
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxied.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	srv := rpttest.New(t)
	u, _ := url.Parse(srv.URL)
	c := NewClient(WithBaseURL("http://LOCALHOST:" + u.Port()))
	if tr := c.transport; tr.Proxy != nil {
		t.Error("loopback transport has a proxy")
	}
	if err := fetchErr(c); err != nil || proxied.Load() != 0 {
		t.Fatalf("err = %v, proxied = %d", err, proxied.Load())
	}
}

func TestLoopbackDialerRefusesOtherHosts(t *testing.T) {
	dial := makeLoopbackDialContext(nil)
	for _, addr := range []string{"example.com:80", "10.0.0.1:80", "bad"} {
		if conn, err := dial(context.Background(), "tcp", addr); err == nil {
			conn.Close()
			t.Errorf("dialed %s", addr)
		}
	}
}

func TestStatusAndRetryPolicy(t *testing.T) {
	overflow := "99999999999999999999"
	tests := []struct {
		name       string
		status     int
		retryAfter []string
		hits       int32
		blocked    bool
	}{
		{"403", 403, nil, 1, true},
		{"429", 429, []string{"1"}, 1, true},
		{"400", 400, nil, 1, false},
		{"404", 404, nil, 1, false},
		{"500", 500, nil, 1, false},
		{"502", 502, nil, 1, false},
		{"504", 504, nil, 1, false},
		{"204", 204, nil, 1, false},
		{"503 without hint", 503, nil, 2, false},
		{"503 with zero", 503, []string{"0"}, 2, false},
		{"503 repeated equal", 503, []string{"0", "0"}, 2, false},
		{"503 past date", 503, []string{"Mon, 02 Jan 2006 15:04:05 GMT"}, 2, false},
		{"503 blank", 503, []string{""}, 1, false},
		{"503 conflicting", 503, []string{"0", "1"}, 1, false},
		{"503 too long", 503, []string{"6"}, 1, false},
		{"503 int64 overflow", 503, []string{overflow}, 1, false},
		{"503 duration overflow", 503, []string{"9223372036854775807"}, 1, false},
		{"503 negative", 503, []string{"-1"}, 1, false},
		{"503 fraction", 503, []string{"0.5"}, 1, false},
		{"503 far date", 503, []string{"Fri, 01 Jan 2100 00:00:00 GMT"}, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, srv := newTestClient(t)
			srv.Before = func(w http.ResponseWriter, _ *http.Request) bool {
				for _, v := range tt.retryAfter {
					w.Header().Add("Retry-After", v)
				}
				w.WriteHeader(tt.status)
				return true
			}
			err := fetchErr(c)
			var up *UpstreamError
			if !errors.As(err, &up) || up.StatusCode != tt.status || up.Blocked != tt.blocked {
				t.Fatalf("err = %#v", err)
			}
			if srv.Hits.Load() != tt.hits {
				t.Errorf("hits = %d, want %d", srv.Hits.Load(), tt.hits)
			}
		})
	}
}

func Test503ThenSuccess(t *testing.T) {
	c, srv := newTestClient(t)
	srv.Before = func(w http.ResponseWriter, _ *http.Request) bool {
		if srv.Hits.Load() == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		}
		return false
	}
	if err := fetchErr(c); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkFailuresAreNotRetried(t *testing.T) {
	quiet := log.New(io.Discard, "", 0)
	t.Run("dropped connection", func(t *testing.T) {
		c, srv := newTestClient(t)
		srv.Before = func(http.ResponseWriter, *http.Request) bool { panic(http.ErrAbortHandler) }
		if err := fetchErr(c); err == nil || srv.Hits.Load() != 1 {
			t.Fatalf("err = %v, hits = %d", err, srv.Hits.Load())
		}
	})
	t.Run("TLS", func(t *testing.T) {
		var conns atomic.Int32
		srv := httptest.NewUnstartedServer(http.NotFoundHandler())
		srv.Config.ErrorLog = quiet
		srv.StartTLS()
		defer srv.Close()
		c := NewClient(WithBaseURL(srv.URL))
		tr := c.transport
		dial := tr.DialContext
		tr.DialContext = countingDial(dial, &conns)
		err := fetchErr(c)
		if err == nil || !strings.Contains(err.Error(), "TLS") || conns.Load() != 1 {
			t.Fatalf("err = %v, connections = %d", err, conns.Load())
		}
	})
}

func TestBodyLimitsAndEncoding(t *testing.T) {
	size := int64(len(rpttest.Landing()))
	for name, tt := range map[string]struct {
		limit   int64
		chunked bool
		encoded bool
		want    string
	}{
		"exact limit":         {size, false, false, ""},
		"exact limit chunked": {size, true, false, ""},
		"too long by header":  {size - 1, false, false, "size safety limit"},
		"too long by reading": {size - 1, true, false, "size safety limit"},
		"encoded":             {size, false, true, "content encoding"},
	} {
		t.Run(name, func(t *testing.T) {
			c, srv := newTestClient(t)
			srv.Before = func(w http.ResponseWriter, _ *http.Request) bool {
				if tt.encoded {
					w.Header().Set("Content-Encoding", "gzip")
				}
				if tt.chunked {
					w.(http.Flusher).Flush()
				}
				return false
			}
			_, _, err := c.fetch(context.Background(), LandingPath, "x", tt.limit, func(context.Context, []byte) error { return nil })
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if srv.Hits.Load() != 1 {
				t.Errorf("hits = %d", srv.Hits.Load())
			}
		})
	}
}

func TestRedirectGuard(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("cross-origin redirect was followed")
	}))
	defer other.Close()
	tests := []struct {
		name, location string
		ok             bool
	}{
		{"same path", LandingPath, true},
		{"cross origin", other.URL + LandingPath, false},
		{"other path", rpttest.MapaPage, false},
		{"workbook", rpttest.NationalPF, false},
		{"added query", LandingPath + "?x=1", false},
		{"bare question mark", LandingPath + "?", false},
		{"fragment", LandingPath + "#x", false},
		{"encoded slash", strings.Replace(LandingPath, "/rel", "%2Frel", 1), false},
		{"trailing encoded dot", LandingPath + "/%2e%2e", false},
		{"dot segments", "/x/.." + LandingPath, false},
		{"credentials", "http://user:pw@{host}" + LandingPath, false},
		{"other scheme", "https://{host}" + LandingPath, false},
		{"malformed", "http://[::1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, srv := newTestClient(t)
			srv.Before = func(w http.ResponseWriter, r *http.Request) bool {
				if srv.Hits.Load() > 1 {
					return false
				}
				w.Header().Set("Location", strings.Replace(tt.location, "{host}", r.Host, 1))
				w.WriteHeader(http.StatusFound)
				return true
			}
			err := fetchErr(c)
			if (err == nil) != tt.ok {
				t.Fatalf("err = %v", err)
			}
			if !tt.ok && srv.Hits.Load() != 1 {
				t.Errorf("hits = %d", srv.Hits.Load())
			}
		})
	}

	t.Run("workbook with other hexadecimal case", func(t *testing.T) {
		c, srv := newTestClient(t)
		good := rpttest.Ministry(rpttest.HeaderPF, rpttest.KeysPF())
		srv.SetBody(rpttest.AccentPF, good)
		srv.SetBody(strings.ReplaceAll(rpttest.AccentPF, "%C3", "%c3"), good)
		srv.Before = func(w http.ResponseWriter, r *http.Request) bool {
			if strings.Contains(r.URL.EscapedPath(), "%c3") {
				return false
			}
			w.Header().Set("Location", strings.ReplaceAll(rpttest.AccentPF, "%C3", "%c3"))
			w.WriteHeader(http.StatusMovedPermanently)
			return true
		}
		if _, _, err := c.fetch(ctx, rpttest.AccentPF, "x", 1<<20, func(context.Context, []byte) error { return nil }); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("encoded space", func(t *testing.T) {
		c, srv := newTestClient(t)
		srv.Before = func(w http.ResponseWriter, _ *http.Request) bool {
			if srv.Hits.Load() > 1 {
				return false
			}
			w.Header().Set("Location", rpttest.NationalPF)
			w.WriteHeader(http.StatusFound)
			return true
		}
		if _, _, err := c.fetch(ctx, rpttest.NationalPF, "x", 1<<20, func(context.Context, []byte) error { return nil }); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("loop", func(t *testing.T) {
		c, srv := newTestClient(t)
		srv.Before = func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Location", r.URL.String())
			w.WriteHeader(http.StatusFound)
			return true
		}
		if err := fetchErr(c); err == nil || srv.Hits.Load() != maxRedirects+1 {
			t.Fatalf("err = %v, hits = %d", err, srv.Hits.Load())
		}
	})
}

func TestErrorsDoNotLeakURLs(t *testing.T) {
	c, srv := newTestClient(t)
	srv.Close()
	if err := fetchErr(c); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("err = %v", err)
	}
}

func TestDeadlineAndCancellation(t *testing.T) {
	c, srv := newTestClient(t)
	srv.Before = func(_ http.ResponseWriter, r *http.Request) bool { <-r.Context().Done(); return true }
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := fetchContext(ctx, c); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel2)
	if err := fetchContext(ctx2, c); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestCacheCoalescesConcurrentRequests(t *testing.T) {
	c, srv := newTestClient(t)
	release := make(chan struct{})
	srv.Before = func(http.ResponseWriter, *http.Request) bool { <-release; return false }
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fetchErr(c); err != nil {
				t.Error(err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if srv.Hits.Load() != 1 {
		t.Fatalf("hits = %d", srv.Hits.Load())
	}
	if err := fetchErr(c); err != nil || srv.Hits.Load() != 1 {
		t.Fatalf("second read is not cached: %v", err)
	}
}

func TestCacheSkipsErrorsAndMalformedBodies(t *testing.T) {
	c, srv := newTestClient(t)
	srv.SetBody(LandingPath, []byte("blocked"))
	if fetchErr(c) == nil {
		t.Fatal("malformed body accepted")
	}
	srv.SetBody(LandingPath, []byte(rpttest.Landing()))
	if err := fetchErr(c); err != nil || srv.Hits.Load() != 2 {
		t.Fatalf("err = %v, hits = %d", err, srv.Hits.Load())
	}
}

func TestCacheWaitersSurviveACanceledOwner(t *testing.T) {
	c, srv := newTestClient(t)
	started := make(chan struct{})
	srv.Before = func(_ http.ResponseWriter, r *http.Request) bool {
		if srv.Hits.Load() == 1 {
			close(started)
			<-r.Context().Done()
			return true
		}
		return false
	}
	ownerCtx, cancelOwner := context.WithCancel(context.Background())
	owner, waiter := make(chan error, 1), make(chan error, 1)
	go func() { owner <- fetchContext(ownerCtx, c) }()
	<-started
	go func() { waiter <- fetchErr(c) }()
	time.Sleep(30 * time.Millisecond)
	cancelOwner()
	if err := <-owner; !errors.Is(err, context.Canceled) {
		t.Errorf("owner: %v", err)
	}
	if err := <-waiter; err != nil || srv.Hits.Load() != 2 {
		t.Errorf("waiter: %v after %d requests", err, srv.Hits.Load())
	}
}

func TestCacheExpiryAndLimits(t *testing.T) {
	now := time.Unix(0, 0)
	cache := newBodyCache(cacheTTL, 2, 10, func() time.Time { return now })
	loads := 0
	get := func(key string, size int) bool {
		_, cached, err := cache.get(context.Background(), key, func(context.Context, *payload) (payload, error) {
			loads++
			return payload{body: make([]byte, size)}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return cached
	}
	get("a", 4)
	now = now.Add(time.Minute)
	get("b", 4)
	now = now.Add(time.Minute)
	if !get("a", 4) {
		t.Error("a is not cached")
	}
	now = now.Add(time.Minute)
	get("c", 4) // evicts b, the least recently used
	if !get("a", 4) || get("b", 4) {
		t.Error("wrong entry evicted")
	}
	get("huge", 11)
	if get("huge", 11) || len(cache.entries) > 2 || cache.totalBytes > 10 {
		t.Errorf("limits broken: %d entries, %d bytes", len(cache.entries), cache.totalBytes)
	}
	now = now.Add(cacheTTL)
	if get("b", 4) {
		t.Error("expired entry served")
	}
	if cache.totalBytes > 10 {
		t.Errorf("replacing an entry leaks its size: %d bytes", cache.totalBytes)
	}
}

func TestExpiredWorkbookIsRevalidated(t *testing.T) {
	var clock atomic.Int64
	srv := rpttest.New(t)
	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0), WithNowFunc(func() time.Time { return time.Unix(1_800_000_000+clock.Load(), 0) }))
	query := func() (*PostResult, error) { return c.Post(ctx, PostQuery{Code: "5448674", Kind: KindPF}) }
	first, err := query()
	if err != nil {
		t.Fatal(err)
	}
	var conditional atomic.Int32
	srv.Before = func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("If-None-Match") == rpttest.ETag && r.Header.Get("If-Modified-Since") == rpttest.LastModified {
			conditional.Add(1)
		}
		return false
	}
	clock.Store(int64(cacheTTL/time.Second) + 1)
	second, err := query()
	if err != nil || conditional.Load() != 1 {
		t.Fatalf("err = %v, conditional requests = %d", err, conditional.Load())
	}
	if second.Sources[0].RetrievedAt != first.Sources[0].RetrievedAt || second.Sources[0].ValidatedAt == first.Sources[0].ValidatedAt {
		t.Errorf("sources = %+v, %+v", first.Sources, second.Sources)
	}
	hits := srv.Hits.Load()
	if third, err := query(); err != nil || !third.Sources[0].Cached || srv.Hits.Load() != hits {
		t.Errorf("a 304 must renew the entry: %+v, %v", third, err)
	}

	// A failed revalidation is an error, and it never serves the expired copy.
	clock.Add(int64(cacheTTL/time.Second) + 1)
	srv.Before = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(500); return true }
	if _, err := query(); err == nil {
		t.Error("expired copy served after a failed revalidation")
	}
}

func TestETagIsUsedForRevalidation(t *testing.T) {
	c, srv := newTestClient(t)
	for header, want := range map[string]string{`"abc"`: `"abc"`, `W/"abc"`: `W/"abc"`, "abc": "", `"a"b"`: "", `"`: "", "\"é\"": ""} {
		resp := &http.Response{Header: http.Header{"Etag": {header}}}
		if got := validETag(resp); got != want {
			t.Errorf("%s = %q", header, got)
		}
	}
	srv.Before = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("If-None-Match") != `"v1"` {
			t.Errorf("headers = %v", r.Header)
		}
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	resp, err := c.open(context.Background(), LandingPath, "x", &payload{etag: `"v1"`})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestUnrequested304IsAnError(t *testing.T) {
	c, srv := newTestClient(t)
	srv.Before = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(http.StatusNotModified); return true }
	if err := fetchErr(c); err == nil {
		t.Fatal("304 without a cached copy was accepted")
	}
}

func TestCacheOwnerPanicReleasesWaiters(t *testing.T) {
	cache := newBodyCache(cacheTTL, 2, 10, time.Now)
	func() {
		defer func() { _ = recover() }()
		_, _, _ = cache.get(context.Background(), "k", func(context.Context, *payload) (payload, error) { panic("boom") })
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, _, err := cache.get(ctx, "k", func(context.Context, *payload) (payload, error) { return payload{}, nil }); err != nil {
		t.Fatalf("key is still locked: %v", err)
	}
}

// TestServerThatPrefersHTTP2 covers a server that picks h2 whenever the client offers it,
// as a CDN can. The client disables HTTP/2, so it must not offer it.
func TestServerThatPrefersHTTP2(t *testing.T) {
	fake := rpttest.New(t)
	var proto atomic.Value
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proto.Store(r.Proto)
		fake.Serve(w, r)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	c := NewClient(WithBaseURL(srv.URL))
	if c.transport.TLSClientConfig == nil {
		c.transport.TLSClientConfig = &tls.Config{}
	}
	c.transport.TLSClientConfig.RootCAs = srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	if err := fetchErr(c); err != nil || proto.Load() != "HTTP/1.1" {
		t.Fatalf("err = %v, protocol = %v", err, proto.Load())
	}
}

func TestOfficialTransportIsHTTP1Only(t *testing.T) {
	tr := NewClient().transport
	if tr.TLSNextProto == nil || len(tr.TLSNextProto) != 0 || tr.ForceAttemptHTTP2 || strings.Join(tr.TLSClientConfig.NextProtos, ",") != "http/1.1" {
		t.Errorf("transport = %+v", tr)
	}
	if http.DefaultTransport.(*http.Transport).DisableKeepAlives {
		t.Error("the default transport was modified")
	}
}
