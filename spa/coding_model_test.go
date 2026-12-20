package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
)

// The coding page shows the model and effort the next run uses, and
// lets the operator change them where the brief or a reply can change:
// before approval, and on their turn. Never while a run works.

func withChoices(f *fakeCoder) {
	for _, d := range f.tasks {
		d.Task.Model, d.Task.Effort = "coding-best", "high"
		d.Choices = &coder.Choices{Models: []string{"coding-best", "coding-fast"}, Efforts: []string{"", "low", "medium", "high", "xhigh", "max"}}
	}
}

func TestCodingPage_ShowsTheModelAndEffort(t *testing.T) {
	srv, f := codingServer(t, "")
	withChoices(f)
	for _, slug := range []string{"fresh", "hub-tidy", "busy"} {
		_, body := getBody(t, http.DefaultClient, srv.URL+"/project?slug="+slug)
		mustContain(t, body, `<span class="coding-model" title="The model and effort the next run uses">coding-best · effort high</span>`)
	}
	// The engine's own default says so.
	f.tasks["busy"].Task.Effort = ""
	_, body := getBody(t, http.DefaultClient, srv.URL+"/project?slug=busy")
	mustContain(t, body, `>coding-best · effort default</span>`)
}

func TestCodingPage_ModelAndEffortCanChangeBeforeApprovalAndOnYourTurn(t *testing.T) {
	srv, f := codingServer(t, "")
	withChoices(f)
	for _, slug := range []string{"fresh", "hub-tidy"} {
		_, body := getBody(t, http.DefaultClient, srv.URL+"/project?slug="+slug)
		mustContain(t, body,
			`<select name="model"`, `<option value="coding-best" selected>coding-best</option>`, `<option value="coding-fast">coding-fast</option>`,
			`<select name="effort"`, `<option value="">default</option>`, `<option value="high" selected>high</option>`, `<option value="max">max</option>`,
			`name="model_was" value="coding-best"`, `name="effort_was" value="high"`)
	}
	_, body := getBody(t, http.DefaultClient, srv.URL+"/project?slug=busy")
	if strings.Contains(body, `<select name="model"`) || strings.Contains(body, `<select name="effort"`) {
		t.Error("the model or effort can change while a run works")
	}
	// An older service sends no choices: the page shows the model and offers no select.
	f.tasks["fresh"].Choices = nil
	_, body = getBody(t, http.DefaultClient, srv.URL+"/project?slug=fresh")
	if strings.Contains(body, `<select name="model"`) {
		t.Error("a select without choices")
	}
	mustContain(t, body, `>coding-best · effort high</span>`)
}

func TestCodingRequest_SavesChangedSettingsOnly(t *testing.T) {
	brief := "Add an Undo affordance after a card is collapsed."
	srv, f := codingServer(t, "")
	withChoices(f)
	resp, body := htmxPost(t, srv.URL+"/api/coding/request", url.Values{"slug": {"fresh"}, "prompt": {brief}, "prompt_was": {brief},
		"model": {"coding-fast"}, "model_was": {"coding-best"}, "effort": {"high"}, "effort_was": {"high"}})
	if resp.StatusCode != 200 || strings.Join(f.called(), ",") != "/settings fresh" {
		t.Fatalf("a changed model alone: %d %v", resp.StatusCode, f.called())
	}
	sent := f.bodies[len(f.bodies)-1]
	if sent["model"] != "coding-fast" || sent["effort"] != nil {
		t.Errorf("sent %v", sent)
	}
	mustContain(t, body, `id="coding-task"`, "Saved.")
	assertNoReload(t, body)

	// Nothing changed: nothing sent.
	srv, f = codingServer(t, "")
	withChoices(f)
	htmxPost(t, srv.URL+"/api/coding/request", url.Values{"slug": {"fresh"}, "prompt": {brief}, "prompt_was": {brief},
		"model": {"coding-best"}, "model_was": {"coding-best"}, "effort": {"high"}, "effort_was": {"high"}})
	if c := f.called(); len(c) != 0 {
		t.Errorf("an unchanged form called %v", c)
	}
}

func TestCodingApprove_SavesChangedSettingsFirst(t *testing.T) {
	brief := "Add an Undo affordance after a card is collapsed."
	srv, f := codingServer(t, "")
	withChoices(f)
	_, body := htmxPost(t, srv.URL+"/api/coding/approve", url.Values{"slug": {"fresh"}, "prompt": {brief}, "prompt_was": {brief},
		"model": {"coding-best"}, "model_was": {"coding-best"}, "effort": {""}, "effort_was": {"high"}})
	if c := f.called(); strings.Join(c, ",") != "/settings fresh,/approve fresh" {
		t.Fatalf("calls %v", c)
	}
	if sent := f.bodies[0]; sent["effort"] != "" || sent["model"] != nil {
		t.Errorf("sent %v", sent)
	}
	mustContain(t, body, `id="coding-task"`, "queued")
}

func TestCodingReply_CarriesChangedSettings(t *testing.T) {
	srv, f := codingServer(t, "")
	withChoices(f)
	htmxPost(t, srv.URL+"/api/coding/reply", url.Values{"slug": {"hub-tidy"}, "message": {"Go on, think harder."},
		"model": {"coding-best"}, "model_was": {"coding-best"}, "effort": {"max"}, "effort_was": {"high"}})
	if c := f.called(); strings.Join(c, ",") != "/reply hub-tidy" {
		t.Fatalf("calls %v", c)
	}
	sent := f.bodies[0]
	if sent["effort"] != "max" || sent["model"] != nil || sent["message"] != "Go on, think harder." {
		t.Errorf("sent %v", sent)
	}
	// Unchanged: the reply carries neither.
	srv, f = codingServer(t, "")
	withChoices(f)
	htmxPost(t, srv.URL+"/api/coding/reply", url.Values{"slug": {"hub-tidy"}, "message": {"Go on."},
		"model": {"coding-best"}, "model_was": {"coding-best"}, "effort": {"high"}, "effort_was": {"high"}})
	if sent := f.bodies[0]; sent["model"] != nil || sent["effort"] != nil {
		t.Errorf("an unchanged reply sent %v", sent)
	}
}

func TestCodingSettings_RefusesWhatIsNotOnTheList(t *testing.T) {
	srv, f := codingServer(t, "")
	withChoices(f)
	brief := "Add an Undo affordance after a card is collapsed."
	for name, form := range map[string]url.Values{
		"a model off the list": {"slug": {"fresh"}, "prompt": {brief}, "prompt_was": {brief}, "model": {"--bare"}, "model_was": {"coding-best"}},
		"an unknown effort":    {"slug": {"fresh"}, "prompt": {brief}, "prompt_was": {brief}, "effort": {"huge"}, "effort_was": {"high"}},
	} {
		_, body := htmxPost(t, srv.URL+"/api/coding/request", form)
		if !strings.Contains(body, "form-result err") {
			t.Errorf("%s: not refused:\n%s", name, body)
		}
	}
	if c := f.called(); len(c) != 0 {
		t.Errorf("a refused form reached the service: %v", c)
	}
}

// One model on the coder's list leaves nothing to choose: the page
// names it as text, sends no model, and still offers the effort.
func TestCodingPage_OneModelIsNamedNotOffered(t *testing.T) {
	srv, f := codingServer(t, "")
	withChoices(f)
	for _, d := range f.tasks {
		d.Choices.Models = []string{"coding-best"}
	}
	for _, slug := range []string{"fresh", "hub-tidy"} {
		_, body := getBody(t, http.DefaultClient, srv.URL+"/project?slug="+slug)
		if strings.Contains(body, `<select name="model"`) || strings.Contains(body, `name="model_was"`) {
			t.Errorf("%s: a one-entry model list", slug)
		}
		mustContain(t, body,
			`<span class="run-settings-model" title="The gateway model the next run uses; the coder's settings list no other">Model <code>coding-best</code></span>`,
			`<select name="effort"`, `name="effort_was" value="high"`)
	}
	// The one entry isn't the task's model (the list changed since the
	// task was proposed): the select stays, so the task can move to it.
	f.tasks["fresh"].Task.Model = "coding-old"
	_, body := getBody(t, http.DefaultClient, srv.URL+"/project?slug=fresh")
	mustContain(t, body, `<select name="model"`, `name="model_was" value="coding-old"`)

	// Saving with no model field sends the effort alone.
	brief := "Add an Undo affordance after a card is collapsed."
	srv, f = codingServer(t, "")
	withChoices(f)
	resp, _ := htmxPost(t, srv.URL+"/api/coding/request", url.Values{"slug": {"fresh"}, "prompt": {brief}, "prompt_was": {brief},
		"effort": {"max"}, "effort_was": {"high"}})
	if resp.StatusCode != 200 || strings.Join(f.called(), ",") != "/settings fresh" {
		t.Fatalf("effort alone: %d %v", resp.StatusCode, f.called())
	}
	if sent := f.bodies[len(f.bodies)-1]; sent["model"] != nil || sent["effort"] != "max" {
		t.Errorf("sent %v", sent)
	}
}
