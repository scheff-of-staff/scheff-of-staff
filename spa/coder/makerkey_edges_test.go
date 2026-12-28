package coder

// The key changes' edges: how long they wait, what counts as an older
// service, a refusal without words, and which calls name the operator.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const keyResultReply = `{"ok":true,"changed":false,"dry_run":true,"in_use":"` + fpDeploy + `","previous":"","fingerprint":"` + fpNew + `"}`

func TestMakerKey_WaitsAsLongAsTheServiceMayAskGitHub(t *testing.T) {
	// The service bounds its GitHub call at 20 s, the client's usual
	// timeout: a key change waits longer, or a key the service kept would
	// look refused.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, keyResultReply)
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "dash-tok")
	c.HTTP.Timeout = 50 * time.Millisecond
	res, err := c.CheckMakerKey(context.Background(), "op@example.com", pastedText)
	if err != nil || res.Fingerprint != fpNew {
		t.Fatalf("%+v, %v", res, err)
	}
	if c.HTTP.Timeout != 50*time.Millisecond {
		t.Fatalf("the client's own timeout changed: %v", c.HTTP.Timeout)
	}
}

func TestMakerKey_AnyServiceWithoutTheRouteIsOlder(t *testing.T) {
	for _, code := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		c := New(srv.URL, "dash-tok")
		if _, err := c.RemoveMakerKey(context.Background(), "op@example.com", fpNew); !errors.Is(err, ErrNoKeyRoutes) {
			t.Errorf("%d: %v", code, err)
		}
		srv.Close()
	}
}

func TestMakerKey_ARefusalWithoutWordsSaysTheStatus(t *testing.T) {
	for _, body := range []string{`{}`, `{"error":""}`, `not json`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, body)
		}))
		c := New(srv.URL, "dash-tok")
		_, err := c.UseMakerKey(context.Background(), "op@example.com", pastedText, fpNew)
		var refused *KeyRefused
		if err == nil || errors.As(err, &refused) || err.Error() != "the coding service answered HTTP 500" {
			t.Errorf("%s: %v", body, err)
		}
		srv.Close()
	}
}

func TestMakerKey_OnlyKeyChangesNameTheOperator(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.Method+" "+r.URL.Path] = r.Header.Get(OperatorHeader)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/maker/key" {
			_, _ = io.WriteString(w, keyResultReply)
			return
		}
		_, _ = io.WriteString(w, makerKeyStatusReply)
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "dash-tok")
	if _, err := c.Maker(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CheckMakerKey(context.Background(), "op@example.com", pastedText); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if op, ok := seen["GET /maker"]; !ok || op != "" {
		t.Errorf("GET /maker named %q (asked: %v)", op, ok)
	}
	if seen["POST /maker/key"] != "op@example.com" {
		t.Errorf("the key change named %q", seen["POST /maker/key"])
	}
	for k := range seen {
		if !strings.HasPrefix(k, "GET /maker") && !strings.HasPrefix(k, "POST /maker/key") {
			t.Errorf("unexpected call %s", k)
		}
	}
}
