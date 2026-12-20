package main

// A capture's controls are in its detail window as well as on its row:
// status, and the project it belongs to (link, create, dismiss, pick).
// An action from the window answers with the window's controls drawn
// again and, out of band, the capture's row in the list behind it, so
// both say the new state without a reload. A failed action leaves both
// alone and puts the message at the control that was used.

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// windowGet is the detail window's fragment for a vault path.
func windowGet(t *testing.T, base, rel string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+"/item?path="+url.QueryEscape(rel), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("HX-Request", "true")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d\n%s", rel, resp.StatusCode, got)
	}
	return got
}

func TestWindow_CaptureWithSuggestionShowsItsControls(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	win := windowGet(t, srv.URL, capSuggest)
	actions := between(t, win, `<div id="detail-actions"`, `<div class="markdown-body">`)
	for _, want := range []string{
		// Status: the same actions as the row, aimed at the window.
		`hx-post="/api/update-capture"`, `name="status" value="done"`, `name="status" value="deferred"`,
		`<select name="status"`, `hx-target="#detail-actions"`, `hx-swap="outerHTML"`,
		// The project suggestion with its three answers and the picker.
		"Looks like project <strong>" + projSlug + "</strong>", `name="action" value="confirm"`,
		`name="action" value="reject"`, `name="action" value="change"`, `<option value="` + projSlug + `">`,
		// Result slots, for the failure path.
		`class="status-result"`, `class="resolve-result"`,
	} {
		if !strings.Contains(actions, want) {
			t.Errorf("the window's controls lack %s:\n%s", want, actions)
		}
	}
	// The block says its forms come from the window (they inherit it),
	// so the answer is the window's controls and not a bare row.
	if !strings.HasPrefix(actions, `<div id="detail-actions" hx-vals='{"row":"window"}'`) {
		t.Errorf("the block doesn't name the window:\n%s", actions[:80])
	}
	if !strings.Contains(win, `class="detail-header"`) || !strings.Contains(win, "Rack idea") {
		t.Error("the window lost its header or the note")
	}
}

func TestWindow_LinkedCaptureShowsTheProjectAndNoBanner(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	win := windowGet(t, srv.URL, capLinked)
	if !strings.Contains(win, `href="/project?slug=`+projSlug+`"`) {
		t.Error("no link to the project")
	}
	for _, unwanted := range []string{"Looks like", "Link to a project", `name="action"`} {
		if strings.Contains(win, unwanted) {
			t.Errorf("a linked capture still offers %q", unwanted)
		}
	}
}

func TestWindow_UnlinkedCaptureOffersAPicker(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	win := windowGet(t, srv.URL, capOpen)
	for _, want := range []string{"Link to a project", `name="action" value="change"`, `name="action" value="new"`, `<option value="` + projSlug + `">`} {
		if !strings.Contains(win, want) {
			t.Errorf("the window lacks %s", want)
		}
	}
	if strings.Contains(win, "Looks like") {
		t.Error("a banner with no suggestion")
	}
}

func TestWindow_OnlyCapturesGetControls(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	for _, rel := range []string{"05_Briefs/2026-11-30-morning-brief.md", "04_Projects/home-lab.md"} {
		win := windowGet(t, srv.URL, rel)
		if strings.Contains(win, "detail-actions") || strings.Contains(win, "/api/update-capture") {
			t.Errorf("%s: controls on something that isn't a capture", rel)
		}
	}
}

func TestWindow_StatusChangeUpdatesTheWindowAndTheRow(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	resp, got := htmxPost(t, srv.URL+"/api/update-capture", url.Values{
		"capture_path": {capOpen}, "status": {"done"}, "row": {"window"},
	})
	if resp.StatusCode != http.StatusOK || resp.Header.Get("HX-Retarget") != "" {
		t.Fatalf("status %d, retarget %q:\n%s", resp.StatusCode, resp.Header.Get("HX-Retarget"), got)
	}
	assertNoReload(t, got)
	// The window's controls, in the new state, saying what changed.
	actions := got[:strings.Index(got, "<li")]
	if !strings.Contains(actions, `<div id="detail-actions"`) || !strings.Contains(actions, `name="status" value="open"`) {
		t.Errorf("a done capture should offer reopen:\n%s", actions)
	}
	if !strings.Contains(got, "Status: <strong>done</strong>") {
		t.Errorf("the window should say what changed:\n%s", got)
	}
	// And the row behind it, out of band, under its stable id.
	tag := liTag(t, got)
	if !strings.Contains(tag, `id="`+captureRowID(capOpen)+`"`) || !strings.Contains(tag, `hx-swap-oob="outerHTML"`) {
		t.Errorf("the row isn't an out-of-band swap by id: %s", tag)
	}
	if !strings.Contains(tag, "done") {
		t.Errorf("the row isn't marked done: %s", tag)
	}
	if strings.Count(got, "<li") != 1 {
		t.Errorf("want exactly one row:\n%s", got)
	}
}

func TestWindow_ResolveUpdatesTheWindowAndTheRow(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	resp, got := htmxPost(t, srv.URL+"/api/resolve-capture", url.Values{
		"capture_path": {capSuggest}, "action": {"confirm"}, "slug": {projSlug}, "row": {"window"},
	})
	if resp.StatusCode != http.StatusOK || resp.Header.Get("HX-Retarget") != "" {
		t.Fatalf("status %d, retarget %q:\n%s", resp.StatusCode, resp.Header.Get("HX-Retarget"), got)
	}
	assertNoReload(t, got)
	if strings.Contains(got, "Looks like") {
		t.Errorf("the suggestion should be gone once linked:\n%s", got)
	}
	if !strings.Contains(got, `href="/project?slug=`+projSlug+`"`) || !strings.Contains(got[strings.Index(got, "<li"):], "→ "+projSlug) {
		t.Errorf("the window should link the project and the row should name it:\n%s", got)
	}
	if !strings.Contains(got, "Linked to project") {
		t.Errorf("the window should say what changed:\n%s", got)
	}
	if tag := liTag(t, got); !strings.Contains(tag, `id="`+captureRowID(capSuggest)+`"`) || !strings.Contains(tag, `hx-swap-oob="outerHTML"`) {
		t.Errorf("the row isn't an out-of-band swap by id: %s", tag)
	}
}

func TestWindow_FailureStaysAtTheControl(t *testing.T) {
	srv, wf := newInPlaceServer(t)
	wf.fail = true
	for _, c := range []struct {
		path, slot string
		form       url.Values
	}{
		{"/api/update-capture", "status-result", url.Values{"capture_path": {capOpen}, "status": {"done"}, "row": {"window"}}},
		{"/api/resolve-capture", "resolve-result", url.Values{"capture_path": {capSuggest}, "action": {"confirm"}, "slug": {projSlug}, "row": {"window"}}},
	} {
		resp, got := htmxPost(t, srv.URL+c.path, c.form)
		if want := "next ." + c.slot; resp.Header.Get("HX-Retarget") != want {
			t.Errorf("%s: HX-Retarget = %q, want %q", c.path, resp.Header.Get("HX-Retarget"), want)
		}
		if strings.Contains(got, "<li") || strings.Contains(got, "detail-actions") || !strings.Contains(got, "form-result err") {
			t.Errorf("%s: a failure must only carry the message:\n%s", c.path, got)
		}
	}
}

func TestRowsCarryTheirStableIDs(t *testing.T) {
	srv, wf := newInPlaceServer(t)
	setFrontMatter(wf.root, capLinked, map[string]string{"status": "done"})
	page := pageBody(t, srv.URL+"/inbox?view=all")
	for _, rel := range []string{capOpen, capSuggest, capLinked} {
		if !strings.Contains(page, `<li id="`+captureRowID(rel)+`"`) {
			t.Errorf("no row with the id of %s", rel)
		}
	}
	// Not an out-of-band swap on the page itself.
	if strings.Contains(page, "hx-swap-oob") {
		t.Error("the page's rows carry the out-of-band mark")
	}
	// The id is short, safe in markup, and the same each time.
	if id := captureRowID(capOpen); !regexp.MustCompile(`^cap-[0-9a-f]{12}$`).MatchString(id) || id != captureRowID(capOpen) {
		t.Errorf("odd id %q", id)
	}
	if captureRowID(capOpen) == captureRowID(capSuggest) {
		t.Error("two captures share an id")
	}
}

func TestWindow_RowActionsStillAnswerWithTheRow(t *testing.T) {
	// The row's own controls keep working as before: no window, no
	// out-of-band mark.
	srv, _ := newInPlaceServer(t)
	_, got := htmxPost(t, srv.URL+"/api/update-capture", url.Values{
		"capture_path": {capOpen}, "status": {"done"}, "row": {"active"},
	})
	if strings.Contains(got, "detail-actions") || strings.Contains(got, "hx-swap-oob") {
		t.Errorf("a row action answered with the window's parts:\n%s", got)
	}
}
