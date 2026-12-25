package portal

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

	"github.com/AbrahamCete/transparencia-cli/internal/portaltest"
)

func fetchErr(c *Client) error {
	_, err := c.Ministries(context.Background())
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
		http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "x"})
		return false
	}
	if _, err := c.Ministries(context.Background()); err != nil {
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
	srv := portaltest.New(t)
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
	if _, err := c.Categories(context.Background()); err != nil {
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

func TestReadAllCapped(t *testing.T) {
	const body = "0123456789"
	for _, tt := range []struct {
		length, limit int64
		ok            bool
	}{{10, 10, true}, {-1, 10, true}, {10, 9, false}, {-1, 9, false}} {
		got, err := readAllCapped(strings.NewReader(body), tt.length, tt.limit)
		if (err == nil) != tt.ok || tt.ok && string(got) != body {
			t.Errorf("%+v = %q, %v", tt, got, err)
		}
	}
}

func TestOversizedAndEncodedBodies(t *testing.T) {
	for name, tt := range map[string]struct {
		answer func(http.ResponseWriter)
		want   string
	}{
		"declared size": {func(w http.ResponseWriter) { w.Header().Set("Content-Length", "99999999") }, "size safety limit"},
		"streamed size": {func(w http.ResponseWriter) { _, _ = w.Write(make([]byte, maxPageBytes+1)) }, "size safety limit"},
		"encoding":      {func(w http.ResponseWriter) { w.Header().Set("Content-Encoding", "gzip") }, "content encoding"},
		"other page":    {func(w http.ResponseWriter) { _, _ = w.Write([]byte("<html>maintenance</html>")) }, "no ministry filter"},
	} {
		t.Run(name, func(t *testing.T) {
			c, srv := newTestClient(t)
			srv.Before = func(w http.ResponseWriter, _ *http.Request) bool { tt.answer(w); return true }
			if err := fetchErr(c); err == nil || !strings.Contains(err.Error(), tt.want) || srv.Hits.Load() != 1 {
				t.Errorf("err = %v after %d requests, want %q", err, srv.Hits.Load(), tt.want)
			}
		})
	}
}

func TestRedirectGuard(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("cross-origin redirect was followed")
	}))
	defer other.Close()
	path := directory.pagePath()
	tests := []struct {
		name, location string
		ok             bool
	}{
		{"same path", path, true},
		{"cross origin", other.URL + path, false},
		{"other path", strings.Replace(path, "buscar.htm", "otro.htm", 1), false},
		{"added query", path + "&x=1", false},
		{"changed query", strings.Replace(path, "indemnizaciones", "retribuciones", 1), false},
		{"dropped query", searchPath, false},
		{"fragment", path + "#x", false},
		{"encoded slash", strings.Replace(path, "/buscar.htm", "%2Fbuscar.htm", 1), false},
		{"dot segments", "/x/.." + path, false},
		{"credentials", "http://user:pw@{host}" + path, false},
		{"other scheme", "https://{host}" + path, false},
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

	t.Run("loop", func(t *testing.T) {
		c, srv := newTestClient(t)
		srv.Before = func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Location", r.URL.RequestURI())
			w.WriteHeader(http.StatusFound)
			return true
		}
		if err := fetchErr(c); err == nil || srv.Hits.Load() != maxRedirects+1 {
			t.Fatalf("err = %v, hits = %d", err, srv.Hits.Load())
		}
	})
}

func TestRedirectPathIgnoresTheCaseOfEscapes(t *testing.T) {
	const path = "/a/b/publicaci%C3%B3n%202018.xlsx"
	parse := func(s string) *url.URL {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	for target, want := range map[string]bool{
		path: true, "/a/b/publicaci%c3%b3n%202018.xlsx": true, "/a/b/publicaci%c3%B3n%202018.xlsx": true,
		"/A/b/publicaci%C3%B3n%202018.xlsx": false, "/a/b/publicaci%c3%b2n%202018.xlsx": false,
		"/a/b%2fpublicaci%c3%b3n%202018.xlsx": false, "/a/b%5cpublicaci%c3%b3n%202018.xlsx": false,
		"/a/b/%2e/publicaci%c3%b3n%202018.xlsx": false,
	} {
		if got := sameApprovedRedirectPath(parse(path), parse(target)); got != want {
			t.Errorf("%s = %t, want %t", target, got, want)
		}
	}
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
	if _, err := c.Ministries(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel2)
	if _, err := c.Categories(ctx2); !errors.Is(err, context.Canceled) {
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
	res, err := c.Ministries(context.Background())
	if err != nil || !res.Sources[0].Cached {
		t.Fatalf("second read is not marked as cached: %+v, %v", res, err)
	}
}

func TestCacheSkipsErrorsAndMalformedBodies(t *testing.T) {
	c, srv := newTestClient(t)
	q := Query{Limit: 1}
	srv.SetExport(portaltest.Severance, []byte("<html>blocked</html>"))
	if _, err := c.Severance(context.Background(), q); err == nil {
		t.Fatal("malformed body accepted")
	}
	srv.SetExport(portaltest.Severance, nil)
	if _, err := c.Severance(context.Background(), q); err != nil || srv.Hits.Load() != 3 { // the page is cached
		t.Fatalf("err = %v, hits = %d", err, srv.Hits.Load())
	}
	res, err := c.Severance(context.Background(), q)
	if err != nil || !res.Sources[0].Cached || !res.Sources[1].Cached || srv.Hits.Load() != 3 {
		t.Fatalf("result = %+v, %v after %d requests", res, err, srv.Hits.Load())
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
	go func() { _, err := c.Ministries(ownerCtx); owner <- err }()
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
		_, cached, err := cache.get(context.Background(), key, func(context.Context) (payload, error) {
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

func TestCacheOwnerPanicReleasesWaiters(t *testing.T) {
	cache := newBodyCache(cacheTTL, 2, 10, time.Now)
	func() {
		defer func() { _ = recover() }()
		_, _, _ = cache.get(context.Background(), "k", func(context.Context) (payload, error) { panic("boom") })
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, _, err := cache.get(ctx, "k", func(context.Context) (payload, error) { return payload{}, nil }); err != nil {
		t.Fatalf("key is still locked: %v", err)
	}
}

// TestServerThatPrefersHTTP2 covers a server that picks h2 whenever the client offers it.
// The client disables HTTP/2, so it must not offer it.
func TestServerThatPrefersHTTP2(t *testing.T) {
	fake := portaltest.New(t)
	var proto atomic.Value
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proto.Store(r.Proto)
		fake.Config.Handler.ServeHTTP(w, r)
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
