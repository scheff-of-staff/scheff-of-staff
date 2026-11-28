package main

// Research is optional: it needs the research network (forager and
// scheff-runner), which the demo leaves out. Without its webhook token
// the Projects page says so instead of offering a form that can only
// fail, and the endpoint answers with the same note.

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func researchServer(t *testing.T, token string) *httptest.Server {
	t.Helper()
	a := newApp(t.TempDir(), "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	a.forwarder.ResearchCreateToken = token
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestProjectsPageHidesResearchFormWithoutToken(t *testing.T) {
	srv := researchServer(t, "")
	resp, err := http.Get(srv.URL + "/projects")
	if err != nil {
		t.Fatal(err)
	}
	page := html.UnescapeString(body(t, resp))
	if strings.Contains(page, `hx-post="/api/research-create"`) {
		t.Error("the research form is shown although research isn't set up")
	}
	if !strings.Contains(page, "Research isn't set up here") {
		t.Error("the page should say why there is no research form")
	}
}

func TestProjectsPageShowsResearchFormWithToken(t *testing.T) {
	srv := researchServer(t, "tok")
	resp, err := http.Get(srv.URL + "/projects")
	if err != nil {
		t.Fatal(err)
	}
	page := html.UnescapeString(body(t, resp))
	if !strings.Contains(page, `hx-post="/api/research-create"`) {
		t.Error("the research form is missing")
	}
	if strings.Contains(page, "Research isn't set up here") {
		t.Error("the not-set-up note shows although research is set up")
	}
}

func TestResearchCreateWithoutTokenSaysNotSetUp(t *testing.T) {
	srv := researchServer(t, "")
	resp, err := http.PostForm(srv.URL+"/api/research-create", url.Values{"title": {"A question"}, "level": {"brief"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := html.UnescapeString(body(t, resp)); !strings.Contains(got, "Research isn't set up here") {
		t.Errorf("got %q", got)
	}
}
