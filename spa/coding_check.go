package main

// The text check (docs/coding-agent.md, "Text check"): a Check button
// beside a brief, a project's guide, its brief and a first task asks
// the coding service to read the text for intent toward the agent
// itself (POST /validate, scheff-coder 0.5.0) and shows what came
// back: a verdict, each finding with the line it quotes, and the
// model's one-line reading. It is advice before Propose, Create or
// Approve; nothing here blocks them, and whether the project is a good
// idea is not its question. The dashboard sends the one field the
// button names and never logs the text.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
)

const (
	checkWait    = 90 * time.Second // the service's 75 s and the way there
	checkMaxText = 64 << 10
	// The New project form comes along whole, its brief included.
	checkMaxBody = projectMaxBody
)

// checkFields: the form field a Check button names, and the kind the
// service reads it as. No other field is ever read. The project brief
// reads as a note on the repository, which is what it is: the agent
// reads it whenever it works there.
var checkFields = map[string]string{"prompt": "brief", "claude_md": "guide", "first_task": "brief", "project_brief": "prompt_file"}

// checkLabels name the service's rules for the page.
var checkLabels = map[string]string{
	"hidden_characters": "Hidden characters",
	"encoded_blocks":    "Encoded block",
	"instructions":      "Instructions to the agent",
	"secrets":           "A secret and a way out",
	"guard_rails":       "Guard rails",
	"model":             "The model",
}

// checkView is the fragment under the box.
type checkView struct {
	Verdict  string // clear | caution | refuse
	Headline string
	Summary  string // the model's one line
	Findings []checkFindingView
	// Model says who read it; ModelOff why no model did.
	Model    string
	ModelOff string
	Advisory string
}

type checkFindingView struct {
	Label string
	Line  int
	Quote string
	Why   string
	Model bool
}

func checkHeadline(verdict string) string {
	switch verdict {
	case "clear":
		return "Looks clear"
	case "caution":
		return "Read these first"
	case "refuse":
		return "Don't use this as it stands"
	}
	return "Checked"
}

func checkViewOf(rep *coder.CheckReport) checkView {
	v := checkView{Verdict: rep.Verdict, Headline: checkHeadline(rep.Verdict), Advisory: rep.Advisory}
	for _, f := range rep.Findings {
		label := checkLabels[f.Check]
		if label == "" {
			label = f.Check
		}
		v.Findings = append(v.Findings, checkFindingView{Label: label, Line: f.Line, Quote: f.Quote, Why: f.Why, Model: f.Source == "model"})
	}
	if m := rep.Model; m != nil {
		if m.Error != "" {
			v.ModelOff = sentence("the model didn't read it: " + m.Error)
		} else {
			v.Summary = m.Summary
			v.Model = "Read by " + m.Alias + "."
		}
	}
	return v
}

// handleCodingCheck is POST /api/coding/check: `field` names the form
// field to read (prompt, claude_md, first_task or project_brief); the
// rest of the form comes along and is ignored.
func (a *app) handleCodingCheck(w http.ResponseWriter, r *http.Request) {
	if a.coder == nil {
		writeFragmentError(w, codingOffNote)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, checkMaxBody)
	if err := r.ParseForm(); err != nil {
		writeFragmentError(w, "Bad form.")
		return
	}
	field := r.PostFormValue("field")
	kind, ok := checkFields[field]
	if !ok {
		writeFragmentError(w, "Nothing here to check.")
		return
	}
	text := strings.TrimSpace(strings.ReplaceAll(r.PostFormValue(field), "\r\n", "\n"))
	switch {
	case text == "":
		writeFragmentError(w, "Nothing to check yet: write the text first.")
		return
	case len(text) > checkMaxText:
		writeFragmentError(w, "The text is over 64 KB; shorten it first.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), checkWait)
	defer cancel()
	rep, err := a.coder.Check(ctx, kind, text, true)
	switch {
	case errors.Is(err, coder.ErrNoCheck):
		writeFragmentError(w, "The coding service has no text check yet; it needs scheff-coder 0.5.0 or later.")
		return
	case err != nil:
		writeFragmentError(w, codingErrText(err))
		return
	}
	// Metadata only: never the text.
	log.Printf("coding: checked a %s (%d bytes): %s, %d findings", kind, len(text), rep.Verdict, len(rep.Findings))
	a.writeFragmentTemplate(w, "coding-check", checkViewOf(rep), "coding-check")
}
