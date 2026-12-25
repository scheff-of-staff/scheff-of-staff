package coder

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

const makerStatusReply = `{"on":true,"app_id":"7","installation_id":"77","owner":"my-org","key":"set","created":1}`

const makerCheckReply = `{"ok":false,"checked_at":"2026-12-07T12:00:00Z",
"app":{"id":7,"slug":"my-org-maker","name":"my-org maker","owner":"my-org","url":"https://github.com/apps/my-org-maker",
"settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker","permissions":{"administration":"write","contents":"write","metadata":"read"}},
"installation":{"id":77,"account":"my-org","repository_selection":"selected","permissions":{"administration":"write","contents":"write","metadata":"read"}},
"notes":["installed on selected repositories only: a repository it creates may be outside them"]}`

// makerServer answers GET /maker and POST /maker/check as told, after
// the token; anything else is 404, as the service's mux would answer.
func makerServer(t *testing.T, status string, checkCode int, check string) (*httptest.Server, *[]string) {
	t.Helper()
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Coder-Token") != "dash-tok" {
			w.WriteHeader(401)
			return
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "GET /maker":
			if status == "" {
				w.WriteHeader(404)
				return
			}
			_, _ = io.WriteString(w, status)
		case "POST /maker/check":
			if checkCode == 0 {
				w.WriteHeader(404)
				return
			}
			w.WriteHeader(checkCode)
			_, _ = io.WriteString(w, check)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestMaker_ReadsTheStatusAndTheCheck(t *testing.T) {
	srv, calls := makerServer(t, makerStatusReply, 200, makerCheckReply)
	c := New(srv.URL, "dash-tok")
	st, err := c.Maker(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.On || st.AppID != "7" || st.InstallationID != "77" || st.Owner != "my-org" || st.Key != "set" || st.Created != 1 {
		t.Fatalf("status %+v", st)
	}
	res, err := c.CheckMaker(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.App == nil || res.App.Slug != "my-org-maker" || res.App.Permissions["administration"] != "write" ||
		res.App.SettingsURL != "https://github.com/organizations/my-org/settings/apps/my-org-maker" {
		t.Fatalf("app %+v", res.App)
	}
	if res.Installation == nil || res.Installation.ID != 77 || res.Installation.RepositorySelection != "selected" || len(res.Notes) != 1 || res.CheckedAt == "" {
		t.Fatalf("installation %+v, notes %v", res.Installation, res.Notes)
	}
	if len(*calls) != 2 || (*calls)[0] != "GET /maker" || (*calls)[1] != "POST /maker/check" {
		t.Fatalf("calls %v", *calls)
	}
}

func TestMaker_AnOlderServiceAndGitHubRefusing(t *testing.T) {
	// A service older than 0.5.0 has neither route.
	srv, _ := makerServer(t, "", 0, "")
	c := New(srv.URL, "dash-tok")
	if _, err := c.Maker(context.Background()); !errors.Is(err, ErrNoMaker) {
		t.Fatalf("status from an older service: %v", err)
	}
	if _, err := c.CheckMaker(context.Background()); !errors.Is(err, ErrNoMaker) {
		t.Fatalf("check on an older service: %v", err)
	}
	// GitHub knows the App but not the installation: the reason and
	// the App come back together.
	srv, _ = makerServer(t, makerStatusReply, 502,
		`{"ok":false,"app":{"id":7,"slug":"my-org-maker","name":"my-org maker","owner":"my-org"},"error":"GitHub has no installation 77 for this App: github: GET /app/installations/77 answered 404"}`)
	c = New(srv.URL, "dash-tok")
	var failed *MakerCheckFailed
	_, err := c.CheckMaker(context.Background())
	if !errors.As(err, &failed) || failed.App == nil || failed.App.Slug != "my-org-maker" || failed.Reason == "" {
		t.Fatalf("installation unknown: %v", err)
	}
	// The key refused: no App yet.
	srv, _ = makerServer(t, makerStatusReply, 502, `{"ok":false,"error":"GitHub didn't accept the maker App's key: github: GET /app answered 401"}`)
	c = New(srv.URL, "dash-tok")
	if _, err := c.CheckMaker(context.Background()); !errors.As(err, &failed) || failed.App != nil || failed.Reason != "GitHub didn't accept the maker App's key: github: GET /app answered 401" {
		t.Fatalf("key refused: %v", err)
	}
	// New projects off: a refusal, like the other routes'.
	srv, _ = makerServer(t, `{"on":false,"off":"the maker App is not configured"}`, 503, `{"error":"new projects are off: the maker App is not configured"}`)
	c = New(srv.URL, "dash-tok")
	st, err := c.Maker(context.Background())
	if err != nil || st.On || st.Off != "the maker App is not configured" {
		t.Fatalf("off status %+v %v", st, err)
	}
	var refused *Refused
	if _, err := c.CheckMaker(context.Background()); !errors.As(err, &refused) || refused.Reason != "new projects are off: the maker App is not configured" {
		t.Fatalf("check while off: %v", err)
	}
}
