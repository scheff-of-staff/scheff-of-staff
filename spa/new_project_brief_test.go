package main

// A project brief on New project (scheff-coder 0.6.0): the operator's
// longer spec, sent as project_brief and committed by the service as
// docs/brief.md; the guide points every run at it. An older service
// refuses fields it doesn't know, so the form offers the brief only
// when the service is new enough, and says what it needs otherwise.

import (
	"net/url"
	"strings"
	"testing"
)

func briefProjects(version string) *fakeProjects {
	f := withProjects("on")
	f.version = version
	f.code, f.reply = 201, createdReply
	return f
}

const briefPointer = "The operator's brief for this project is `docs/brief.md`: read it before you start. Where it and this file differ, this file wins."

func TestServiceAtLeast_ComparesNumbersNotText(t *testing.T) {
	for v, want := range map[string]bool{
		"0.6.0": true, "0.6.1": true, "0.10.0": true, "1.0.0": true, "v0.6.0": true, "0.6": true, "0.6.0-rc.1": true,
		"0.5.0": false, "0.5.9": false, "0.4.12": false, "": false, "dev": false, "0": false, "x.6.0": false,
	} {
		if got := serviceAtLeast(v, 0, 6); got != want {
			t.Errorf("%q at least 0.6: %v, want %v", v, got, want)
		}
	}
}

func TestProjectBrief_TheFormOffersItWhenTheServiceTakesIt(t *testing.T) {
	page := pageBody(t, newProjectServer(t, briefProjects("0.6.0"), false).URL+"/projects")
	mustContain(t, page,
		`<textarea id="np-brief" name="project_brief" maxlength="65536"`,
		`<input type="file" id="np-brief-file" accept=".md,.markdown,.txt,text/markdown,text/plain"`,
		`hx-post="/api/coding/check" hx-include="closest form" hx-vals='{"field":"project_brief"}'`,
		`<span id="np-brief-note" class="cc-hint" aria-live="polite"></span>`,
	)
	// Among the answers, so typing or loading it fills the guide again.
	start, end := strings.Index(page, `class="np-answers"`), strings.Index(page, `<div class="np-guide">`)
	if start < 0 || end < start || !strings.Contains(page[start:end], `name="project_brief"`) {
		t.Error("the brief is not among the answers: pasting it wouldn't refresh the guide")
	}
	// The picker has no name: the file never goes with the form, only
	// the text it puts in the box.
	tag := page[strings.Index(page, `<input type="file"`):]
	tag = tag[:strings.Index(tag, ">")]
	if strings.Contains(tag, " name=") {
		t.Errorf("the file input is named: %s", tag)
	}
	if n := strings.Count(page, `hx-post="/api/coding/check"`); n != 4 {
		t.Errorf("%d Check buttons, want 4", n)
	}
}

func TestProjectBrief_AnOlderServiceGetsANoteInstead(t *testing.T) {
	page := pageBody(t, newProjectServer(t, briefProjects("0.5.0"), false).URL+"/projects")
	mustContain(t, page, `<form class="nr-form" id="np-form"`, "A project brief needs scheff-coder 0.6.0 or later; this one is 0.5.0.")
	if strings.Contains(page, `name="project_brief"`) || strings.Contains(page, `"field":"project_brief"`) {
		t.Error("the brief is offered to a service that would refuse it")
	}
	// Create with a brief is refused here, without a call; without one
	// it goes as before.
	f := briefProjects("0.5.0")
	srv := newProjectServer(t, f, false)
	form := url.Values{"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"}, "project_brief": {"# Tide\n\nThe spec."}}
	_, body := htmxPost(t, srv.URL+"/api/coding/project", form)
	if !strings.Contains(body, "form-result err") || !strings.Contains(body, "A project brief needs scheff-coder 0.6.0 or later; this one is 0.5.0.") || len(f.created()) != 0 {
		t.Fatalf("older service with a brief: %s %v", body, f.created())
	}
	form.Set("project_brief", " \r\n ")
	_, body = htmxPost(t, srv.URL+"/api/coding/project", form)
	got := f.created()
	if !strings.Contains(body, "form-result ok") || len(got) != 1 {
		t.Fatalf("a blank brief is none: %s %v", body, got)
	}
	if _, there := got[0]["project_brief"]; there {
		t.Error("a blank brief was sent")
	}
}

func TestProjectGuide_PointsAtTheBriefWhenThereIsOne(t *testing.T) {
	g := guideAnswers{Name: "tide", Description: "Tide tables.", Persona: "Calm.", LeaveAlone: "The data files.", Stack: &fakeStacks[0]}
	without := projectGuide(g)
	g.Brief = true
	with := projectGuide(g)
	// After the persona, before the stack: the spec before the checks.
	want := strings.Replace(without, "## Stack and checks", "## Brief\n\n"+briefPointer+"\n\n## Stack and checks", 1)
	if with != want || with == without {
		t.Fatalf("guide with a brief:\n%s\nwant:\n%s", with, want)
	}
	if strings.Contains(without, "docs/brief.md") {
		t.Error("a guide without a brief points at one")
	}
	// No stack: the section still comes before Leave alone.
	if bare := projectGuide(guideAnswers{Name: "x", LeaveAlone: "Nothing.", Brief: true}); !strings.Contains(bare, "# x\n\n## Brief\n\n"+briefPointer+"\n\n## Leave alone") {
		t.Fatalf("bare guide:\n%s", bare)
	}
}

func TestProjectBrief_TheAnswersFillTheGuideWithThePointer(t *testing.T) {
	srv := newProjectServer(t, briefProjects("0.6.0"), false)
	_, body := htmxPost(t, srv.URL+"/api/coding/project-guide", url.Values{"name": {"tide"}, "project_brief": {"# Tide\n\nThe spec."}})
	mustContain(t, body, `<textarea id="np-guide" name="claude_md"`, "## Brief\n\nThe operator&#39;s brief for this project is `docs/brief.md`")
	_, body = htmxPost(t, srv.URL+"/api/coding/project-guide", url.Values{"name": {"tide"}, "project_brief": {" \n\t "}})
	if strings.Contains(body, "docs/brief.md") {
		t.Fatalf("a blank brief put the pointer in: %s", body)
	}
}

func TestProjectBrief_CreateSendsItTidied(t *testing.T) {
	f := briefProjects("0.6.0")
	srv := newProjectServer(t, f, false)
	_, body := htmxPost(t, srv.URL+"/api/coding/project", url.Values{
		"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"},
		"project_brief": {"# Tide tables\r\n\r\nThe whole spec, <with> & marks.\r\n\r\n  \r\n"},
	})
	mustContain(t, body, `<div class="form-result ok">`)
	got := f.created()
	if len(got) != 1 {
		t.Fatalf("calls: %v", got)
	}
	// Line endings normalised, the trailing blank lines dropped, the rest as typed.
	if got[0]["project_brief"] != "# Tide tables\n\nThe whole spec, <with> & marks." {
		t.Fatalf("brief sent: %q", got[0]["project_brief"])
	}
	// No guide typed: the answers make one, and it points at the brief.
	if guide, _ := got[0]["claude_md"].(string); !strings.Contains(guide, "## Brief\n\n"+briefPointer) {
		t.Fatalf("guide sent:\n%s", guide)
	}
}

func TestProjectBrief_ChecksItBeforeCalling(t *testing.T) {
	f := briefProjects("0.6.0")
	srv := newProjectServer(t, f, false)
	for _, c := range []struct{ brief, want string }{
		{strings.Repeat("b", 64<<10+1), "The project brief is up to 64 KB"},
		{"bad \x00 byte", "The project brief must be plain text."},
		{"bad \xff byte", "The project brief must be plain text."},
	} {
		_, body := htmxPost(t, srv.URL+"/api/coding/project", url.Values{"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"}, "project_brief": {c.brief}})
		if !strings.Contains(body, "form-result err") || !strings.Contains(body, c.want) {
			t.Errorf("%.20q: %s", c.brief, body)
		}
	}
	if n := len(f.created()); n != 0 {
		t.Fatalf("%d bad briefs reached the service", n)
	}
}

// The form goes whole with every request (Create, the guide, a Check),
// URL-encoded: a byte may take three. A brief and a guide at their
// limits, and answers of 4,000 two-byte characters, must still fit.
func TestProjectBrief_TheFormFitsAtItsLimitsFullyEscaped(t *testing.T) {
	full := url.Values{
		"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"},
		"for": {strings.Repeat("é", 4000)}, "persona": {strings.Repeat("é", 4000)}, "leave_alone": {strings.Repeat("é", 4000)},
		"claude_md":     {strings.Repeat("<", 16<<10)},
		"project_brief": {strings.Repeat("<", 64<<10)},
		"first_task":    {strings.Repeat("<", 4000)},
	}
	if n := len(full.Encode()); n < 3*(80<<10) {
		t.Fatalf("the form is %d bytes encoded: not escaped, so this proves nothing", n)
	}
	f := briefProjects("0.6.0")
	srv := newProjectServer(t, f, false)
	_, body := htmxPost(t, srv.URL+"/api/coding/project", full)
	got := f.created()
	if !strings.Contains(body, "form-result ok") || len(got) != 1 || got[0]["project_brief"] != strings.Repeat("<", 64<<10) {
		t.Fatalf("create at the limits: %.300s", body)
	}
	_, body = htmxPost(t, srv.URL+"/api/coding/project-guide", full)
	if !strings.Contains(body, `id="np-guide"`) {
		t.Fatalf("the guide at the limits: %.300s", body)
	}

	c := withCheck(200, cautionReport)
	c.version = "0.6.0"
	full.Set("field", "project_brief")
	_, body = htmxPost(t, checkServer(t, c).URL+"/api/coding/check", full)
	asked := c.questions()
	if !strings.Contains(body, "coding-check-report") || len(asked) != 1 || asked[0]["text"] != strings.Repeat("<", 64<<10) {
		t.Fatalf("check at the limits: %.300s", body)
	}
}

func TestProjectBrief_TheCheckReadsItAsANoteOnTheRepository(t *testing.T) {
	c := withCheck(200, cautionReport)
	c.version = "0.6.0"
	srv := checkServer(t, c)
	htmxPost(t, srv.URL+"/api/coding/check", url.Values{"field": {"project_brief"}, "project_brief": {"# Tide\r\n\r\nThe spec."}, "claude_md": {"not this"}})
	asked := c.questions()
	if len(asked) != 1 || asked[0]["kind"] != "prompt_file" || asked[0]["text"] != "# Tide\n\nThe spec." {
		t.Fatalf("asked %v", asked)
	}
}
