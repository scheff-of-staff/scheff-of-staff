package signin

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The front network in these tests: Serve's connections arrive at the
// dashboard's address on it (10.9.0.2) from its gateway (10.9.0.1). A
// container on the stack's network sits at 172.18.0.5.
const (
	testLogin   = "operator@example.com"
	testProxy   = "10.9.0.1"
	testFront   = "10.9.0.0/29"
	frontLocal  = "10.9.0.2"
	otherLocal  = "172.18.0.3"
	otherSender = "172.18.0.5"
)

var on = Config{Mode: "tailnet", Login: testLogin, Proxy: testProxy, Network: testFront}

// fromTo builds a request from remote to local, carrying login, as one
// of the dashboard's own pages would send it.
func fromTo(method, target, login, remote, local string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.RemoteAddr = remote + ":51234"
	req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey,
		&net.TCPAddr{IP: net.ParseIP(local), Port: 8444}))
	if login != "" {
		req.Header.Set("Tailscale-User-Login", login)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return req
}

// viaServe builds a request as Tailscale Serve hands it on: from the
// front network's gateway to the dashboard's address on that network.
func viaServe(method, target, login string) *http.Request {
	return fromTo(method, target, login, testProxy, frontLocal)
}

// harness is a gate in front of a handler that answers "inside", with
// the refusals and log lines the gate produced.
type harness struct {
	h       http.Handler
	gate    *Gate
	refused []Reason
	logs    []string
}

func newHarness(t *testing.T, c Config) *harness {
	t.Helper()
	hs := &harness{}
	g, err := New(c, func(w http.ResponseWriter, r *http.Request, why Reason) {
		hs.refused = append(hs.refused, why)
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, "refused: %s", why)
	})
	if err != nil {
		t.Fatal(err)
	}
	g.Logf = func(format string, args ...any) { hs.logs = append(hs.logs, fmt.Sprintf(format, args...)) }
	hs.gate = g
	hs.h = g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "inside")
	}))
	return hs
}

func (hs *harness) do(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	hs.h.ServeHTTP(rec, r)
	return rec
}

func TestConfigChecks(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  Config
		ok   bool
	}{
		{"tailnet", on, true},
		{"no mode means tailnet", Config{Login: testLogin, Proxy: testProxy, Network: testFront}, true},
		{"off", Config{Mode: "off"}, true},
		{"off ignores the rest", Config{Mode: "off", Proxy: "gateway"}, true},
		{"an unknown mode", Config{Mode: "open", Login: testLogin, Proxy: testProxy, Network: testFront}, false},
		// What an unquoted `off` in YAML turns into: refused, not guessed.
		{"a boolean where the mode goes", Config{Mode: "False"}, false},
		// No login yet: the dashboard starts, and refuses everyone saying why.
		{"no login", Config{Mode: "tailnet", Proxy: testProxy, Network: testFront}, true},
		{"no proxy", Config{Login: testLogin, Network: testFront}, false},
		{"no network", Config{Login: testLogin, Proxy: testProxy}, false},
		{"bad proxy", Config{Login: testLogin, Proxy: "gateway", Network: testFront}, false},
		{"bad network", Config{Login: testLogin, Proxy: testProxy, Network: "10.9.0.0"}, false},
		{"proxy outside network", Config{Login: testLogin, Proxy: "10.9.1.1", Network: testFront}, false},
		{"login with spaces", Config{Login: "a b@example.com", Proxy: testProxy, Network: testFront}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(tc.cfg, func(http.ResponseWriter, *http.Request, Reason) {})
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestAGateNeedsAWayToRefuse(t *testing.T) {
	if _, err := New(on, nil); err == nil {
		t.Fatal("a gate with no refusal page was built")
	}
}

func TestTheLoginOpensPagesAndActions(t *testing.T) {
	hs := newHarness(t, on)
	for _, login := range []string{testLogin, "Operator@Example.COM", "=?utf-8?q?operator=40example.com?="} {
		for _, req := range []*http.Request{
			viaServe("GET", "/", login),
			viaServe("GET", "/inbox", login),
			viaServe("POST", "/api/capture", login),
		} {
			rec := hs.do(req)
			if rec.Code != http.StatusOK || rec.Body.String() != "inside" {
				t.Fatalf("%s %s as %q: %d %q, want it let in", req.Method, req.URL.Path, login, rec.Code, rec.Body.String())
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Fatal("a cookie was set; the tailnet login needs none")
			}
		}
	}
	if len(hs.refused) != 0 || len(hs.logs) != 0 {
		t.Fatalf("refused %v, logged %v", hs.refused, hs.logs)
	}
}

func TestEveryoneElseIsTurnedAway(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  *http.Request
		why  Reason
	}{
		{"no login header", viaServe("GET", "/", ""), NoLogin},
		{"someone else's login", viaServe("GET", "/", "guest@example.com"), OtherLogin},
		{"a longer login", viaServe("GET", "/", testLogin+".evil"), OtherLogin},
		// Another container on the stack's network can reach the dashboard
		// and set any header it likes: only Serve's path counts.
		{"from another container", fromTo("GET", "/", testLogin, otherSender, otherLocal), NotViaServe},
		{"gateway address, other network", fromTo("GET", "/", testLogin, testProxy, otherLocal), NotViaServe},
		{"front network, not the gateway", fromTo("GET", "/", testLogin, "10.9.0.3", frontLocal), NotViaServe},
		{"a write from another container", fromTo("POST", "/api/capture", testLogin, otherSender, otherLocal), NotViaServe},
		{"no local address", func() *http.Request {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = testProxy + ":51234"
			r.Header.Set("Tailscale-User-Login", testLogin)
			return r
		}(), NotViaServe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hs := newHarness(t, on)
			rec := hs.do(tc.req)
			if rec.Code != http.StatusForbidden || rec.Body.String() == "inside" {
				t.Fatalf("status %d %q, want turned away", rec.Code, rec.Body.String())
			}
			if len(hs.refused) != 1 || hs.refused[0] != tc.why {
				t.Fatalf("refused with %v, want %s", hs.refused, tc.why)
			}
		})
	}
}

func TestWithNoLoginSetNobodyGetsIn(t *testing.T) {
	hs := newHarness(t, Config{Mode: "tailnet", Proxy: testProxy, Network: testFront})
	if hs.gate.Configured() {
		t.Fatal("a gate with no login says it is configured")
	}
	rec := hs.do(viaServe("GET", "/", testLogin))
	if rec.Code != http.StatusForbidden || len(hs.refused) != 1 || hs.refused[0] != NotConfigured {
		t.Fatalf("status %d, refused %v; want turned away, no login set", rec.Code, hs.refused)
	}
}

func TestTheHealthCheckAndStaticFilesStayOpen(t *testing.T) {
	hs := newHarness(t, Config{Mode: "tailnet"}) // no login: everything else is refused
	for _, req := range []*http.Request{
		httptest.NewRequest("GET", "/healthz", nil),
		httptest.NewRequest("HEAD", "/healthz", nil),
		httptest.NewRequest("GET", "/static/site.css", nil),
		httptest.NewRequest("GET", "/static/logo.png", nil),
		httptest.NewRequest("GET", "/favicon.ico", nil),
	} {
		if rec := hs.do(req); rec.Code != http.StatusOK {
			t.Errorf("%s %s: %d, want it open", req.Method, req.URL.Path, rec.Code)
		}
	}
	for _, req := range []*http.Request{
		httptest.NewRequest("POST", "/healthz", nil),
		httptest.NewRequest("GET", "/healthz/more", nil),
		httptest.NewRequest("GET", "/staticx", nil),
		httptest.NewRequest("GET", "/static/../inbox", nil),
		httptest.NewRequest("GET", "/static//inbox", nil),
		httptest.NewRequest("POST", "/static/site.css", nil),
	} {
		if rec := hs.do(req); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d, want it behind the sign-in", req.Method, req.URL.Path, rec.Code)
		}
	}
}

func TestOffLetsAnyoneIn(t *testing.T) {
	hs := newHarness(t, Config{Mode: "off"})
	if !hs.gate.Off() {
		t.Fatal("Off() is false for mode off")
	}
	rec := hs.do(fromTo("GET", "/", "", otherSender, otherLocal))
	if rec.Code != http.StatusOK || rec.Body.String() != "inside" {
		t.Fatalf("status %d %q, want it let in", rec.Code, rec.Body.String())
	}
}

func TestCrossSiteWritesAreRefusedEvenForTheOperator(t *testing.T) {
	for _, c := range []Config{on, {Mode: "off"}} {
		hs := newHarness(t, c)
		post := viaServe("POST", "/api/capture", testLogin)
		post.Header.Set("Sec-Fetch-Site", "cross-site")
		if rec := hs.do(post); rec.Code != http.StatusForbidden || rec.Body.String() == "inside" {
			t.Fatalf("mode %q: a cross-site write got in: %d %q", c.Mode, rec.Code, rec.Body.String())
		}
		// A read from elsewhere is fine: a link from the reader opens a page.
		get := viaServe("GET", "/projects", testLogin)
		get.Header.Set("Sec-Fetch-Site", "cross-site")
		if rec := hs.do(get); rec.Code != http.StatusOK {
			t.Fatalf("mode %q: a cross-site read was refused: %d", c.Mode, rec.Code)
		}
	}
}

func TestARefusedHtmxRequestReloadsThePage(t *testing.T) {
	hs := newHarness(t, on)
	req := viaServe("GET", "/coding/live", "")
	req.Header.Set("HX-Request", "true")
	if rec := hs.do(req); rec.Header().Get("HX-Refresh") != "true" {
		t.Fatal("htmx was not told to reload, so the page would sit unchanged")
	}
	if rec := hs.do(viaServe("GET", "/coding/live", "")); rec.Header().Get("HX-Refresh") != "" {
		t.Fatal("a plain request got the htmx header")
	}
}

func TestTurnedAwayIsLoggedWithoutTheLogin(t *testing.T) {
	hs := newHarness(t, on)
	req := viaServe("GET", "/coding/live/more/parts", "guest@example.com")
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)")
	hs.do(req)
	if len(hs.logs) != 1 {
		t.Fatalf("logged %d lines, want 1: %v", len(hs.logs), hs.logs)
	}
	line := hs.logs[0]
	for _, want := range []string{"turned away", "GET", "/coding/live", "other-login", "same-origin", "iphone"} {
		if !strings.Contains(line, want) {
			t.Errorf("log line %q lacks %q", line, want)
		}
	}
	for _, never := range []string{"guest@example.com", testLogin, "more", "parts"} {
		if strings.Contains(line, never) {
			t.Errorf("log line %q contains %q", line, never)
		}
	}
}
