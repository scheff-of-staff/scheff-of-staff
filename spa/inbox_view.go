package main

// The Inbox page as a view: one of four at a time (To file, This week,
// Notices, Everything), each a different cut of the same captures, with
// a filter by title whose counts follow it. Pure functions over the
// scanned items; the handler reads the parameters and renders.

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/scheff-of-staff/scheff-of-staff/spa/vault"
)

// inboxWeek is how far back "This week" looks.
const inboxWeek = 7 * 24 * time.Hour

// inboxViews are the tabs, in order. The first is the default.
var inboxViews = []struct{ Key, Label, Empty, Match string }{
	{"tofile", "To file", "Nothing to file.", "captures to file"},
	{"week", "This week", "Nothing this week.", "captures this week"},
	{"notices", "Notices", "No notices.", "notices"},
	{"all", "Everything", "No captures.", "captures"},
}

// inboxViewParam allow-lists the view parameter; anything else is the
// default view, so an unknown value never reaches the page.
func inboxViewParam(s string) string {
	for _, v := range inboxViews {
		if s == v.Key {
			return s
		}
	}
	return inboxViews[0].Key
}

// inboxHref is the address of a view with a filter: tidy, so the
// default view with no filter is plain /inbox.
func inboxHref(view, q string) string {
	v := url.Values{}
	if q != "" {
		v.Set("q", q)
	}
	if view != inboxViews[0].Key {
		v.Set("view", view)
	}
	if len(v) == 0 {
		return "/inbox"
	}
	return "/inbox?" + v.Encode()
}

type inboxTab struct {
	Key, Label, Href string
	Count            int
	Current          bool
}

// inboxRow is one line of the list: the capture (or Gmail summary) and
// the facts shown beside its title.
type inboxRow struct {
	listView
	Cat     string // capture category: the dot's colour
	Turn    string // what waits on the operator: "to file", "your turn: questions"
	Project string // the linked project's slug
	Prio    string // high | med | low
	Due     string // the due label, when set
	DueCls  string // the due badge's urgency class
	State   string // "" (open), parked, done
	Msgs    string // a Gmail summary's message count
	Summary bool
	// Superseded: a question notice with a newer notice for the same
	// project (a later reminder, or the research came ready).
	Superseded bool
}

type inboxGroup struct {
	Label   string
	Heading bool
	Dim     bool
	Rows    []inboxRow
}

type inboxView struct {
	View      string
	Query     string
	ClearHref string
	Tabs      []inboxTab
	Groups    []inboxGroup
	// Empty is the note when the view has no rows; Elsewhere the tabs
	// that do have some, so they are one click away.
	Empty     string
	Elsewhere []inboxTab
	// Total is everything the page knows about, before the filter:
	// zero means a first run, with no tabs to show.
	Total int
}

// captureNeedsResolve says whether a capture still carries a project
// suggestion the operator hasn't answered. project_resolved is a slug
// once resolved; YAML null, "" or missing means not yet.
func captureNeedsResolve(fm map[string]any) bool {
	sugType, _ := fm["project_suggestion_type"].(string)
	if sugType != "existing" && sugType != "new" {
		return false
	}
	v, present := fm["project_resolved"]
	if !present || v == nil {
		return true
	}
	s, _ := v.(string)
	return s == ""
}

// captureIsNotice says whether a capture is one of the workflows'
// messages (the research runner's "ready" and "has questions") rather
// than something the operator wrote.
func captureIsNotice(fm map[string]any) bool {
	src, _ := fm["source"].(string)
	return src == "research-runner"
}

// toInboxRow reads the facts a row shows out of a capture. state is
// "" for an open capture, parked or done.
func toInboxRow(lv listView, state string) inboxRow {
	fm := lv.FrontMatter
	r := inboxRow{listView: lv, State: state}
	if src, _ := fm["source"].(string); src == "gmail-summary-webhook" {
		r.Summary = true
		if n, ok := fm["message_count"]; ok && n != nil {
			r.Msgs = fmt.Sprintf("%v", n)
		}
		return r
	}
	r.Cat, _ = fm["category"].(string)
	r.Project = vault.CaptureProject(fm)
	r.Prio = vault.CapturePriority(fm)
	if d := vault.CaptureDue(fm); d != "" {
		r.Due, r.DueCls = dueLabel(d), dueClass(d)
	}
	switch {
	case state != "":
	case captureNeedsResolve(fm):
		r.Turn = "to file"
	case captureIsNotice(fm) && strings.HasPrefix(lv.Title, "Research has questions"):
		r.Turn = "your turn: questions"
	}
	return r
}

// noticeTime orders a project's notices: the workflow's created stamp,
// or the file's time when there is none.
func noticeTime(r inboxRow) time.Time {
	if s, _ := r.FrontMatter["created"].(string); s != "" {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t
		}
	}
	return r.MTime
}

// supersedeNotices keeps one turn per project. The research workflow
// writes a "has questions" notice when a project pauses, then one a day
// until the answers come, and a "ready" notice when it finishes; only a
// project's newest open notice can be the operator's turn. Earlier
// question notices lose the marker and are shown superseded. Runs on
// the open rows before any title filter, so hiding the newest notice
// does not revive an earlier one.
func supersedeNotices(open []inboxRow) {
	newest := map[string]time.Time{}
	for _, r := range open {
		if captureIsNotice(r.FrontMatter) && r.Project != "" && noticeTime(r).After(newest[r.Project]) {
			newest[r.Project] = noticeTime(r)
		}
	}
	for i := range open {
		r := &open[i]
		if r.Turn == "your turn: questions" && noticeTime(*r).Before(newest[r.Project]) {
			r.Turn, r.Superseded = "", true
		}
	}
}

// captureState is a capture's bucket from its status: "" for open,
// done, or parked for everything set aside.
func captureState(fm map[string]any) string {
	switch vault.CaptureStatus(fm) {
	case "open":
		return ""
	case "done":
		return "done"
	default:
		return "parked"
	}
}

func inboxTitleMatches(lv listView, q string) bool {
	return q == "" || strings.Contains(strings.ToLower(lv.Title), strings.ToLower(q))
}

// buildInboxView cuts the scanned lists into the view asked for. active,
// parked and done are captures by status (done already limited to the
// recent window); summaries are the Gmail summaries of the last days.
func buildInboxView(active, parked, done, summaries []listView, view, q string, now time.Time) inboxView {
	v := inboxView{View: view, Query: q, ClearHref: inboxHref(view, ""), Total: len(active) + len(parked) + len(done) + len(summaries)}
	rows := func(in []listView, state string) []inboxRow {
		out := make([]inboxRow, 0, len(in))
		for _, lv := range in {
			out = append(out, toInboxRow(lv, state))
		}
		return out
	}
	matching := func(in []inboxRow) []inboxRow {
		var out []inboxRow
		for _, r := range in {
			if inboxTitleMatches(r.listView, q) {
				out = append(out, r)
			}
		}
		return out
	}
	allOpen := rows(active, "")
	supersedeNotices(allOpen)
	open, park, fin, sums := matching(allOpen), matching(rows(parked, "parked")), matching(rows(done, "done")), matching(rows(summaries, ""))

	cut := func(key string) (groups []inboxGroup) {
		add := func(label string, heading, dim bool, rows []inboxRow) {
			if len(rows) > 0 {
				groups = append(groups, inboxGroup{Label: label, Heading: heading, Dim: dim, Rows: rows})
			}
		}
		pick := func(rows []inboxRow, f func(inboxRow) bool) []inboxRow {
			var out []inboxRow
			for _, r := range rows {
				if f(r) {
					out = append(out, r)
				}
			}
			return out
		}
		switch key {
		case "tofile":
			add("To file", false, false, pick(open, func(r inboxRow) bool { return r.Turn == "to file" }))
		case "week":
			add("This week", false, false, pick(open, func(r inboxRow) bool { return now.Sub(r.MTime) < inboxWeek }))
		case "notices":
			add("Notices", false, false, append(pick(open, func(r inboxRow) bool { return captureIsNotice(r.FrontMatter) }), sums...))
		case "all":
			add("Open", false, false, open)
			add("Parked", true, true, park)
			add("Done", true, true, fin)
		}
		return groups
	}
	count := func(groups []inboxGroup) (n int) {
		for _, g := range groups {
			n += len(g.Rows)
		}
		return n
	}
	for _, def := range inboxViews {
		tab := inboxTab{Key: def.Key, Label: def.Label, Href: inboxHref(def.Key, q), Count: count(cut(def.Key)), Current: def.Key == view}
		v.Tabs = append(v.Tabs, tab)
		if tab.Current {
			v.Groups = cut(def.Key)
		}
	}
	if len(v.Groups) == 0 {
		for _, t := range v.Tabs {
			if !t.Current && t.Count > 0 {
				v.Elsewhere = append(v.Elsewhere, t)
			}
		}
		var def = inboxViews[0]
		for _, d := range inboxViews {
			if d.Key == view {
				def = d
			}
		}
		switch {
		case q != "" && len(v.Elsewhere) > 0:
			v.Empty = fmt.Sprintf("No %s match “%s”.", def.Match, q)
		case q != "":
			v.Empty = fmt.Sprintf("Nothing matches “%s”.", q)
		default:
			v.Empty = def.Empty
		}
	}
	return v
}

// briefToday is the brief's one line for the strip: the first line
// under its "## Today" heading, or the first line of prose when there
// is no such heading. Emphasis marks are dropped.
func briefToday(md string) string {
	lines := strings.Split(md, "\n")
	from := 0
	for i, ln := range lines {
		if strings.TrimSpace(ln) == "## Today" {
			from = i + 1
			break
		}
	}
	for _, ln := range lines[from:] {
		s := strings.TrimSpace(ln)
		if s == "" || strings.HasPrefix(s, "#") {
			if strings.HasPrefix(s, "#") && from > 0 {
				break
			}
			continue
		}
		return strings.Trim(s, "*_ ")
	}
	return ""
}
