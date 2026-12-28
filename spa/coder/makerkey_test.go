package coder

// The maker key from the dashboard (scheff-coder 0.8.0): GET /maker's
// key fields, Check on GitHub's held keys, and the key changes, which
// carry the dashboard's token and the signed-in operator and come back
// either as a result or as the service's refusal in its own words.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const (
	fpNew    = "SHA256:bmV3LWtleS1mb3ItdGVzdHMtb25seS0wMDAwMDAwMDA="
	fpDeploy = "SHA256:ZGVwbG95LWtleS1mb3ItdGVzdHMtb25seS0wMDAwMDA="
	fpOld    = "SHA256:b2xkLWtleS1mb3ItdGVzdHMtb25seS0wMDAwMDAwMDA="
	// The hub never reads a pasted key, so the tests' paste is plain text.
	pastedText = "pasted key text for tests"
)

const makerKeyStatusReply = `{"on":true,"app_id":"7","installation_id":"77","owner":"my-org","key":"set","created":1,
"key_writes":"on","key_source":"dashboard","fingerprint":"` + fpNew + `","key_set_at":"2026-12-27T14:03:00Z","key_set_by":"op@example.com",
"deploy_fingerprint":"` + fpDeploy + `","previous_fingerprint":"` + fpOld + `","key_problem":"",
"history":[{"at":"2026-12-27T14:03:00Z","action":"replace","by":"op@example.com","app":"7","fingerprint":"` + fpNew + `","previous":"` + fpOld + `","ok":true},
{"at":"2026-12-27T13:50:00Z","action":"refused","by":"op@example.com","app":"7","fingerprint":"` + fpOld + `","ok":false,"reason":"GitHub says this key is App 8's, not App 7's"}]}`

// keyCall is one request the fake service took on /maker/key.
type keyCall struct {
	Method, Token, Operator, ContentType string
	Body                                 map[string]any
}

// keyServer plays scheff-coder 0.8.0's /maker/key: it records each call
// and answers code with reply. code 0 is 404, a service older than
// 0.8.0.
type keyServer struct {
	mu    sync.Mutex
	calls []keyCall
	code  int
	reply string
}

func (k *keyServer) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/maker/key" {
			w.WriteHeader(404)
			return
		}
		c := keyCall{Method: r.Method, Token: r.Header.Get("X-Coder-Token"), Operator: r.Header.Get("X-Coder-Operator"),
			ContentType: r.Header.Get("Content-Type")}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &c.Body)
		k.mu.Lock()
		k.calls = append(k.calls, c)
		code, reply := k.code, k.reply
		k.mu.Unlock()
		if code == 0 {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (k *keyServer) took() []keyCall {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]keyCall(nil), k.calls...)
}

func TestMakerKey_ReadsTheKeysStatus(t *testing.T) {
	srv, _ := makerServer(t, makerKeyStatusReply, 0, "")
	st, err := New(srv.URL, "dash-tok").Maker(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.KeyWrites != "on" || st.KeySource != "dashboard" || st.Fingerprint != fpNew || st.KeySetAt != "2026-12-27T14:03:00Z" ||
		st.KeySetBy != "op@example.com" || st.DeployFingerprint != fpDeploy || st.PreviousFingerprint != fpOld || st.KeyProblem != "" {
		t.Fatalf("key status %+v", st)
	}
	if len(st.History) != 2 {
		t.Fatalf("history %+v", st.History)
	}
	h := st.History[0]
	if h.At != "2026-12-27T14:03:00Z" || h.Action != "replace" || h.By != "op@example.com" || h.App != "7" || h.Fingerprint != fpNew ||
		h.Previous != fpOld || !h.OK || h.Reason != "" {
		t.Fatalf("first entry %+v", h)
	}
	if r := st.History[1]; r.Action != "refused" || r.OK || r.Reason != "GitHub says this key is App 8's, not App 7's" {
		t.Fatalf("second entry %+v", r)
	}
	// A service older than 0.8.0 says nothing about key writes: the page
	// tells by that that it takes no keys.
	srv, _ = makerServer(t, makerStatusReply, 0, "")
	st, err = New(srv.URL, "dash-tok").Maker(context.Background())
	if err != nil || st.KeyWrites != "" || st.KeySource != "" || st.History != nil {
		t.Fatalf("older status %+v %v", st, err)
	}
}

func TestMakerKey_CheckSendsTheOperatorAndADryRun(t *testing.T) {
	k := &keyServer{code: 200, reply: `{"ok":true,"changed":false,"dry_run":true,"in_use":"` + fpDeploy + `","previous":"","fingerprint":"` + fpNew + `",
"app":{"id":7,"slug":"my-org-maker","name":"my-org maker","owner":"my-org","url":"https://github.com/apps/my-org-maker",
"settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker"}}`}
	c := New(k.start(t).URL, "dash-tok")
	res, err := c.CheckMakerKey(context.Background(), "op@example.com", pastedText)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed || !res.DryRun || res.Fingerprint != fpNew || res.InUse != fpDeploy || res.App == nil || res.App.Slug != "my-org-maker" ||
		res.App.SettingsURL != "https://github.com/organizations/my-org/settings/apps/my-org-maker" {
		t.Fatalf("result %+v app %+v", res, res.App)
	}
	calls := k.took()
	if len(calls) != 1 {
		t.Fatalf("calls %+v", calls)
	}
	got := calls[0]
	if got.Method != "POST" || got.Token != "dash-tok" || got.Operator != "op@example.com" || got.ContentType != "application/json" {
		t.Fatalf("call %+v", got)
	}
	if got.Body["pem"] != pastedText || got.Body["dry_run"] != true || got.Body["confirm"] != nil {
		t.Fatalf("body %v", got.Body)
	}
}

func TestMakerKey_UseSendsTheConfirmation(t *testing.T) {
	k := &keyServer{code: 200, reply: `{"ok":true,"changed":true,"dry_run":false,"in_use":"` + fpNew + `","previous":"` + fpDeploy + `","fingerprint":"` + fpNew + `",
"app":{"id":7,"slug":"my-org-maker","name":"my-org maker","owner":"my-org"}}`}
	c := New(k.start(t).URL, "dash-tok")
	res, err := c.UseMakerKey(context.Background(), "op@example.com", pastedText, fpNew)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.DryRun || res.InUse != fpNew || res.Previous != fpDeploy {
		t.Fatalf("result %+v", res)
	}
	got := k.took()[0]
	if got.Method != "POST" || got.Operator != "op@example.com" || got.Body["pem"] != pastedText || got.Body["confirm"] != fpNew ||
		(got.Body["dry_run"] != nil && got.Body["dry_run"] != false) {
		t.Fatalf("call %+v", got)
	}
}

func TestMakerKey_RemoveSendsADelete(t *testing.T) {
	k := &keyServer{code: 200, reply: `{"ok":true,"changed":true,"dry_run":false,"in_use":"` + fpDeploy + `","previous":"` + fpNew + `"}`}
	c := New(k.start(t).URL, "dash-tok")
	res, err := c.RemoveMakerKey(context.Background(), "op@example.com", fpNew)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.InUse != fpDeploy || res.Previous != fpNew || res.App != nil {
		t.Fatalf("result %+v", res)
	}
	got := k.took()[0]
	if got.Method != "DELETE" || got.Token != "dash-tok" || got.Operator != "op@example.com" || got.Body["confirm"] != fpNew || got.Body["pem"] != nil {
		t.Fatalf("call %+v", got)
	}
}

func TestMakerKey_RefusalsComeBackInTheServicesWords(t *testing.T) {
	for _, code := range []int{400, 403, 409, 422, 429, 500, 502, 503} {
		reason := "the service's reason for " + http.StatusText(code)
		k := &keyServer{code: code, reply: `{"error":"` + reason + `"}`}
		c := New(k.start(t).URL, "dash-tok")
		for name, call := range map[string]func() error{
			"check": func() error {
				_, err := c.CheckMakerKey(context.Background(), "op@example.com", pastedText)
				return err
			},
			"use": func() error {
				_, err := c.UseMakerKey(context.Background(), "op@example.com", pastedText, fpNew)
				return err
			},
			"remove": func() error { _, err := c.RemoveMakerKey(context.Background(), "op@example.com", fpNew); return err },
		} {
			var refused *KeyRefused
			err := call()
			if !errors.As(err, &refused) || refused.Status != code || refused.Reason != reason || err.Error() != reason {
				t.Errorf("%s answered %d: %v (%+v)", name, code, err, refused)
			}
		}
	}
	// A refusal without the service's words still says what happened.
	k := &keyServer{code: 502, reply: `<html>bad gateway</html>`}
	_, err := New(k.start(t).URL, "dash-tok").CheckMakerKey(context.Background(), "op@example.com", pastedText)
	var refused *KeyRefused
	if errors.As(err, &refused) || err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("a reply without words: %v", err)
	}
}

func TestMakerKey_TheTokenAndAnOlderService(t *testing.T) {
	k := &keyServer{code: 401, reply: `{"error":"missing or invalid X-Coder-Token"}`}
	_, err := New(k.start(t).URL, "dash-tok").CheckMakerKey(context.Background(), "op@example.com", pastedText)
	var refused *KeyRefused
	if err == nil || errors.As(err, &refused) || !strings.Contains(err.Error(), "CODER_DASHBOARD_TOKEN") {
		t.Fatalf("a refused token: %v", err)
	}
	// Before 0.8.0 there is no /maker/key.
	k = &keyServer{}
	c := New(k.start(t).URL, "dash-tok")
	if _, err := c.CheckMakerKey(context.Background(), "op@example.com", pastedText); !errors.Is(err, ErrNoKeyRoutes) {
		t.Fatalf("check on an older service: %v", err)
	}
	if _, err := c.RemoveMakerKey(context.Background(), "op@example.com", fpNew); !errors.Is(err, ErrNoKeyRoutes) {
		t.Fatalf("remove on an older service: %v", err)
	}
}

func TestMakerKey_RefusesALoginThatCantTravel(t *testing.T) {
	// The operator goes in a header: printable ASCII without spaces, as
	// the service takes it. Anything else is refused before a call.
	k := &keyServer{code: 200, reply: `{"ok":true}`}
	c := New(k.start(t).URL, "dash-tok")
	for _, by := range []string{"", "op example", "opé@example.com", "op@example.com\r\nX-Coder-Token: x", strings.Repeat("a", 255)} {
		if _, err := c.CheckMakerKey(context.Background(), by, pastedText); !errors.Is(err, ErrOperator) {
			t.Errorf("check as %q: %v", by, err)
		}
		if _, err := c.UseMakerKey(context.Background(), by, pastedText, fpNew); !errors.Is(err, ErrOperator) {
			t.Errorf("use as %q: %v", by, err)
		}
		if _, err := c.RemoveMakerKey(context.Background(), by, fpNew); !errors.Is(err, ErrOperator) {
			t.Errorf("remove as %q: %v", by, err)
		}
	}
	if calls := k.took(); len(calls) != 0 {
		t.Fatalf("the service was called: %+v", calls)
	}
}

func TestMakerCheck_ReadsTheHeldKeys(t *testing.T) {
	held := `"held":[{"role":"previous","fingerprint":"` + fpOld + `","accepted":false,"dropped":true},
{"role":"deploy","fingerprint":"` + fpDeploy + `","accepted":true,"dropped":false},
{"role":"previous","fingerprint":"` + fpOld + `","accepted":false,"dropped":false,"error":"github: GET /app: timeout"}]`
	srv, _ := makerServer(t, makerStatusReply, 200, strings.Replace(makerCheckReply, `"notes":`, held+`,"notes":`, 1))
	res, err := New(srv.URL, "dash-tok").CheckMaker(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Held) != 3 {
		t.Fatalf("held %+v", res.Held)
	}
	if h := res.Held[0]; h.Role != "previous" || h.Fingerprint != fpOld || h.Accepted || !h.Dropped || h.Err != "" {
		t.Fatalf("first %+v", h)
	}
	if h := res.Held[1]; h.Role != "deploy" || h.Fingerprint != fpDeploy || !h.Accepted || h.Dropped {
		t.Fatalf("second %+v", h)
	}
	if h := res.Held[2]; h.Err != "github: GET /app: timeout" {
		t.Fatalf("third %+v", h)
	}
	// GitHub refusing the key in use: the held keys come with the reason.
	srv, _ = makerServer(t, makerStatusReply, 502, `{"ok":false,"error":"GitHub didn't accept the maker App's key: github: GET /app answered 401",`+held+`}`)
	_, err = New(srv.URL, "dash-tok").CheckMaker(context.Background())
	var failed *MakerCheckFailed
	if !errors.As(err, &failed) || len(failed.Held) != 3 || failed.Held[1].Role != "deploy" || !failed.Held[1].Accepted {
		t.Fatalf("refused with held keys: %v %+v", err, failed)
	}
}
