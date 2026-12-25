package main

// The dashboard as the server runs it: every route behind the sign-in
// gate (package signin), and a page that says why when it turns someone
// away. The gate's own rules are tested in spa/signin; these check the
// wiring, the page, and that a write from another site never reaches
// n8n.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/scheff-of-staff/scheff-of-staff/spa/signin"
)

const (
	dashLogin = "operator@example.com"
	dashProxy = "10.9.0.1"
	dashFront = "10.9.0.0/29"
	dashLocal = "10.9.0.2"
)

var dashOn = signin.Config{Mode: "tailnet", Login: dashLogin, Proxy: dashProxy, Network: dashFront}

// gatedDashboard is the dashboard's handler with the gate from c in
// front, over an empty vault, and a count of the calls n8n received.
func gatedDashboard(t *testing.T, c signin.Config) (http.Handler, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	n8n := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"category":"task","filename":"x.md"}`)
	}))
	t.Cleanup(n8n.Close)
	a := newApp(t.TempDir(), n8n.URL, "cap", "brief", "resolve", "update", "proj-update", "proj-rename", "reindex",
		"http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	a.forwarder.ResearchCreateToken = "research"
	g, err := signin.New(c, a.refuse)
	if err != nil {
		t.Fatal(err)
	}
	return a.handler(g), &hits
}

// dashReq builds a request as Tailscale Serve hands it on (fromServe),
// or as another container on the stack's network would send it.
func dashReq(method, target, login string, fromServe bool, body url.Values) *http.Request {
	var req *http.Request
	if body != nil {
		req = httptest.NewRequest(method, target, strings.NewReader(body.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	remote, local := "172.18.0.5", "172.18.0.3"
	if fromServe {
		remote, local = dashProxy, dashLocal
	}
	req.RemoteAddr = remote + ":51234"
	req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey,
		&net.TCPAddr{IP: net.ParseIP(local), Port: 8444}))
	if login != "" {
		req.Header.Set("Tailscale-User-Login", login)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return req
}

func serveDash(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestTheDashboardOpensOnlyForItsOperator(t *testing.T) {
	h, hits := gatedDashboard(t, dashOn)

	if rec := serveDash(h, dashReq("GET", "/", dashLogin, true, nil)); rec.Code != http.StatusOK {
		t.Fatalf("the operator through Serve: %d, want the dashboard", rec.Code)
	}

	pages := []string{"/", "/inbox", "/projects", "/questions", "/help", "/search", "/brief",
		"/api/index-count", "/coding/live", "/reading", "/api/attachment"}
	writes := []string{"/api/capture", "/api/research-create", "/api/update-project", "/api/rename-project",
		"/api/update-capture", "/api/answer-questions", "/api/reindex-vault", "/api/coding/propose"}
	form := url.Values{"text": {"buy milk"}, "slug": {"home-lab"}, "status": {"done"}}
	for _, fromServe := range []bool{true, false} {
		for _, p := range pages {
			rec := serveDash(h, dashReq("GET", p, "", fromServe, nil))
			if rec.Code != http.StatusForbidden {
				t.Errorf("GET %s with no login (via Serve %v): %d, want 403", p, fromServe, rec.Code)
			}
		}
		for _, p := range writes {
			rec := serveDash(h, dashReq("POST", p, "", fromServe, form))
			if rec.Code != http.StatusForbidden {
				t.Errorf("POST %s with no login (via Serve %v): %d, want 403", p, fromServe, rec.Code)
			}
		}
	}
	// The login counts only on Serve's path: another container can send it.
	if rec := serveDash(h, dashReq("POST", "/api/capture", dashLogin, false, form)); rec.Code != http.StatusForbidden {
		t.Errorf("a capture from another container with the login: %d, want 403", rec.Code)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("n8n was called %d times by requests the dashboard should have turned away", n)
	}
}

func TestTheHealthCheckStaysOpen(t *testing.T) {
	h, _ := gatedDashboard(t, signin.Config{Mode: "tailnet"}) // no login set: nobody gets in
	for _, p := range []string{"/healthz", "/static/site.css", "/favicon.ico"} {
		if rec := serveDash(h, httptest.NewRequest("GET", p, nil)); rec.Code != http.StatusOK {
			t.Errorf("GET %s: %d, want 200 (the container's health check and the sign-in page's styles)", p, rec.Code)
		}
	}
}

func TestTheSignedOutPageSaysWhyWithoutTheLogin(t *testing.T) {
	noLoginSet := signin.Config{Mode: "tailnet", Proxy: dashProxy, Network: dashFront}
	for _, tc := range []struct {
		name string
		cfg  signin.Config
		req  *http.Request
		want string
	}{
		{"no login set", noLoginSet, dashReq("GET", "/", dashLogin, true, nil), "scheff_operator_tailnet_login"},
		{"not through Serve", dashOn, dashReq("GET", "/", dashLogin, false, nil), "tailnet address"},
		{"no login sent", dashOn, dashReq("GET", "/", "", true, nil), "didn't say who you are"},
		{"someone else", dashOn, dashReq("GET", "/", "guest@example.com", true, nil), "only for its operator"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := gatedDashboard(t, tc.cfg)
			rec := serveDash(h, tc.req)
			body := rec.Body.String()
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status %d, want 403", rec.Code)
			}
			if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("headers %v, want an uncached HTML page", rec.Header())
			}
			if !strings.Contains(body, tc.want) {
				t.Fatalf("page doesn't say %q:\n%s", tc.want, body)
			}
			for _, never := range []string{dashLogin, "guest@example.com"} {
				if strings.Contains(body, never) {
					t.Fatalf("page names a login (%q)", never)
				}
			}
			if strings.Contains(body, `href="/inbox"`) || strings.Contains(body, `href="/projects"`) {
				t.Fatal("the page offers the menu to someone who can't open it")
			}
		})
	}
	h, _ := gatedDashboard(t, dashOn)
	if rec := serveDash(h, dashReq("HEAD", "/", "", true, nil)); rec.Code != http.StatusForbidden || rec.Body.Len() != 0 {
		t.Fatalf("HEAD: %d with %d bytes, want 403 and no body", rec.Code, rec.Body.Len())
	}
}

func TestACaptureFromAnotherSiteNeverReachesN8n(t *testing.T) {
	h, hits := gatedDashboard(t, dashOn)
	form := url.Values{"text": {"buy milk"}}

	cross := dashReq("POST", "/api/capture", dashLogin, true, form)
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	if rec := serveDash(h, cross); rec.Code != http.StatusForbidden {
		t.Fatalf("a capture posted from another site: %d, want 403", rec.Code)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("n8n got %d calls from a cross-site post", n)
	}

	same := dashReq("POST", "/api/capture", dashLogin, true, form)
	if rec := serveDash(h, same); rec.Code != http.StatusOK {
		t.Fatalf("the operator's own capture: %d %s", rec.Code, rec.Body.String())
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("n8n got %d calls from the operator's capture, want 1", n)
	}
}
