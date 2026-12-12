package main

// The dashboard's "to pick up next" comes from the reader's queue
// (GET /api/v1/picks, contract 0.9), and every link goes through the
// reader, which records the open. The reader chooses; the dashboard
// only shows. Without the reader the strip is what it was before: the
// brief's picks from saved items, or the newest saved.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/scheff-of-staff/scheff-of-staff/spa/reader"
)

const (
	pickBeta  = "/go/6e45250835cc6d0d?t=AAAAAAAAAAAAAAAAAAAAAA"
	pickAlpha = "/go/26de53f81ded2ccf?t=BBBBBBBBBBBBBBBBBBBBBB"
	pickGamma = "/go/687676b44cfd8bbc?t=CCCCCCCCCCCCCCCCCCCCCC"
)

const threePicks = `{"queue":158,"unopened":150,"picks":[
	{"title":"Beta story","path":"` + pickBeta + `","url":"https://example.org/beta","source":"web","interest":"Security","score":9,"summary":"Why beta matters today.","new":true},
	{"title":"Alpha story","path":"` + pickAlpha + `","url":"https://example.org/alpha","source":"rss","interest":"Space","score":8,"summary":"Why alpha matters."},
	{"title":"Gamma story","path":"` + pickGamma + `","url":"https://example.org/gamma","source":"web","interest":"","score":7,"summary":""}
]}`

type fakeReader struct {
	mu     sync.Mutex
	status int
	body   string
	seen   []string
}

func (f *fakeReader) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(f.status)
	_, _ = w.Write([]byte(f.body))
}

// picksDashboard is the dashboard over a vault with one saved item (the
// old strip's content), a public reader address, and a reader API:
// f's when api is "", nothing when api is "off", else the given URL.
func picksDashboard(t *testing.T, f *fakeReader, api, public string) *httptest.Server {
	t.Helper()
	root := t.TempDir()
	saved := filepath.Join(root, "07_Reading/saved")
	if err := os.MkdirAll(saved, 0o755); err != nil {
		t.Fatal(err)
	}
	kept := "---\nsaved_at: 2026-11-20T10:00:00.000Z\nurl: \"https://example.org/kept\"\nkind: reading-saved\n---\n\n## Kept item\n\n[Read the source ↗](https://example.org/kept)\n"
	if err := os.WriteFile(filepath.Join(saved, "2026-11-20-kept.md"), []byte(kept), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := readerURL
	readerURL = public
	t.Cleanup(func() { readerURL = prev })

	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	switch api {
	case "off":
	case "":
		rs := httptest.NewServer(http.HandlerFunc(f.handler))
		t.Cleanup(rs.Close)
		a.reader = reader.New(rs.URL, "picks-tok")
	default:
		a.reader = reader.New(api, "picks-tok")
	}
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv
}

// strip is the reading section of the dashboard, heading to footer.
func strip(t *testing.T, body string) string {
	t.Helper()
	i := strings.Index(body, `<h2 class="section">Reading`)
	j := strings.Index(body, `<footer class="dashboard-footer">`)
	if i < 0 || j < i {
		t.Fatalf("no reading section on the dashboard")
	}
	return body[i:j]
}

func TestDashboard_ReadingStripIsTheReadersPicks(t *testing.T) {
	f := &fakeReader{status: 200, body: threePicks}
	srv := picksDashboard(t, f, "", testReaderURL+"/")
	s := strip(t, pageBody(t, srv.URL+"/"))
	mustContain(t, s,
		`href="`+testReaderURL+pickBeta+`"`, `href="`+testReaderURL+pickAlpha+`"`, `href="`+testReaderURL+pickGamma+`"`,
		"Beta story", "Alpha story", "Gamma story",
		"Security", "Space", "Why beta matters today.",
		// 150 unopened, 3 shown.
		"147 more", `href="/reading"`,
		// Hovering says where a pick leads, since its address doesn't.
		"https://example.org/beta",
	)
	if strings.Contains(s, `href="https://example.org/`) {
		t.Error("a pick links straight to its source, so the open isn't recorded")
	}
	if strings.Contains(s, "Kept item") {
		t.Error("the old strip (saved items) shows next to the picks")
	}
	if n := strings.Count(s, `rel="noopener noreferrer"`); n < 3 {
		t.Errorf("picks without rel=noopener noreferrer: %d of 3", n)
	}
	if n := strings.Count(s, `class="reading-new"`); n != 1 {
		t.Errorf("new markers = %d, want 1 (only Beta is new)", n)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.seen) != 1 || f.seen[0] != "GET /api/v1/picks?n=3 Bearer picks-tok" {
		t.Fatalf("the reader was asked %v", f.seen)
	}
}

// The reader's text comes from the web: it is shown, never run.
func TestDashboard_PickTextIsEscaped(t *testing.T) {
	f := &fakeReader{status: 200, body: `{"queue":1,"unopened":1,"picks":[
		{"title":"<script>alert(1)</script>","path":"` + pickBeta + `","url":"javascript:alert(2)","interest":"<b>x</b>","summary":"<img src=x onerror=alert(3)>"}]}`}
	srv := picksDashboard(t, f, "", testReaderURL)
	s := strip(t, pageBody(t, srv.URL+"/"))
	for _, bad := range []string{"<script>alert(1)", "<b>x</b>", "<img src=x", `href="javascript:`} {
		if strings.Contains(s, bad) {
			t.Errorf("unescaped %q", bad)
		}
	}
	mustContain(t, s, "&lt;script&gt;alert(1)&lt;/script&gt;", `href="`+testReaderURL+pickBeta+`"`)
}

// A pick whose path isn't a tracked link never becomes a link.
func TestDashboard_OnlyTrackedLinksAreLinked(t *testing.T) {
	f := &fakeReader{status: 200, body: `{"queue":3,"unopened":3,"picks":[
		{"title":"Evil one","path":"@evil.example/","url":"https://example.org/1"},
		{"title":"Evil two","path":"//evil.example/x","url":"https://example.org/2"},
		{"title":"Good one","path":"` + pickBeta + `","url":"https://example.org/3"}]}`}
	srv := picksDashboard(t, f, "", testReaderURL)
	s := strip(t, pageBody(t, srv.URL+"/"))
	if strings.Contains(s, "evil.example") || strings.Contains(s, "Evil") {
		t.Fatalf("a pick that isn't a tracked link was shown: %s", s)
	}
	mustContain(t, s, "Good one", `href="`+testReaderURL+pickBeta+`"`)
}

// Everything opened is good news, not a reason to show old saved items.
func TestDashboard_ReadingStripWhenEverythingIsOpened(t *testing.T) {
	f := &fakeReader{status: 200, body: `{"queue":12,"unopened":0,"picks":[]}`}
	srv := picksDashboard(t, f, "", testReaderURL)
	s := strip(t, pageBody(t, srv.URL+"/"))
	mustContain(t, s, "opened everything", `href="/reading"`)
	if strings.Contains(s, "Kept item") || strings.Contains(s, "reading-strip") {
		t.Errorf("an empty answer fell back to the old strip: %s", s)
	}
}

func TestDashboard_ReadingStripWhenTheQueueIsEmpty(t *testing.T) {
	f := &fakeReader{status: 200, body: `{"queue":0,"unopened":0,"picks":[]}`}
	srv := picksDashboard(t, f, "", testReaderURL)
	s := strip(t, pageBody(t, srv.URL+"/"))
	mustContain(t, s, "queue is empty")
	if strings.Contains(s, "opened everything") {
		t.Error("an empty queue reads as a finished one")
	}
}

// No reader, a reader that is down, one that refuses the token, or no
// public address to link to: the strip is what it was before.
func TestDashboard_WithoutPicksTheOldStripStays(t *testing.T) {
	picks := func() *fakeReader { return &fakeReader{status: 200, body: threePicks} }
	for _, c := range []struct {
		name        string
		reader      *fakeReader
		api, public string
	}{
		{"no picks token", nil, "off", testReaderURL},
		{"reader down", nil, "http://127.0.0.1:1", testReaderURL},
		{"token refused", &fakeReader{status: 401, body: `{"error":"picks token required"}`}, "", testReaderURL},
		{"reader too old", &fakeReader{status: 404, body: `not found`}, "", testReaderURL},
		{"no public address", picks(), "", ""},
		{"address is not a web address", picks(), "", "javascript:alert(1)"},
		{"address has no host", picks(), "", "https:///x"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := picksDashboard(t, c.reader, c.api, c.public)
			s := strip(t, pageBody(t, srv.URL+"/"))
			if !strings.Contains(s, "Kept item") || !strings.Contains(s, `href="https://example.org/kept"`) {
				t.Errorf("the saved strip is gone: %s", s)
			}
			if strings.Contains(s, "/go/") {
				t.Error("picks shown")
			}
		})
	}
}

// A pick opens in a new tab, where the reader records the open. The
// dashboard you come back to must not still show it: after a pick is
// followed the page asks for the strip again and swaps it in, the way
// it already refreshes after a new brief.
func TestDashboard_StripRefreshesAfterAPickIsFollowed(t *testing.T) {
	f := &fakeReader{status: 200, body: threePicks}
	srv := picksDashboard(t, f, "", testReaderURL)
	body := pageBody(t, srv.URL+"/")
	s := strip(t, body)
	mustContain(t, s,
		`<div id="reading-picks">`,
		// The refresher: fetch the page again, take only the strip.
		`hx-get="/"`, `hx-trigger="pick-opened from:body"`,
		`hx-select="#reading-picks"`, `hx-target="#reading-picks"`, `hx-swap="outerHTML"`,
	)
	if n := strings.Count(s, "<a data-pick "); n != 3 {
		t.Errorf("picks marked for the refresh = %d, want 3", n)
	}
	if strings.Count(body, `id="reading-picks"`) != 1 {
		t.Error("the strip's id is not unique on the page")
	}
	// The page's script: a followed pick asks again shortly after, and
	// once more when the tab is looked at again.
	mustContain(t, body, `'pick-opened'`, "visibilitychange", "'click'", "'auxclick'", "#reading-picks a[data-pick]")

	// What comes back is the reader's answer at that moment: the opened
	// pick gone, the next one in.
	f.mu.Lock()
	f.body = `{"queue":158,"unopened":149,"picks":[
		{"title":"Alpha story","path":"` + pickAlpha + `","url":"https://example.org/alpha","interest":"Space"},
		{"title":"Gamma story","path":"` + pickGamma + `","url":"https://example.org/gamma"},
		{"title":"Delta story","path":"/go/aaaaaaaaaaaaaaaa?t=DDDDDDDDDDDDDDDDDDDDDD","url":"https://example.org/delta"}]}`
	f.mu.Unlock()
	again := strip(t, pageBody(t, srv.URL+"/"))
	if strings.Contains(again, "Beta story") || !strings.Contains(again, "Delta story") {
		t.Errorf("the strip didn't move on: %s", again)
	}
}

// Saved items (the older strip) link straight to their sources: there
// is no open to wait for, so nothing marks them for a refresh.
func TestDashboard_TheOlderStripAsksForNoRefresh(t *testing.T) {
	srv := picksDashboard(t, nil, "off", testReaderURL)
	s := strip(t, pageBody(t, srv.URL+"/"))
	mustContain(t, s, "Kept item", `<div id="reading-picks">`)
	if strings.Contains(s, "data-pick") {
		t.Error("a saved item is marked as a pick")
	}
}
