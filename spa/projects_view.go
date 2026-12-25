package main

// The Projects page is a view, not a store: one status at a time, what
// waits on the operator first, then what moved last, and a filter by
// name. Tabs and the filter fetch this same page and swap the list in
// place, so every address also works as a plain link.

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/scheff-of-staff/scheff-of-staff/spa/vault"
)

// maxProjectFilter caps the filter text, in characters. The text is
// only compared in memory and echoed back escaped; the cap keeps a
// pasted page of text out of every link on the page.
const maxProjectFilter = 80

// projectStatuses is the order of the tabs and of the headings on All.
var projectStatuses = []struct{ Key, Label string }{
	{"active", "Active"},
	{"paused", "Paused"},
	{"done", "Done"},
	{"archived", "Archived"},
}

// projectStatusParam is the view a request asks for. Anything that
// isn't a known view is the default one, Active.
func projectStatusParam(s string) string {
	switch s {
	case "paused", "done", "archived", "all":
		return s
	}
	return "active"
}

// cleanProjectFilter trims the filter text, drops control characters
// and caps it at maxProjectFilter characters.
func cleanProjectFilter(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxProjectFilter {
		s = strings.TrimSpace(string(r[:maxProjectFilter]))
	}
	return s
}

// projectsHref is the tidy address of a view: the default status and
// an empty filter are left out.
func projectsHref(status, q string) string {
	v := url.Values{}
	if q != "" {
		v.Set("q", q)
	}
	if status != "active" {
		v.Set("status", status)
	}
	if len(v) == 0 {
		return "/projects"
	}
	return "/projects?" + v.Encode()
}

// projectTurn says what a project waits on the operator for, or "".
// The same rules as the dashboard: a coding task on the operator's
// turn, or research with open questions.
func projectTurn(p vault.ProjectMeta) string {
	if p.Kind == "coding" && vault.CodingWaitsOnOperator(p.CodingStatus) {
		return "your turn: " + codingWhat(p.CodingStatus)
	}
	if p.ResearchStatus == "awaiting-input" {
		return "your turn: a question"
	}
	return ""
}

// projectKindLabel names a research or coding project and, while it is
// under way, its state. A state the turn note or the tab already says
// is left out. Ordinary projects have no label.
func projectKindLabel(p vault.ProjectMeta) string {
	words := func(s string) string { return strings.ReplaceAll(s, "-", " ") }
	switch p.Kind {
	case "research":
		switch p.ResearchStatus {
		case "", "done", "awaiting-input":
			return "research"
		}
		return "research · " + words(p.ResearchStatus)
	case "coding":
		s := p.CodingStatus
		switch {
		case s == "" || s == "done" || vault.CodingWaitsOnOperator(s):
			return "coding"
		case s == "approved":
			return "coding · queued"
		}
		return "coding · " + words(s)
	}
	return ""
}

// movedLabel is a short age for "moved …": relative for a week, then
// the date, with the year once it isn't this one. A time ahead of the
// clock reads as "just now".
func movedLabel(now, t time.Time) string {
	t = t.In(now.Location())
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 48*time.Hour:
		return "yesterday"
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case t.Year() != now.Year():
		return t.Format("Jan 2, 2006")
	}
	return t.Format("Jan 2")
}

// projectRow is one line of the list.
type projectRow struct {
	Slug, Title string
	Turn        string // what it waits on the operator for, or ""
	Kind        string // "research · researching", "coding · running", or ""
	Open        int    // linked captures still open
	Moved       string // "3d ago"
	MovedISO    string

	status string
	moved  time.Time
}

func (r projectRow) matches(lowerQ string) bool {
	return lowerQ == "" ||
		strings.Contains(strings.ToLower(r.Title), lowerQ) ||
		strings.Contains(strings.ToLower(r.Slug), lowerQ)
}

// rankProjectRows puts what waits on the operator first, then what
// moved last; the slug settles ties so the order is stable.
func rankProjectRows(rows []projectRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if (a.Turn != "") != (b.Turn != "") {
			return a.Turn != ""
		}
		if !a.moved.Equal(b.moved) {
			return a.moved.After(b.moved)
		}
		return a.Slug < b.Slug
	})
}

type projectTab struct {
	Key, Label, Href string
	Count            int
	Current          bool
}

type projectGroup struct {
	Label   string
	Rows    []projectRow
	Heading bool // All shows each status under its heading
	Dim     bool // finished work reads quieter on All
}

// projectsView is everything the list part of the page shows.
type projectsView struct {
	Status      string // active | paused | done | archived | all
	StatusLabel string // "active", for "No active projects."
	Query       string
	Total       int // every project, whatever the filter
	Tabs        []projectTab
	Groups      []projectGroup
	Elsewhere   []projectTab // when this view is empty: the tabs that aren't
	ClearHref   string
}

// buildProjectsView turns the vault's projects into the view a request
// asks for. captures may be nil: the rows then show no open counts and
// order by the project notes alone.
func buildProjectsView(projects []vault.ProjectMeta, captures map[string]vault.ProjectCaptures, status, q string, now time.Time) projectsView {
	v := projectsView{Status: status, StatusLabel: status, Query: q, Total: len(projects), ClearHref: projectsHref(status, "")}
	lowerQ := strings.ToLower(q)
	totals := map[string]int{}
	byStatus := map[string][]projectRow{}
	matched := 0
	for _, p := range projects {
		st := p.Status
		switch st {
		case "paused", "done", "archived":
		default:
			st = "active"
		}
		totals[st]++
		pc := captures[p.Slug]
		moved := p.ModTime
		if pc.Latest.After(moved) {
			moved = pc.Latest
		}
		row := projectRow{
			Slug: p.Slug, Title: p.Title,
			Turn: projectTurn(p), Kind: projectKindLabel(p), Open: pc.Open,
			Moved: movedLabel(now, moved), MovedISO: moved.UTC().Format(time.RFC3339),
			status: st, moved: moved,
		}
		if row.matches(lowerQ) {
			byStatus[st] = append(byStatus[st], row)
			matched++
		}
	}
	for _, s := range projectStatuses {
		rankProjectRows(byStatus[s.Key])
		if s.Key != "active" && totals[s.Key] == 0 {
			continue // no tab for a status no project has
		}
		v.Tabs = append(v.Tabs, projectTab{Key: s.Key, Label: s.Label, Href: projectsHref(s.Key, q), Count: len(byStatus[s.Key]), Current: status == s.Key})
	}
	v.Tabs = append(v.Tabs, projectTab{Key: "all", Label: "All", Href: projectsHref("all", q), Count: matched, Current: status == "all"})

	for _, s := range projectStatuses {
		rows := byStatus[s.Key]
		if len(rows) == 0 || (status != "all" && status != s.Key) {
			continue
		}
		v.Groups = append(v.Groups, projectGroup{
			Label: s.Label, Rows: rows, Heading: status == "all",
			Dim: status == "all" && (s.Key == "done" || s.Key == "archived"),
		})
	}
	if len(v.Groups) == 0 && status != "all" {
		for _, s := range projectStatuses {
			if n := len(byStatus[s.Key]); n > 0 {
				v.Elsewhere = append(v.Elsewhere, projectTab{Label: fmt.Sprintf("%d in %s", n, s.Label), Href: projectsHref(s.Key, q)})
			}
		}
	}
	return v
}

// handleProjectsIndex renders /projects. ?status= picks the view and
// ?q= filters by title or slug; both are optional and neither is
// logged. The whole page is always returned: tabs and the filter pick
// the list out of it (hx-select), and a plain link gets the page.
func (a *app) handleProjectsIndex(w http.ResponseWriter, r *http.Request) {
	projects, err := a.scanner.ListProjects()
	if err != nil {
		log.Printf("list projects: %v", err)
		http.Error(w, "list failed", http.StatusInternalServerError)
		return
	}
	captures, err := a.scanner.CapturesPerProject()
	if err != nil {
		// The list is still worth showing without counts.
		log.Printf("captures per project: %v", err)
	}
	status := projectStatusParam(r.URL.Query().Get("status"))
	q := cleanProjectFilter(r.URL.Query().Get("q"))
	// The coding task form's repositories and the New project kind come
	// from the service (its allowlist grows with every new project), the
	// deploy's list standing in when it doesn't answer.
	cat := a.codingCatalog(r.Context())
	np := newProjectViewOf(cat)
	kinds := 0
	for _, on := range []bool{a.forwarder.ResearchCreateToken != "", a.coder != nil, np.Offered} {
		if on {
			kinds++
		}
	}
	data := struct {
		projectsView
		ResearchEnabled bool
		CodingEnabled   bool
		CodingRepos     []string
		CodingNoRepos   string
		NewProject      newProjectView
		Kinds           int
	}{
		buildProjectsView(projects, captures, status, q, time.Now()),
		a.forwarder.ResearchCreateToken != "", a.coder != nil, cat.Repos, codingNoReposNote, np, kinds,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// Typing in the filter replaces the address with the tidy form of
	// the view (a tab click pushes its own). htmx names the element
	// that asked in HX-Trigger.
	switch r.Header.Get("HX-Trigger") {
	case "project-filter", "project-filter-form":
		w.Header().Set("HX-Replace-Url", projectsHref(status, q))
	}
	if err := a.templates.ExecuteTemplate(w, "projects.html", data); err != nil {
		log.Printf("execute projects.html: %v", err)
	}
}
