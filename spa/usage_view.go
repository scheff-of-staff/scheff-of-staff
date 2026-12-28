package main

// Usage (slice 2 of usage tracking): what the model calls cost, read from
// the gateway's spend log (package usage). A research or coding project's
// page loads its Usage section by itself (handleProjectUsage): the
// project's runs, newest first, each opening in place to its calls
// (handleRunUsage). /usage adds up a period's labelled calls by project,
// service, kind, stage and day (handleUsage). The dashboard only reads:
// two gateway routes, with the key it already holds for search. It never
// asks for a prompt or a reply, and the pages show numbers, names and
// labels only.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/scheff-of-staff/scheff-of-staff/spa/usage"
	"github.com/scheff-of-staff/scheff-of-staff/spa/vault"
)

const (
	// usageLookback is how far back a project without a created date is
	// read.
	usageLookback = 730 * 24 * time.Hour
	// usageMargin widens a project's window: a day before it was created
	// (the date may be another zone's) and a day ahead of now.
	usageMargin = 24 * time.Hour
	// A run's calls are read from an hour before its id's time (the clock
	// that named it may run ahead) to three days after: one run is one job.
	runLead = time.Hour
	runSpan = 72 * time.Hour
	// runMaxCalls caps one run's list.
	runMaxCalls = 2000
	// usageTimeout bounds a page's reading, paging included.
	usageTimeout = 25 * time.Second
	// dayAsks is how many single-day totals are asked at once.
	dayAsks = 4
)

func (a *app) usageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /usage", a.handleUsage)
	mux.HandleFunc("GET /usage/project", a.handleProjectUsage)
	mux.HandleFunc("GET /usage/run", a.handleRunUsage)
}

// now is the dashboard's clock; tests set a.clock. Times show in its zone
// (TZ), and a period's days are UTC days, as the gateway counts them.
func (a *app) now() time.Time {
	if a.clock != nil {
		return a.clock()
	}
	return time.Now()
}

// gateway is the usage client; without one, every read says there is no
// key.
func (a *app) gateway() *usage.Client {
	if a.usage != nil {
		return a.usage
	}
	return &usage.Client{}
}

// usagePage feeds usage.html, the page that works without scripts; View
// picks what it shows.
type usagePage struct {
	View         string // "overview", "project" or "run"
	Title        string
	Slug         string
	ProjectTitle string
	Panel        *usagePanel
	Run          *usageRunPage
	Overview     *usageOverview
}

// usagePanel is a project's Usage section.
type usagePanel struct {
	Slug      string
	Plain     bool // neither research nor coding: no runs to show
	Error     string
	Empty     string
	Facts     []string
	ListTitle string
	Runs      []usageRunRow
	More      string
	Foot      string
}

type usageRunRow struct {
	ID    string
	When  string
	Facts []string
}

// usageCalls is one run's calls, oldest first.
type usageCalls struct {
	Key   string // what the run was found by: its session or its key
	Error string
	Empty string
	Calls []usageCallRow
	More  string
}

type usageCallRow struct {
	Title  string
	Failed bool
	Facts  []string
}

type usageRunPage struct {
	Heading string
	Facts   []string
	Calls   usageCalls
}

type usageOverview struct {
	Periods  []usagePeriodTab
	Error    string
	Facts    []string
	Groups   []usageGroupView
	ShowDays bool
	Days     []usageDayRow
	DaysNote string
}

type usagePeriodTab struct {
	Key, Label, Href string
	Current          bool
}

type usageGroupView struct {
	Title string
	Rows  []usageBucketRow
}

type usageBucketRow struct {
	Name  string
	Slug  string // a project in the vault: the name links to its Usage section
	Facts []string
}

type usageDayRow struct {
	ISO, Date, Spend string
	Bar              int  // the day's spend against the period's costliest day, 0 to 100
	Zero             bool // nothing spent that day: its amount is muted
}

// handleProjectUsage is a project's Usage section: htmx swaps it into
// the project's page; without htmx it is a page of its own.
func (a *app) handleProjectUsage(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("slug")
	if !validProjectSlug.MatchString(slug) {
		http.Error(w, "invalid project slug", http.StatusBadRequest)
		return
	}
	body, err := a.scanner.LoadProject(slug)
	if err != nil {
		log.Printf("usage: load project %q: %v", slug, err)
		http.Error(w, "project not found", http.StatusNotFound)
		return
	}
	panel := a.projectPanel(r.Context(), slug, body.FrontMatter, a.now())
	a.renderUsage(w, r, "usage-panel", panel, usagePage{
		View: "project", Title: "Usage of " + body.Title, Slug: slug, ProjectTitle: body.Title, Panel: panel,
	})
}

func (a *app) projectPanel(ctx context.Context, slug string, fm map[string]any, now time.Time) *usagePanel {
	p := &usagePanel{Slug: slug}
	kind := usageKind(fm)
	if kind == "" {
		p.Plain = true
		return p
	}
	from, to := projectWindow(fm, now)
	q := usage.Query{From: from, To: to}
	if kind == usage.KindResearch {
		q.Session = usage.SessionPrefix(kind, slug)
	} else {
		q.KeyAlias = usage.CoderKeyPrefix(slug)
	}
	ctx, cancel := context.WithTimeout(ctx, usageTimeout)
	defer cancel()
	calls, more, err := a.gateway().Calls(ctx, q, usage.DefaultMaxCalls)
	if err != nil {
		log.Printf("usage: project %q: %v", slug, err)
		p.Error = usageErrText(err)
		return p
	}
	runs, total := usage.ProjectRuns(calls, kind, slug)
	if len(runs) == 0 {
		p.Empty = usageEmpty(kind)
		return p
	}
	p.Facts = []string{usageMoney(total.Spend), countOf(len(runs), "run"), countOf(total.Calls, "call")}
	if total.Failed > 0 {
		p.Facts = append(p.Facts, strconv.Itoa(total.Failed)+" failed")
	}
	p.ListTitle = usageKindLabel(kind) + " runs, newest first"
	for _, run := range runs {
		p.Runs = append(p.Runs, usageRunRow{ID: run.ID, When: usageWhen(runStart(run), now), Facts: runFacts(run)})
	}
	if more {
		p.More = "This counts the newest " + commas(usage.DefaultMaxCalls) + " calls; older ones may be missing."
	}
	p.Foot = usageFoot(kind)
	return p
}

// handleRunUsage lists one run's calls: htmx puts them in the run's row;
// without htmx they are a page of their own.
func (a *app) handleRunUsage(w http.ResponseWriter, r *http.Request) {
	slug, run := r.URL.Query().Get("slug"), r.URL.Query().Get("run")
	if !validProjectSlug.MatchString(slug) || !usage.ValidRunID(run) {
		http.Error(w, "invalid project or run", http.StatusBadRequest)
		return
	}
	body, err := a.scanner.LoadProject(slug)
	if err != nil {
		log.Printf("usage: load project %q: %v", slug, err)
		http.Error(w, "project not found", http.StatusNotFound)
		return
	}
	kind := usageKind(body.FrontMatter)
	if kind == "" {
		http.Error(w, "this project has no runs", http.StatusNotFound)
		return
	}
	now := a.now()
	start, _ := usage.RunStart(run)
	q := usage.Query{From: start.Add(-runLead), To: start.Add(runSpan)}
	view := usageCalls{}
	if kind == usage.KindResearch {
		q.Session = usage.SessionPrefix(kind, slug) + run
		view.Key = "session " + q.Session
	} else {
		q.KeyAlias = usage.CoderKeyPrefix(slug) + run
		view.Key = "key " + q.KeyAlias
	}
	page := &usageRunPage{Heading: usageKindLabel(kind) + " run, " + usageWhen(start, now)}
	ctx, cancel := context.WithTimeout(r.Context(), usageTimeout)
	defer cancel()
	calls, more, err := a.gateway().Calls(ctx, q, runMaxCalls)
	if err != nil {
		log.Printf("usage: run %q %s: %v", slug, run, err)
		view.Error = usageErrText(err)
	} else {
		runs, _ := usage.ProjectRuns(calls, kind, slug)
		for _, found := range runs {
			if found.ID != run {
				continue
			}
			page.Facts = runFacts(found)
			for _, c := range found.Calls {
				view.Calls = append(view.Calls, usageCallRowOf(c, found.Start, now))
			}
		}
		if len(view.Calls) == 0 {
			view.Empty = "The gateway's log has no calls for this run."
		}
		if more {
			view.More = "Only the newest " + commas(runMaxCalls) + " calls are listed."
		}
	}
	page.Calls = view
	a.renderUsage(w, r, "usage-calls", view, usagePage{
		View: "run", Title: page.Heading, Slug: slug, ProjectTitle: body.Title, Run: page,
	})
}

// usagePeriod is one of the overview's periods; Days 0 is all time.
type usagePeriod struct {
	Key, Label, Href string
	Days             int
}

var usagePeriods = []usagePeriod{
	{Key: "7d", Label: "Last 7 days", Href: "/usage?period=7d", Days: 7},
	{Key: "30d", Label: "Last 30 days", Href: "/usage", Days: 30},
	{Key: "all", Label: "All time", Href: "/usage?period=all"},
}

// usagePeriodOf is the period a query asks for; anything else is the last
// 30 days.
func usagePeriodOf(key string) usagePeriod {
	for _, p := range usagePeriods {
		if p.Key == key {
			return p
		}
	}
	return usagePeriods[1]
}

// handleUsage is the overview: a period's labelled calls by project,
// service, kind, stage, effort (and owner, once calls carry it) and day.
func (a *app) handleUsage(w http.ResponseWriter, r *http.Request) {
	period := usagePeriodOf(r.URL.Query().Get("period"))
	o := &usageOverview{}
	for _, p := range usagePeriods {
		o.Periods = append(o.Periods, usagePeriodTab{Key: p.Key, Label: p.Label, Href: p.Href, Current: p.Key == period.Key})
	}
	var from, to time.Time
	if period.Days > 0 {
		to = utcDay(a.now())
		from = to.AddDate(0, 0, -(period.Days - 1))
	}
	ctx, cancel := context.WithTimeout(r.Context(), usageTimeout)
	defer cancel()
	tt, err := a.gateway().TagTotals(ctx, from, to)
	if err != nil {
		log.Printf("usage: totals: %v", err)
		o.Error = usageErrText(err)
	} else if sum := usage.Summarize(tt); sum.Calls > 0 || len(sum.Groups) > 0 {
		o.Facts = []string{usageMoney(sum.Spend), countOf(sum.Calls, "labelled call")}
		if period.Days > 0 {
			o.Facts = append(o.Facts, dayRange(from, to)+", UTC days")
		}
		titles := a.projectTitles()
		for _, g := range sum.Groups {
			o.Groups = append(o.Groups, usageGroupOf(g, titles))
		}
		if period.Days > 0 {
			o.ShowDays = true
			o.Days, o.DaysNote = a.usageDays(ctx, from, period.Days)
		}
	}
	a.renderUsage(w, r, "", nil, usagePage{View: "overview", Title: "Usage and cost", Overview: o})
}

// usageDays is each day's labelled spend, newest first, asked a few days
// at a time. A day the gateway doesn't answer leaves the days out.
func (a *app) usageDays(ctx context.Context, from time.Time, n int) ([]usageDayRow, string) {
	spend := make([]float64, n)
	errs := make([]error, n)
	sem := make(chan struct{}, dayAsks)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			d := from.AddDate(0, 0, i)
			tt, err := a.gateway().TagTotals(ctx, d, d)
			if err != nil {
				errs[i] = err
				return
			}
			for _, t := range tt {
				if t.Key == "service" {
					spend[i] += t.Spend
				}
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			log.Printf("usage: a day's totals: %v", err)
			return nil, "The gateway didn't answer for every day, so the days are left out. " + usageErrText(err)
		}
	}
	top := 0.0
	for _, s := range spend {
		top = max(top, s)
	}
	rows := make([]usageDayRow, 0, n)
	for i := n - 1; i >= 0; i-- {
		d := from.AddDate(0, 0, i)
		row := usageDayRow{ISO: d.Format("2006-01-02"), Date: d.Format("Mon 2 Jan"), Spend: usageMoney(spend[i]), Zero: spend[i] == 0}
		if top > 0 {
			row.Bar = int(math.Round(spend[i] / top * 100))
		}
		rows = append(rows, row)
	}
	return rows, ""
}

// projectTitles maps the vault's project slugs to their titles, so the
// overview names the projects it knows and links them.
func (a *app) projectTitles() map[string]string {
	projects, err := a.scanner.ListProjects()
	if err != nil {
		log.Printf("usage: list projects: %v", err)
		return nil
	}
	titles := make(map[string]string, len(projects))
	for _, p := range projects {
		titles[p.Slug] = p.Title
	}
	return titles
}

// renderUsage answers htmx with the fragment (a project's section, a
// run's calls) and anything else with the whole page. The pages run no
// inline script, so they carry the coding page's policy.
func (a *app) renderUsage(w http.ResponseWriter, r *http.Request, fragment string, part any, page usagePage) {
	name, data := "usage.html", any(page)
	if fragment != "" && r.Header.Get("HX-Request") == "true" {
		name, data = fragment, part
	}
	var buf bytes.Buffer
	if err := a.templates.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("execute %s: %v", name, err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", "HX-Request")
	h.Set("Content-Security-Policy", codingCSP)
	_, _ = buf.WriteTo(w)
}

// usageKind is the kind of run a project's usage is read for: research,
// coding, or "" for a plain project.
func usageKind(fm map[string]any) string {
	switch {
	case vault.ResearchFromFrontMatter(fm) != nil:
		return usage.KindResearch
	case isCodingProject(fm):
		return usage.KindCoding
	}
	return ""
}

func usageKindLabel(kind string) string {
	if kind == usage.KindCoding {
		return "Coding"
	}
	return "Research"
}

// projectWindow is the time a project's calls are read over: from a day
// before it was created (two years back when it doesn't say) to a day
// ahead of now.
func projectWindow(fm map[string]any, now time.Time) (from, to time.Time) {
	to = now.Add(usageMargin)
	if created, ok := projectCreated(fm); ok && created.Before(now) {
		return created.Add(-usageMargin), to
	}
	return now.Add(-usageLookback), to
}

// projectCreated reads the created date: a date, or a time with its zone.
func projectCreated(fm map[string]any) (time.Time, bool) {
	switch v := fm["created"].(type) {
	case time.Time:
		return v.UTC(), !v.IsZero()
	case string:
		s := strings.TrimSpace(v)
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UTC(), true
			}
		}
	}
	return time.Time{}, false
}

// runStart is when a run began: its id's time, else its first call.
func runStart(run usage.Run) time.Time {
	if t, ok := usage.RunStart(run.ID); ok {
		return t
	}
	return run.Start
}

// runFacts is a run's line of facts: cost, calls, how long, failures,
// stages, effort and models.
func runFacts(run usage.Run) []string {
	facts := []string{usageMoney(run.Spend), countOf(len(run.Calls), "call")}
	if d := run.End.Sub(run.Start); d > 0 {
		facts = append(facts, usageDuration(d))
	}
	if run.Failed > 0 {
		facts = append(facts, strconv.Itoa(run.Failed)+" failed")
	}
	if len(run.Stages) > 0 {
		facts = append(facts, strings.Join(run.Stages, ", "))
	}
	if run.Effort != "" {
		facts = append(facts, "effort "+run.Effort)
	}
	if len(run.Models) > 0 {
		facts = append(facts, strings.Join(run.Models, ", "))
	}
	return facts
}

// usageCallRowOf is one call: its stage (or model), then when, the model,
// tokens in and out, how long and what it cost.
func usageCallRowOf(c usage.Call, runStarted, now time.Time) usageCallRow {
	row := usageCallRow{Title: c.Label("stage"), Failed: c.Failed}
	if row.Title == "" {
		row.Title = c.Model
	}
	if row.Title == "" {
		row.Title = "call"
	}
	row.Facts = append(row.Facts, usageCallTime(c.Start, runStarted, now))
	if c.Model != "" && c.Model != row.Title {
		row.Facts = append(row.Facts, c.Model)
	}
	row.Facts = append(row.Facts, commas(c.In)+" in", commas(c.Out)+" out")
	if c.Duration > 0 {
		row.Facts = append(row.Facts, usageDuration(c.Duration))
	}
	row.Facts = append(row.Facts, usageCallMoney(c.Spend))
	if c.Failed {
		row.Facts = append(row.Facts, "failed")
	}
	return row
}

func usageGroupOf(g usage.Group, titles map[string]string) usageGroupView {
	v := usageGroupView{Title: "By " + g.Key}
	for _, b := range g.Buckets {
		row := usageBucketRow{Name: usageValueName(g.Key, b.Value)}
		if title, ok := titles[b.Value]; ok && g.Key == "project" {
			row.Name, row.Slug = title, b.Value
		}
		row.Facts = []string{usageMoney(b.Spend), usageShare(b.Share), countOf(b.Calls, "call")}
		v.Rows = append(v.Rows, row)
	}
	return v
}

// usageValueName names a label's value in words where it has a name.
func usageValueName(key, value string) string {
	names := map[string]map[string]string{
		"service": {"runner": "Research runner", "forager": "Forager", "coder": "Coding agent",
			"writer": "Writer", "reader": "Reader", "dashboard": "Dashboard", "orchestrator": "n8n workflows"},
		"kind": {"research": "Research", "coding": "Coding", "check": "Text checks",
			"writing": "Writing", "voice": "Voice builder", "reading": "Reading", "search": "Search",
			"capture": "Captures", "mail": "Mail summaries", "brief": "Morning brief"},
	}
	if n, ok := names[key][value]; ok {
		return n
	}
	return value
}

func usageEmpty(kind string) string {
	if kind == usage.KindCoding {
		return "No calls yet: a coding run's calls show here once it has started."
	}
	return "No labelled calls yet. Research runs label their calls from scheff-runner 0.6.0 on; runs from before that don't show here."
}

func usageFoot(kind string) string {
	if kind == usage.KindCoding {
		return "Each coding run calls the gateway with a key of its own; this counts what the gateway logged under those keys, runs from before the labels included."
	}
	return "This counts what the gateway logged for the project's research runs, the forager's scoring for them included, so it can differ from the spend the runner keeps for the budget. Runs label their calls from scheff-runner 0.6.0 on."
}

// usageErrText says what went wrong reading the gateway, and what to do.
func usageErrText(err error) string {
	var se *usage.StatusError
	switch {
	case errors.Is(err, usage.ErrNoKey):
		return "The dashboard has no key for the gateway, so it can't read usage: the deploy generates SPA_USAGE_KEY for it, which replaced LITELLM_MASTER_KEY here (docs/operations.md, Usage and cost)."
	case errors.As(err, &se) && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden):
		return fmt.Sprintf("The gateway refused the dashboard's key (HTTP %d): SPA_USAGE_KEY isn't registered with the gateway; make litellm-keys on the server registers it.", se.Code)
	case errors.As(err, &se):
		return fmt.Sprintf("The gateway didn't answer (HTTP %d). Try again in a minute; if it keeps failing, the gateway's log says why.", se.Code)
	}
	return "The gateway didn't answer. Try again in a minute; if it keeps failing, check that it is running."
}

// usageMoney is a total in dollars: cents, or "under $0.01".
func usageMoney(v float64) string {
	if v > 0 && v < 0.01 {
		return "under $0.01"
	}
	cents := int64(math.Round(v * 100))
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s$%s.%02d", sign, commas64(cents/100), cents%100)
}

// usageCallMoney is one call's cost, to a hundredth of a cent.
func usageCallMoney(v float64) string {
	if v > 0 && v < 0.0001 {
		return "under $0.0001"
	}
	return fmt.Sprintf("$%.4f", v)
}

// usageShare is a part of a period, in whole percent.
func usageShare(f float64) string {
	pct := math.Round(f * 100)
	if f > 0 && pct < 1 {
		return "under 1%"
	}
	return strconv.Itoa(int(pct)) + "%"
}

// usageDuration is how long something took: seconds (a tenth under
// ten), then minutes, then hours and minutes, each rounded.
func usageDuration(d time.Duration) string {
	if d < 10*time.Second {
		return strconv.FormatFloat(math.Round(d.Seconds()*10)/10, 'f', -1, 64) + " s"
	}
	if s := int(math.Round(d.Seconds())); s < 60 {
		return strconv.Itoa(s) + " s"
	}
	mins := int(math.Round(d.Minutes()))
	switch {
	case mins < 60:
		return strconv.Itoa(mins) + " min"
	case mins%60 == 0:
		return strconv.Itoa(mins/60) + " h"
	}
	return fmt.Sprintf("%d h %d min", mins/60, mins%60)
}

// usageWhen is when a run started, in the dashboard's zone; the year only
// when it isn't this one.
func usageWhen(t, now time.Time) string {
	t = t.In(now.Location())
	if t.Year() != now.Year() {
		return t.Format("Mon 2 Jan 2006, 15:04")
	}
	return t.Format("Mon 2 Jan, 15:04")
}

// usageCallTime is when a call started; the day too when it isn't the
// day its run started.
func usageCallTime(t, runStarted, now time.Time) string {
	loc := now.Location()
	t, runStarted = t.In(loc), runStarted.In(loc)
	if t.YearDay() != runStarted.YearDay() || t.Year() != runStarted.Year() {
		return t.Format("Mon 2 Jan, 15:04:05")
	}
	return t.Format("15:04:05")
}

// dayRange names a span of days: "28 Nov to 27 Dec 2026".
func dayRange(from, to time.Time) string {
	if from.Year() == to.Year() {
		return from.Format("2 Jan") + " to " + to.Format("2 Jan 2006")
	}
	return from.Format("2 Jan 2006") + " to " + to.Format("2 Jan 2006")
}

// utcDay is the start of t's UTC day.
func utcDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// countOf counts things: "1 run", "2 runs".
func countOf(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return commas(n) + " " + thing + "s"
}

// commas writes a count with thousands separators: 2,103.
func commas(n int) string { return commas64(int64(n)) }

func commas64(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}
