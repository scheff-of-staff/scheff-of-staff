package coder

// Making the maker App from the dashboard (scheff-coder 0.9.0): GET
// /maker's App fields, the manifest the page posts to GitHub, and the
// code GitHub sends back, traded by the service for the App and its
// key. Both calls carry the dashboard's token and the signed-in
// operator; a refusal comes back in the service's words, with the App
// it won't use when GitHub made one.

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
	"time"
)

const (
	appReturn = "https://dash.example/coding/setup/maker-app/created"
	appCode   = "code-for-tests-0123"
)

const makerAppStatusReply = `{"on":false,"off":"the maker App my-org-maker isn't installed on my-org yet","app_id":"901","installation_id":"",
"installed":false,"owner":"my-org","key":"set","created":0,"key_writes":"on","app_writes":"on","app_source":"dashboard","deploy_app_id":"7",
"app_slug":"my-org-maker","app_name":"my-org-maker","app_created_at":"2026-12-29T14:03:00Z","app_created_by":"op@example.com",
"settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker","install_url":"https://github.com/apps/my-org-maker/installations/new",
"key_source":"dashboard","fingerprint":"` + fpNew + `","deploy_fingerprint":"` + fpDeploy + `","previous_fingerprint":"","key_problem":"",
"history":[{"at":"2026-12-29T14:03:00Z","action":"app-created","by":"op@example.com","app":"901","slug":"my-org-maker","fingerprint":"` + fpNew + `","ok":true,
"reason":"in use instead of the deploy's App 7, which stays configured: removing this App goes back to it"}]}`

const manifestReply = `{"post_to":"https://github.com/organizations/my-org/settings/apps/new","manifest":"{\"name\":\"my-org-maker\"}",
"owner":"my-org","name":"my-org-maker"}`

const appMadeReply = `{"ok":true,"changed":true,"fingerprint":"` + fpNew + `","replaced":"7",
"app":{"id":901,"slug":"my-org-maker","name":"my-org-maker","owner":"my-org","url":"https://github.com/apps/my-org-maker",
"settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker","install_url":"https://github.com/apps/my-org-maker/installations/new"}}`

// appCall is one request the fake service took on /maker/app...
type appCall struct {
	Method, Path, Token, Operator, ContentType string
	Body                                       map[string]any
}

// appServer plays scheff-coder 0.9.0's two App routes: it records each
// call and answers code with reply; code 0 is 404, a service older
// than 0.9.0.
type appServer struct {
	mu    sync.Mutex
	calls []appCall
	code  int
	reply string
	delay time.Duration
}

func (s *appServer) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := appCall{Method: r.Method, Path: r.URL.Path, Token: r.Header.Get("X-Coder-Token"), Operator: r.Header.Get(OperatorHeader),
			ContentType: r.Header.Get("Content-Type")}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &c.Body)
		s.mu.Lock()
		s.calls = append(s.calls, c)
		code, reply, delay := s.code, s.reply, s.delay
		s.mu.Unlock()
		time.Sleep(delay)
		if code == 0 || !strings.HasPrefix(r.URL.Path, "/maker/app") {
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

func (s *appServer) took() []appCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]appCall(nil), s.calls...)
}

func TestMakerApp_ReadsWhereTheAppCameFrom(t *testing.T) {
	srv, _ := makerServer(t, makerAppStatusReply, 0, "")
	m, err := New(srv.URL, "dash-tok").Maker(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if m.On || m.Installed || m.AppID != "901" || m.AppWrites != "on" || m.AppSource != "dashboard" || m.DeployAppID != "7" {
		t.Fatalf("status %+v", m)
	}
	if m.AppSlug != "my-org-maker" || m.AppName != "my-org-maker" || m.AppCreatedAt != "2026-12-29T14:03:00Z" || m.AppCreatedBy != "op@example.com" {
		t.Fatalf("the App made here: %+v", m)
	}
	if m.SettingsURL != "https://github.com/organizations/my-org/settings/apps/my-org-maker" ||
		m.InstallURL != "https://github.com/apps/my-org-maker/installations/new" {
		t.Fatalf("GitHub's pages: %q, %q", m.SettingsURL, m.InstallURL)
	}
	if len(m.History) != 1 || m.History[0].Action != "app-created" || m.History[0].Slug != "my-org-maker" || m.History[0].App != "901" {
		t.Fatalf("history %+v", m.History)
	}
	// A service older than 0.9.0 says nothing of where its App came from.
	srv, _ = makerServer(t, makerKeyStatusReply, 0, "")
	m, err = New(srv.URL, "dash-tok").Maker(context.Background())
	if err != nil || m.AppWrites != "" || m.AppSource != "" || !m.On {
		t.Fatalf("0.8.0: %+v, %v", m, err)
	}
}

func TestMakerApp_TheManifestIsAskedForAsTheOperatorWithTheReturn(t *testing.T) {
	s := &appServer{code: 200, reply: manifestReply}
	c := New(s.start(t).URL, "dash-tok")
	m, err := c.MakerAppManifest(context.Background(), "op@example.com", appReturn)
	if err != nil {
		t.Fatal(err)
	}
	if m.PostTo != "https://github.com/organizations/my-org/settings/apps/new" || m.Manifest != `{"name":"my-org-maker"}` ||
		m.Owner != "my-org" || m.Name != "my-org-maker" {
		t.Fatalf("manifest %+v", m)
	}
	calls := s.took()
	if len(calls) != 1 {
		t.Fatalf("calls %+v", calls)
	}
	if got := calls[0]; got.Method != "POST" || got.Path != "/maker/app/manifest" || got.Token != "dash-tok" || got.Operator != "op@example.com" ||
		got.ContentType != "application/json" || got.Body["redirect_url"] != appReturn || len(got.Body) != 1 {
		t.Fatalf("sent %+v", got)
	}
}

func TestMakerApp_TheCodeGoesToTheServiceOnce(t *testing.T) {
	s := &appServer{code: 200, reply: appMadeReply}
	c := New(s.start(t).URL, "dash-tok")
	made, err := c.CreateMakerApp(context.Background(), "op@example.com", appCode)
	if err != nil {
		t.Fatal(err)
	}
	if made.Fingerprint != fpNew || made.Replaced != "7" || made.App == nil || made.App.ID != 901 || made.App.Slug != "my-org-maker" ||
		made.App.InstallURL != "https://github.com/apps/my-org-maker/installations/new" ||
		made.App.SettingsURL != "https://github.com/organizations/my-org/settings/apps/my-org-maker" {
		t.Fatalf("made %+v (%+v)", made, made.App)
	}
	calls := s.took()
	if len(calls) != 1 {
		t.Fatalf("calls %+v", calls)
	}
	if got := calls[0]; got.Method != "POST" || got.Path != "/maker/app" || got.Token != "dash-tok" || got.Operator != "op@example.com" ||
		got.Body["code"] != appCode || len(got.Body) != 1 {
		t.Fatalf("sent %+v", got)
	}
}

func TestMakerApp_RefusalsComeBackInTheServicesWords(t *testing.T) {
	for _, code := range []int{400, 403, 409, 422, 429, 500, 502, 503} {
		reason := "the service's reason for " + http.StatusText(code)
		s := &appServer{code: code, reply: `{"error":"` + reason + `"}`}
		c := New(s.start(t).URL, "dash-tok")
		for name, call := range map[string]func() error{
			"manifest": func() error {
				_, err := c.MakerAppManifest(context.Background(), "op@example.com", appReturn)
				return err
			},
			"create": func() error { _, err := c.CreateMakerApp(context.Background(), "op@example.com", appCode); return err },
		} {
			var refused *KeyRefused
			err := call()
			if !errors.As(err, &refused) || refused.Status != code || refused.Reason != reason || err.Error() != reason || refused.Stray != nil {
				t.Errorf("%s answered %d: %v (%+v)", name, code, err, refused)
			}
		}
	}
	// An App GitHub made that the service won't use: named, with its page.
	s := &appServer{code: 422, reply: `{"error":"GitHub made the App other-maker, but it is on other-org, and new projects are made in my-org. This service won't use it: delete it on its settings page",
"app":{"slug":"other-maker","owner":"other-org","settings_url":"https://github.com/organizations/other-org/settings/apps/other-maker"}}`}
	_, err := New(s.start(t).URL, "dash-tok").CreateMakerApp(context.Background(), "op@example.com", appCode)
	var refused *KeyRefused
	if !errors.As(err, &refused) || refused.Status != 422 || !strings.HasPrefix(refused.Reason, "GitHub made the App other-maker") || refused.Stray == nil {
		t.Fatalf("a stray App: %v (%+v)", err, refused)
	}
	if st := refused.Stray; st.Slug != "other-maker" || st.Owner != "other-org" || st.SettingsURL != "https://github.com/organizations/other-org/settings/apps/other-maker" {
		t.Fatalf("stray %+v", st)
	}
	// A refusal without the service's words still says what happened.
	s = &appServer{code: 502, reply: `<html>bad gateway</html>`}
	_, err = New(s.start(t).URL, "dash-tok").CreateMakerApp(context.Background(), "op@example.com", appCode)
	if errors.As(err, &refused) || err == nil || err.Error() != "the coding service answered HTTP 502" {
		t.Fatalf("a reply without words: %v", err)
	}
}

func TestMakerApp_TheTokenAndAnOlderService(t *testing.T) {
	s := &appServer{code: 401, reply: `{"error":"missing or invalid X-Coder-Token"}`}
	_, err := New(s.start(t).URL, "dash-tok").CreateMakerApp(context.Background(), "op@example.com", appCode)
	var refused *KeyRefused
	if err == nil || errors.As(err, &refused) || !strings.Contains(err.Error(), "CODER_DASHBOARD_TOKEN") {
		t.Fatalf("a refused token: %v", err)
	}
	// Before 0.9.0 there are no App routes: 404, or 405 behind a route
	// that takes another method.
	for _, code := range []int{0, http.StatusMethodNotAllowed} {
		s := &appServer{code: code, reply: ""}
		if code == http.StatusMethodNotAllowed {
			s.reply = `{"error":"method not allowed"}`
		}
		c := New(s.start(t).URL, "dash-tok")
		if _, err := c.MakerAppManifest(context.Background(), "op@example.com", appReturn); !errors.Is(err, ErrNoAppRoutes) {
			t.Errorf("%d, manifest: %v", code, err)
		}
		if _, err := c.CreateMakerApp(context.Background(), "op@example.com", appCode); !errors.Is(err, ErrNoAppRoutes) {
			t.Errorf("%d, create: %v", code, err)
		}
	}
}

func TestMakerApp_RefusesALoginThatCantTravel(t *testing.T) {
	s := &appServer{code: 200, reply: appMadeReply}
	c := New(s.start(t).URL, "dash-tok")
	for _, by := range []string{"", "op example", "opé@example.com", "op@example.com\r\nX-Coder-Token: x"} {
		if _, err := c.MakerAppManifest(context.Background(), by, appReturn); !errors.Is(err, ErrOperator) {
			t.Errorf("manifest as %q: %v", by, err)
		}
		if _, err := c.CreateMakerApp(context.Background(), by, appCode); !errors.Is(err, ErrOperator) {
			t.Errorf("create as %q: %v", by, err)
		}
	}
	if calls := s.took(); len(calls) != 0 {
		t.Fatalf("the service was called: %+v", calls)
	}
}

func TestMakerApp_TheTradeWaitsAsLongAsTheServiceMayAskGitHub(t *testing.T) {
	// The service bounds its GitHub call at 20 s, past the client's usual
	// timeout: an App GitHub made must not look lost.
	s := &appServer{code: 200, reply: appMadeReply, delay: 300 * time.Millisecond}
	c := New(s.start(t).URL, "dash-tok")
	c.HTTP.Timeout = 50 * time.Millisecond
	if made, err := c.CreateMakerApp(context.Background(), "op@example.com", appCode); err != nil || made.App == nil {
		t.Fatalf("%+v, %v", made, err)
	}
	if c.HTTP.Timeout != 50*time.Millisecond {
		t.Fatalf("the client's own timeout changed: %v", c.HTTP.Timeout)
	}
}

func TestMakerCheck_AnAppNotYetInstalledComesWithItsInstallPage(t *testing.T) {
	srv, _ := makerServer(t, makerAppStatusReply, 502, `{"ok":false,
"app":{"id":901,"slug":"my-org-maker","name":"my-org-maker","owner":"my-org","settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker"},
"error":"the maker App my-org-maker isn't installed on my-org yet: install it on GitHub (All repositories), then Check on GitHub",
"install_url":"https://github.com/apps/my-org-maker/installations/new","held":[]}`)
	_, err := New(srv.URL, "dash-tok").CheckMaker(context.Background())
	var failed *MakerCheckFailed
	if !errors.As(err, &failed) || failed.App == nil || failed.App.Slug != "my-org-maker" ||
		failed.InstallURL != "https://github.com/apps/my-org-maker/installations/new" || !strings.Contains(failed.Reason, "isn't installed") {
		t.Fatalf("not installed: %v (%+v)", err, failed)
	}
}

func TestMakerApp_ARefusalWithoutWordsSaysWhatHappened(t *testing.T) {
	// JSON, but none of the service's words: the status, never a refusal
	// with nothing to say.
	s := &appServer{code: 409, reply: `{"app":{"slug":"my-org-maker"}}`}
	_, err := New(s.start(t).URL, "dash-tok").CreateMakerApp(context.Background(), "op@example.com", appCode)
	var refused *KeyRefused
	if errors.As(err, &refused) || err == nil || err.Error() != "the coding service answered HTTP 409" {
		t.Fatalf("a refusal without words: %v", err)
	}
}

func TestMakerApp_AnAnswerThatIsntJSONIsNoApp(t *testing.T) {
	s := &appServer{code: 200, reply: `<html>ok</html>`}
	c := New(s.start(t).URL, "dash-tok")
	if made, err := c.CreateMakerApp(context.Background(), "op@example.com", appCode); made != nil || err == nil ||
		!strings.HasPrefix(err.Error(), "unexpected reply from the coding service") {
		t.Fatalf("create: %+v, %v", made, err)
	}
	if m, err := c.MakerAppManifest(context.Background(), "op@example.com", appReturn); m != nil || err == nil ||
		!strings.HasPrefix(err.Error(), "unexpected reply from the coding service") {
		t.Fatalf("manifest: %+v, %v", m, err)
	}
}

func TestMakerApp_ReadsAnInstalledApp(t *testing.T) {
	srv, _ := makerServer(t, strings.Replace(makerAppStatusReply, `"installed":false`, `"installed":true`, 1), 0, "")
	m, err := New(srv.URL, "dash-tok").Maker(context.Background())
	if err != nil || !m.Installed {
		t.Fatalf("installed: %+v, %v", m, err)
	}
}
