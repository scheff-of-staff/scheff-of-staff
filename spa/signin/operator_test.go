package signin

// Operator: the login the gate let a request in with, for the few
// actions that must say who made them (the maker App's key). Only the
// tailnet sign-in names one, in the form the login was configured in;
// sign-in off, the open paths and a request that never passed the gate
// name nobody, whatever headers they carry.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// whoServer is a gate in front of a handler that answers with
// Operator's word on the request.
func whoServer(t *testing.T, c Config) http.Handler {
	t.Helper()
	g, err := New(c, func(w http.ResponseWriter, r *http.Request, why Reason) {
		w.WriteHeader(http.StatusForbidden)
	})
	if err != nil {
		t.Fatal(err)
	}
	g.Logf = func(string, ...any) {}
	return g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		login, ok := Operator(r)
		fmt.Fprintf(w, "%s|%v", login, ok)
	}))
}

func who(h http.Handler, r *http.Request) (int, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec.Code, rec.Body.String()
}

func TestOperator_IsTheLoginTheGateLetIn(t *testing.T) {
	h := whoServer(t, on)
	// However Serve spells it, the handler sees the login as configured.
	for _, sent := range []string{testLogin, "Operator@Example.COM", "=?utf-8?q?operator=40example.com?="} {
		for _, method := range []string{"GET", "POST"} {
			code, got := who(h, viaServe(method, "/api/coding/maker-key", sent))
			if code != http.StatusOK || got != testLogin+"|true" {
				t.Fatalf("%s as %q: %d %q, want %q", method, sent, code, got, testLogin+"|true")
			}
		}
	}
}

func TestOperator_NobodyWithSignInOff(t *testing.T) {
	h := whoServer(t, Config{Mode: "off"})
	req := viaServe("POST", "/api/coding/maker-key", testLogin)
	req.Header.Set("X-Coder-Operator", testLogin)
	if code, got := who(h, req); code != http.StatusOK || got != "|false" {
		t.Fatalf("sign-in off: %d %q, want nobody named", code, got)
	}
}

func TestOperator_NobodyOnTheOpenPaths(t *testing.T) {
	// The open paths skip the check, so they name nobody even when Serve
	// sent the operator's login.
	h := whoServer(t, on)
	for _, p := range []string{"/healthz", "/static/site.css", "/favicon.ico"} {
		if code, got := who(h, viaServe("GET", p, testLogin)); code != http.StatusOK || got != "|false" {
			t.Errorf("GET %s: %d %q, want nobody named", p, code, got)
		}
	}
}

func TestOperator_NobodyOutsideTheGate(t *testing.T) {
	// A request that never passed the gate carries no operator, whatever
	// headers it brings.
	req := viaServe("POST", "/api/coding/maker-key", testLogin)
	req.Header.Set("X-Coder-Operator", testLogin)
	if login, ok := Operator(req); ok || login != "" {
		t.Fatalf("Operator outside the gate = %q, %v", login, ok)
	}
}

func TestOperator_NobodyWhenTurnedAway(t *testing.T) {
	// A refused request never reaches the handler, so it can't act as
	// anyone: the refusal page answers it.
	h := whoServer(t, on)
	for _, req := range []*http.Request{
		viaServe("POST", "/api/coding/maker-key", "guest@example.com"),
		fromTo("POST", "/api/coding/maker-key", testLogin, otherSender, otherLocal),
	} {
		if code, got := who(h, req); code != http.StatusForbidden || got != "" {
			t.Fatalf("%s from %s: %d %q, want turned away", req.Method, req.RemoteAddr, code, got)
		}
	}
}
