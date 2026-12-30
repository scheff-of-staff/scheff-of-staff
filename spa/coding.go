package main

// The coding page (C3a; docs/coding-agent.md, "The coding page"): a
// kind: coding project is a thread between the operator and the coding
// agent. The page reads it from scheff-coder's API with the dashboard's
// token and offers the actions of the task's state: Approve and edit
// the brief while proposed, Stop while a run works, Reply and Close on
// the operator's turn. Actions answer with the task's block, swapped in
// place; a refusal lands next to the control that was used.

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
	"github.com/scheff-of-staff/scheff-of-staff/spa/render"
	"github.com/scheff-of-staff/scheff-of-staff/spa/vault"
)

// codingCSP is the coding page's Content-Security-Policy. A run's answer
// is model output, rendered from Markdown with raw HTML escaped; the
// policy also keeps it from loading anything: an image in an answer
// (`![](https://…?d=…)`) would otherwise carry repository content to
// any host when the page opens.
const codingCSP = "default-src 'self'; img-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; " +
	"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// setupCSP is the coding setup page's: the coding page's, and one form
// that posts to GitHub, the maker's manifest to GitHub's new-App page
// (coding_setup_app.go). No other page may post there.
const setupCSP = "default-src 'self'; img-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; " +
	"connect-src 'self'; form-action 'self' https://github.com; base-uri 'none'; frame-ancestors 'none'"

// Limits checked here for a quick message; the service checks them too.
const (
	codingMaxReply  = 4000
	codingMinPrompt = 20
	codingMaxPrompt = 4000
)

var (
	validRepoName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}/[A-Za-z0-9_.-]{1,100}$`)
	validBaseName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
	// prURLPrefix: the only links to a pull request the page draws.
	prURLPrefix = "https://github.com/"
)

const codingOffNote = "The coding service isn't set up here (CODER_DASHBOARD_TOKEN and SCHEFF_CODER_URL; see docs/operations.md)."

// codingNoReposNote: the deploy rendered an empty allowlist, so there is
// nothing a task could work on; the form gives way to this.
const codingNoReposNote = "No repositories on the coding allowlist yet: add one to scheff_coder_repos in settings and deploy (docs/operations.md, \"Coding agent\")."

// codingRunning: a run is queued or under way, so the page polls.
func codingRunning(s string) bool {
	switch s {
	case "approved", "preparing", "working", "pushing":
		return true
	}
	return false
}

type codingEntry struct {
	Who         string // operator | agent
	Label       string // brief | you | run N
	When        string
	Outcome     string // a class: done | question | continue | stopped | other
	OutcomeText string
	Meta        string
	HTML        template.HTML
}

type codingLive struct {
	Slug    string
	State   string
	Queued  bool
	Hint    string
	Elapsed string
	Turns   int
	Calls   int
	Denied  int
	Errors  int
	Tools   string
	Error   string
}

type codingView struct {
	Slug, Title, Repo, Base, Branch string
	State, StateLabel               string
	YourTurn, Proposed, Running     bool
	Closed                          bool
	SpendLine                       string
	Spend, ThreadBudget             float64
	Runs                            int
	PRURL, PRNumber, RepoURL        string
	Brief                           string
	BudgetText, RunBudgetText       string
	ReplyHint                       string
	Entries                         []codingEntry
	Live                            *codingLive
	Note                            string
	Error                           string
	FallbackHTML                    template.HTML
	// The model and effort the next run uses, and what they may be set
	// to; Tune when the page may change them (before approval or on the
	// operator's turn, with a service that sends choices). OneModel when
	// the list holds only the task's own model: named, not offered.
	Model, Effort, ModelLine string
	Models                   []string
	Efforts                  []effortOption
	Tune, OneModel           bool
}

// effortOption is one entry of the effort select: "" reads "default".
type effortOption struct{ Value, Label string }

// money writes a whole number of dollars without cents.
func money(v float64) string {
	if v == math.Trunc(v) {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

func fmtElapsed(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

func whenLabel(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return ""
	}
	return t.Local().Format("Mon 2 Jan, 15:04")
}

func stateLabel(d *coder.Detail) string {
	switch s := d.Task.CodingStatus; s {
	case "proposed":
		return "waiting for approval"
	case "approved":
		return "queued"
	case "review":
		return "your turn · review"
	case "awaiting-input":
		return "your turn · a question"
	case "blocked":
		if d.Task.BlockedReason != "" {
			return "your turn · stopped: " + d.Task.BlockedReason
		}
		return "your turn · stopped"
	case "failed":
		return "your turn · failed"
	case "done":
		return "closed"
	default:
		return s
	}
}

func replyHint(status string) string {
	switch status {
	case "awaiting-input":
		return "Answer the questions above. The next run starts from your answer."
	case "blocked":
		return "Say how to go on. If the money ran out, raise the thread's budget below."
	case "failed":
		return "Say how to go on once the cause is fixed; the Log has the reason."
	}
	return "Ask for the next step, or say what to change. Close the thread when it's finished."
}

func outcomeClass(o string) string {
	switch {
	case o == "done", o == "question", o == "continue":
		return o
	case strings.HasPrefix(o, "stopped"):
		return "stopped"
	}
	return "other"
}

func toCodingLive(slug, state string, l *coder.Live) *codingLive {
	v := &codingLive{Slug: slug, State: state, Queued: state == "approved"}
	if l == nil {
		switch state {
		case "preparing":
			v.Hint = "the sandbox is cloning the repository"
		case "pushing":
			v.Hint = "checking the work and pushing the branch"
		case "working":
			v.Hint = "starting"
		}
		return v
	}
	v.State, v.Elapsed, v.Turns, v.Calls, v.Denied, v.Errors = l.State, fmtElapsed(l.ElapsedMs), l.Turns, l.ToolCalls, l.Denied, l.ToolErrors
	names := make([]string, 0, len(l.Tools))
	for n := range l.Tools {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		return l.Tools[names[i]] > l.Tools[names[j]] || (l.Tools[names[i]] == l.Tools[names[j]] && names[i] < names[j])
	})
	parts := make([]string, 0, len(names))
	for _, n := range names {
		parts = append(parts, fmt.Sprintf("%s %d", n, l.Tools[n]))
	}
	v.Tools = strings.Join(parts, " · ")
	return v
}

// codingViewOf turns the service's answer into what the page draws.
// Every text from the thread goes through the Markdown renderer, which
// escapes raw HTML; the run's answers are marked as model output.
func codingViewOf(d *coder.Detail, note string) codingView {
	t := d.Task
	v := codingView{Slug: t.Slug, Title: t.Title, Repo: t.Repo, Base: t.Base, Branch: t.Branch, State: t.CodingStatus,
		StateLabel: stateLabel(d), YourTurn: d.YourTurn, Proposed: t.CodingStatus == "proposed", Running: codingRunning(t.CodingStatus),
		Closed: t.CodingStatus == "done", Spend: t.SpendUSD, ThreadBudget: t.ThreadBudgetUSD, Runs: t.Runs,
		SpendLine: fmt.Sprintf("$%.2f of $%s", t.SpendUSD, money(t.ThreadBudgetUSD)), Brief: d.Request, Note: note,
		BudgetText: money(t.ThreadBudgetUSD), RunBudgetText: money(t.BudgetUSD), ReplyHint: replyHint(t.CodingStatus)}
	if v.Title == "" {
		v.Title = t.Slug
	}
	if strings.HasPrefix(t.PRURL, prURLPrefix) {
		v.PRURL, v.PRNumber = t.PRURL, t.PRNumber
	}
	if validRepoName.MatchString(t.Repo) {
		v.RepoURL = prURLPrefix + t.Repo
	}
	entries := d.Thread
	if len(entries) == 0 && !v.Proposed && d.Request != "" {
		entries = []coder.Entry{{Who: "operator", Brief: true, Text: d.Request}}
	}
	run := 0
	for _, e := range entries {
		ce := codingEntry{Who: e.Who, When: whenLabel(e.At), Meta: e.Meta}
		switch {
		case e.Brief:
			ce.Label = "brief"
		case e.Who == "agent":
			run++
			ce.Label = fmt.Sprintf("run %d", run)
			ce.Outcome, ce.OutcomeText = outcomeClass(e.Outcome), e.Outcome
		default:
			ce.Label = "you"
		}
		html, err := render.Markdown(e.Text)
		if err != nil {
			html = template.HTML(template.HTMLEscapeString(e.Text)) //nolint:gosec // escaped
		}
		ce.HTML = html
		v.Entries = append(v.Entries, ce)
	}
	if v.Running {
		v.Live = toCodingLive(t.Slug, t.CodingStatus, d.Live)
	}
	v.Model, v.Effort = t.Model, t.Effort
	if v.Model != "" {
		v.ModelLine = v.Model + " · effort " + effortLabel(v.Effort)
	}
	if d.Choices != nil && len(d.Choices.Models) > 0 && (v.Proposed || v.YourTurn) {
		v.Tune, v.Models = true, d.Choices.Models
		v.OneModel = len(v.Models) == 1 && v.Models[0] == v.Model
		for _, e := range d.Choices.Efforts {
			v.Efforts = append(v.Efforts, effortOption{Value: e, Label: effortLabel(e)})
		}
	}
	return v
}

func effortLabel(e string) string {
	if e == "" {
		return "default"
	}
	return e
}

// codingModelRe and codingEfforts check a form's choice before it goes
// to the service, which checks it against its own list as well.
var (
	codingModelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,99}$`)
	codingEfforts = map[string]bool{"": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true}
)

// runSettingsFrom reads the form's model and effort and keeps only what
// changed from the values the page was drawn with (model_was,
// effort_was). A form without the selects changes nothing. The message
// is for a refusal.
func runSettingsFrom(r *http.Request) (coder.RunSettings, string) {
	var rs coder.RunSettings
	if vals, ok := r.PostForm["model"]; ok {
		if m := strings.TrimSpace(vals[0]); m != r.PostFormValue("model_was") {
			if !codingModelRe.MatchString(m) {
				return rs, "Pick a model from the list."
			}
			rs.Model = &m
		}
	}
	if vals, ok := r.PostForm["effort"]; ok {
		if e := strings.TrimSpace(vals[0]); e != r.PostFormValue("effort_was") {
			if !codingEfforts[e] {
				return rs, "Pick an effort from the list."
			}
			rs.Effort = &e
		}
	}
	return rs, ""
}

func codingErrText(err error) string {
	var r *coder.Refused
	switch {
	case errors.As(err, &r):
		return sentence(r.Reason)
	case errors.Is(err, coder.ErrNotFound):
		return "The coding service doesn't know this task."
	}
	return sentence(err.Error())
}

// sentence starts s with a capital and ends it with a full stop when it
// ends in a letter or digit: the service's and the client's messages
// are written lower case, to be quoted.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if last := s[len(s)-1]; last >= 'a' && last <= 'z' || last >= 'A' && last <= 'Z' || last >= '0' && last <= '9' {
		s += "."
	}
	return s
}

// renderCodingPage draws a kind: coding project. When the service
// doesn't answer, the page says so and shows the vault's copy.
func (a *app) renderCodingPage(w http.ResponseWriter, r *http.Request, slug string, body *vault.Body) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var v codingView
	d, err := a.coder.Task(ctx, slug)
	if err != nil {
		log.Printf("coding task %q: %v", slug, err)
		v = codingView{Slug: slug, Title: body.Title, Error: codingErrText(err)}
		if html, rerr := render.MarkdownForArticle(body.Markdown, slug); rerr == nil {
			v.FallbackHTML = html
		}
	} else {
		v = codingViewOf(d, "")
	}
	w.Header().Set("Content-Security-Policy", codingCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := a.templates.ExecuteTemplate(w, "coding.html", v); err != nil {
		log.Printf("execute coding.html: %v", err)
	}
}

// writeCodingTask answers an action with the task's block, re-read from
// the service, so it swaps in place with note under the header.
func (a *app) writeCodingTask(w http.ResponseWriter, r *http.Request, slug, note string) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	d, err := a.coder.Task(ctx, slug)
	if err != nil {
		log.Printf("coding task %q after an action: %v", slug, err)
		w.Header().Set("HX-Retarget", "next .coding-result")
		w.Header().Set("HX-Reswap", "innerHTML")
		writeFragmentOK(w, templateEscape(note)+" Reload to see it.")
		return
	}
	a.writeFragmentTemplate(w, "coding-task", codingViewOf(d, note), "coding-result")
}

// handleCodingLive is the live panel's poll. While a run is queued or
// under way it answers the panel; once the run has ended it answers the
// whole task, aimed at #coding-task, so the answer and the reply box
// appear without a reload and the polling stops.
func (a *app) handleCodingLive(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("slug")
	if a.coder == nil || !validProjectSlug.MatchString(slug) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	d, err := a.coder.Task(ctx, slug)
	if err != nil {
		live := &codingLive{Slug: slug, Error: codingErrText(err)}
		a.writeFragmentTemplate(w, "coding-live", live, "coding-result")
		return
	}
	if codingRunning(d.Task.CodingStatus) {
		a.writeFragmentTemplate(w, "coding-live", toCodingLive(slug, d.Task.CodingStatus, d.Live), "coding-result")
		return
	}
	w.Header().Set("HX-Retarget", "#coding-task")
	w.Header().Set("HX-Reswap", "outerHTML")
	a.writeFragmentTemplate(w, "coding-task", codingViewOf(d, ""), "coding-result")
}

// codingForm parses an action's form and its slug, answering the
// refusal itself when it can't go on.
func (a *app) codingForm(w http.ResponseWriter, r *http.Request) (string, bool) {
	if a.coder == nil {
		writeRowError(w, "coding-result", codingOffNote)
		return "", false
	}
	if err := r.ParseForm(); err != nil {
		writeRowError(w, "coding-result", "Bad form.")
		return "", false
	}
	slug := r.PostFormValue("slug")
	if !validProjectSlug.MatchString(slug) {
		writeRowError(w, "coding-result", "That isn't a task's name.")
		return "", false
	}
	return slug, true
}

// codingAction is Approve, Stop or Close: the slug alone.
func (a *app) codingAction(name string, call func(*coder.Client, context.Context, string) error, note string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug, ok := a.codingForm(w, r)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := call(a.coder, ctx, slug); err != nil {
			writeRowError(w, "coding-result", codingErrText(err))
			return
		}
		log.Printf("coding: %s %s", name, slug)
		a.writeCodingTask(w, r, slug, note)
	}
}

func (a *app) handleCodingReply(w http.ResponseWriter, r *http.Request) {
	slug, ok := a.codingForm(w, r)
	if !ok {
		return
	}
	msg := strings.TrimSpace(r.PostFormValue("message"))
	if msg == "" || len(msg) > codingMaxReply {
		writeRowError(w, "coding-result", fmt.Sprintf("Write a reply of 1 to %d characters.", codingMaxReply))
		return
	}
	budget := 0.0
	if s := strings.TrimSpace(r.PostFormValue("thread_budget_usd")); s != "" {
		b, err := strconv.ParseFloat(s, 64)
		if err != nil || b <= 0 || math.IsInf(b, 0) {
			writeRowError(w, "coding-result", "The thread's budget is a number of dollars above zero, or empty to keep it.")
			return
		}
		budget = b
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	rs, bad := runSettingsFrom(r)
	if bad != "" {
		writeRowError(w, "coding-result", bad)
		return
	}
	if err := a.coder.ReplyWith(ctx, slug, msg, budget, rs); err != nil {
		writeRowError(w, "coding-result", codingErrText(err))
		return
	}
	log.Printf("coding: reply %s (%d bytes)", slug, len(msg))
	a.writeCodingTask(w, r, slug, "Sent. The next run is queued.")
}

// handleCodingApprove approves a proposal. The form carries the brief
// box: an edit not yet saved is saved first, so Approve never runs an
// older brief than the one on screen.
func (a *app) handleCodingApprove(w http.ResponseWriter, r *http.Request) {
	slug, ok := a.codingForm(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	rs, bad := runSettingsFrom(r)
	if bad != "" {
		writeRowError(w, "coding-result", bad+" Nothing was approved.")
		return
	}
	prompt := strings.TrimSpace(r.PostFormValue("prompt"))
	if prompt != "" && !sameBrief(prompt, r.PostFormValue("prompt_was")) {
		if n := len(prompt); n < codingMinPrompt || n > codingMaxPrompt {
			writeRowError(w, "coding-result", fmt.Sprintf("The brief is %d to %d characters; nothing was approved.", codingMinPrompt, codingMaxPrompt))
			return
		}
		if err := a.coder.SetRequest(ctx, slug, prompt); err != nil {
			writeRowError(w, "coding-result", codingErrText(err))
			return
		}
	}
	if !rs.Empty() {
		if err := a.coder.SetSettings(ctx, slug, rs); err != nil {
			writeRowError(w, "coding-result", codingErrText(err))
			return
		}
	}
	if err := a.coder.Approve(ctx, slug); err != nil {
		writeRowError(w, "coding-result", codingErrText(err))
		return
	}
	log.Printf("coding: approved %s", slug)
	a.writeCodingTask(w, r, slug, "Approved. The first run is queued.")
}

func (a *app) handleCodingRequest(w http.ResponseWriter, r *http.Request) {
	slug, ok := a.codingForm(w, r)
	if !ok {
		return
	}
	prompt := strings.TrimSpace(r.PostFormValue("prompt"))
	if n := len(prompt); n < codingMinPrompt || n > codingMaxPrompt {
		writeRowError(w, "coding-result", fmt.Sprintf("The brief is %d to %d characters.", codingMinPrompt, codingMaxPrompt))
		return
	}
	rs, bad := runSettingsFrom(r)
	if bad != "" {
		writeRowError(w, "coding-result", bad)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	// A form drawn by this page says what the brief was; one without
	// prompt_was always saves the brief.
	_, drawn := r.PostForm["prompt_was"]
	briefChanged := !drawn || !sameBrief(prompt, r.PostFormValue("prompt_was"))
	if briefChanged {
		if err := a.coder.SetRequest(ctx, slug, prompt); err != nil {
			writeRowError(w, "coding-result", codingErrText(err))
			return
		}
	}
	if !rs.Empty() {
		if err := a.coder.SetSettings(ctx, slug, rs); err != nil {
			writeRowError(w, "coding-result", codingErrText(err))
			return
		}
	}
	note := "Saved."
	if briefChanged && rs.Empty() {
		note = "Brief saved."
	}
	if !briefChanged && rs.Empty() {
		note = "Nothing changed."
	}
	a.writeCodingTask(w, r, slug, note)
}

// positive parses an optional form number: 0 when empty.
func positive(s string, integer bool) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, true
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 || math.IsInf(v, 0) || (integer && v != math.Trunc(v)) {
		return 0, false
	}
	return v, true
}

// handleCodingPropose is the New coding task form on the Projects page.
func (a *app) handleCodingPropose(w http.ResponseWriter, r *http.Request) {
	if a.coder == nil {
		writeFragmentError(w, codingOffNote)
		return
	}
	if len(a.codingCatalog(r.Context()).Repos) == 0 {
		writeFragmentError(w, codingNoReposNote)
		return
	}
	if err := r.ParseForm(); err != nil {
		writeFragmentError(w, "Bad form.")
		return
	}
	p := coder.Proposal{
		Title:  strings.Join(strings.Fields(r.PostFormValue("title")), " "),
		Repo:   strings.TrimSpace(r.PostFormValue("repo")),
		Base:   strings.TrimSpace(r.PostFormValue("base")),
		Prompt: strings.TrimSpace(r.PostFormValue("prompt")),
	}
	budget, ok1 := positive(r.PostFormValue("budget_usd"), false)
	thread, ok2 := positive(r.PostFormValue("thread_budget_usd"), false)
	limit, ok3 := positive(r.PostFormValue("time_limit_min"), true)
	switch {
	case p.Title == "" || len(p.Title) > 200:
		writeFragmentError(w, "Give the task a title (up to 200 characters).")
		return
	case !validRepoName.MatchString(p.Repo):
		writeFragmentError(w, "Pick a repository.")
		return
	case p.Base != "" && !validBaseName.MatchString(p.Base):
		writeFragmentError(w, "The base is a branch name, such as main.")
		return
	case len(p.Prompt) < codingMinPrompt || len(p.Prompt) > codingMaxPrompt:
		writeFragmentError(w, fmt.Sprintf("The brief is %d to %d characters.", codingMinPrompt, codingMaxPrompt))
		return
	case !ok1 || !ok2 || !ok3:
		writeFragmentError(w, "Budgets are dollars above zero and the time limit whole minutes, or leave them empty for the defaults.")
		return
	}
	p.BudgetUSD, p.ThreadBudgetUSD, p.TimeLimitMin = budget, thread, int(limit)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	slug, err := a.coder.Propose(ctx, p)
	if err != nil {
		writeFragmentError(w, codingErrText(err))
		return
	}
	if !validProjectSlug.MatchString(slug) {
		writeFragmentError(w, "The coding service answered without a usable name; see Projects.")
		return
	}
	log.Printf("coding: proposed %s on %s", slug, p.Repo)
	w.Header().Set("HX-Trigger", "projects-changed")
	writeFragmentOK(w, fmt.Sprintf(`Proposed <a href="/project?slug=%s">%s</a>. Open it to check the brief and approve it.`,
		templateEscape(slug), templateEscape(p.Title)))
}

// codingWaiting is one coding task waiting on the operator, for the
// dashboard's notice.
type codingWaiting struct {
	Slug, Title, What, Since string
	at                       string
}

func codingWhat(status string) string {
	switch status {
	case "proposed":
		return "to approve"
	case "review":
		return "to review"
	case "awaiting-input":
		return "a question"
	case "blocked":
		return "stopped"
	}
	return status
}

// codingWaitingList reads the vault (never the service, so the dashboard
// doesn't wait on it): coding tasks waiting on the operator, oldest first.
func (a *app) codingWaitingList() []codingWaiting {
	projects, err := a.scanner.ListProjects()
	if err != nil {
		log.Printf("list projects: %v", err)
		return nil
	}
	var out []codingWaiting
	for _, p := range projects {
		if p.Kind != "coding" || !vault.CodingWaitsOnOperator(p.CodingStatus) {
			continue
		}
		at := p.YourTurnSince
		if at == "" {
			at = p.Created
		}
		out = append(out, codingWaiting{Slug: p.Slug, Title: p.Title, What: codingWhat(p.CodingStatus), Since: whenLabel(at), at: at})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at < out[j].at })
	return out
}

// codingRoutes adds the coding page's routes. Every POST passes the
// cross-origin check first: a reply is an instruction the agent acts
// on, so another site must not be able to post one through the
// operator's browser.
func (a *app) codingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /coding/live", a.handleCodingLive)
	mux.HandleFunc("GET /coding/setup", a.handleCodingSetup)
	// GitHub sends the browser back here from another site: a GET, which
	// changes nothing unless the state this browser holds says the start
	// was its own (coding_setup_app.go).
	mux.HandleFunc("GET "+appReturnPath, a.handleMakerAppCreated)
	cop := http.NewCrossOriginProtection()
	post := func(path string, h http.HandlerFunc) { mux.Handle("POST "+path, cop.Handler(h)) }
	post("/api/coding/propose", a.handleCodingPropose)
	post("/api/coding/project-guide", a.handleProjectGuide)
	post("/api/coding/project", a.handleCreateProject)
	post("/api/coding/check", a.handleCodingCheck)
	post("/api/coding/maker-check", a.handleMakerCheck)
	post("/api/coding/maker-key", a.handleMakerKey)
	post("/api/coding/maker-key/remove", a.handleMakerKeyRemove)
	post("/api/coding/maker-app/start", a.handleMakerAppStart)
	post("/api/coding/maker-app/check", a.handleMakerAppCheck)
	post("/api/coding/request", a.handleCodingRequest)
	post("/api/coding/reply", a.handleCodingReply)
	post("/api/coding/approve", a.handleCodingApprove)
	post("/api/coding/stop", a.codingAction("stop", (*coder.Client).Stop, "Stopping. The run commits its work and comes back."))
	post("/api/coding/close", a.codingAction("close", (*coder.Client).Close, "Closed. The branch and the pull request stay."))
}

// sameBrief says whether the brief in the box is the one the page drew,
// ignoring the line endings a browser may rewrite.
func sameBrief(now, was string) bool {
	norm := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	return norm(now) == norm(was)
}
