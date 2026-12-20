package main

// New project (C7; docs/coding-agent.md, "New project"): under + New on
// the Projects page, an idea becomes a private repository. The form
// asks what the project is, who it is for, its persona, the stack and
// what to leave alone; the dashboard fills CLAUDE.md from the answers,
// a fixed frame around the operator's own words with no model call,
// and shows it for editing. Create sends the name, the one line, the
// stack and the guide to scheff-coder, which makes the repository
// through its maker App and says how far it got, step by step.
//
// The allowlist and the stacks come from the service (one reading,
// kept half a minute), so a repository made here is offered to the
// coding task form at once; the deploy's SCHEFF_CODER_REPOS is the
// fallback when the service doesn't answer.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
)

// Limits checked here for a quick message; the service checks them too.
const (
	projectMaxDescription = 200
	projectMaxGuide       = 16 << 10
	projectMaxAnswer      = 4000 // who it is for, the persona, leave alone: each
	projectMaxBody        = 128 << 10
	projectWait           = 110 * time.Second
)

// validProjectName is a repository's name as GitHub and the service
// take it from this form: lower case, so the name is also a module or
// package name.
var validProjectName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

const (
	catalogTTL        = 30 * time.Second
	catalogRetry      = 5 * time.Second // after the service didn't answer
	catalogTimeout    = 3 * time.Second
	projectsOnState   = "on"
	projectsOlderNote = "New projects need scheff-coder 0.5.0 or later"
)

// codingCatalog is what the Projects page learns from the service: the
// allowlist, the stacks and whether new projects are on. One copy,
// kept catalogTTL, so the tabs and the filter (which render the page
// again) don't ask three times a keystroke.
type codingCatalog struct {
	mu     sync.Mutex
	at     time.Time
	ttl    time.Duration
	repos  []coder.Repo
	stacks []coder.Stack
	health *coder.Health
	// reposErr and healthErr are the calls that failed; the view then
	// falls back (the deploy's list) or says nothing (new projects).
	reposErr, healthErr error
}

// catalogView is one reading of the catalog.
type catalogView struct {
	Repos  []string // names for the coding task form
	Live   bool     // Repos came from the service, not the deploy's environment
	Stacks []coder.Stack
	// Projects is "on", "off: <reason>", a note for an older service, or
	// "" when the service didn't answer: the form is then not offered.
	Projects string
}

// On says whether Create would be accepted.
func (v catalogView) On() bool { return v.Projects == projectsOnState }

// codingCatalog reads the catalog, from the service when the copy is
// older than its TTL. Without a coding service it is empty.
func (a *app) codingCatalog(ctx context.Context) catalogView {
	if a.coder == nil {
		return catalogView{}
	}
	c := &a.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || time.Since(c.at) >= c.ttl {
		c.fetch(ctx, a.coder)
	}
	return c.view(a.coderRepos)
}

// fetch asks the service for the three lists at once, within
// catalogTimeout, and keeps what came back.
func (c *codingCatalog) fetch(ctx context.Context, cl *coder.Client) {
	ctx, cancel := context.WithTimeout(ctx, catalogTimeout)
	defer cancel()
	var wg sync.WaitGroup
	var stacksErr error
	wg.Add(3)
	go func() { defer wg.Done(); c.repos, c.reposErr = cl.Repos(ctx) }()
	go func() { defer wg.Done(); c.stacks, stacksErr = cl.Stacks(ctx) }()
	go func() { defer wg.Done(); c.health, c.healthErr = cl.Health(ctx) }()
	wg.Wait()
	c.at, c.ttl = time.Now(), catalogTTL
	if c.reposErr != nil || c.healthErr != nil || stacksErr != nil {
		c.ttl = catalogRetry
		// One line, not three: the reason is the same for all of them.
		err := c.healthErr
		if err == nil {
			err = c.reposErr
		}
		if err == nil {
			err = stacksErr
		}
		if errors.Is(err, coder.ErrNotFound) {
			// A service older than 0.5.0 has no /repos and no /stacks.
			log.Print("coding catalog: the service has no allowlist route (older than 0.5.0); using the deploy's list")
		} else {
			log.Printf("coding catalog: %v", err)
		}
	}
}

// view is the catalog as the page uses it, with fallback the deploy's
// allowlist when the service didn't answer.
func (c *codingCatalog) view(fallback []string) catalogView {
	v := catalogView{Stacks: c.stacks}
	if c.reposErr == nil {
		v.Live = true
		for _, r := range c.repos {
			if validRepoName.MatchString(r.Name) {
				v.Repos = append(v.Repos, r.Name)
			}
		}
	} else {
		v.Repos = fallback
	}
	switch {
	case c.healthErr != nil:
	case c.health.Projects != "":
		v.Projects = c.health.Projects
	case c.health.Version != "":
		v.Projects = projectsOlderNote + "; this one is " + c.health.Version + "."
	default:
		v.Projects = projectsOlderNote + "."
	}
	return v
}

// reset forgets the copy, so the next page reads the service again: a
// project was just made.
func (c *codingCatalog) reset() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

// projectsNote is what the New project kind says instead of the form
// when the service has it off.
func projectsNote(v catalogView) string {
	if v.On() {
		return ""
	}
	if reason, ok := strings.CutPrefix(v.Projects, "off: "); ok {
		return sentence("New projects are off: "+reason) + " Setting them up: docs/operations.md, \"New project\"."
	}
	return v.Projects
}

// newProjectView is the New project kind on the Projects page.
type newProjectView struct {
	Offered bool // the service answered: the kind is shown, with the form or a note
	Note    string
	Stacks  []coder.Stack
	Box     projectGuideBox // the guide's box, empty until the answers fill it
}

func newProjectViewOf(v catalogView) newProjectView {
	return newProjectView{Offered: v.Projects != "", Note: projectsNote(v), Stacks: v.Stacks}
}

// guideAnswers is the New project form's answers: the operator's words.
type guideAnswers struct {
	Name, Description, For, Persona, LeaveAlone string
	Stack                                       *coder.Stack // nil when none is known
}

// howToWork closes every guide: the rules the house rules also hold,
// said in the project's own file so a session on the operator's
// machine reads the same.
const howToWork = "- Work on a branch and open a pull request; `main` takes pull requests only.\n" +
	"- Small commits with plain messages. Keep the README current when behaviour changes.\n" +
	"- Notes for a run arrive in `.local/` at the root: read them, never commit them.\n" +
	"- Ask when a choice changes what gets built; decide the small things and say so."

// projectGuide fills a project's CLAUDE.md: the operator's text,
// verbatim (line endings normalised, the ends trimmed), in a fixed
// frame of headings; an answer left empty leaves its section out.
func projectGuide(g guideAnswers) string {
	clean := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	var parts []string
	if name := clean(g.Name); name != "" {
		parts = append(parts, "# "+name)
	}
	if d := clean(g.Description); d != "" {
		parts = append(parts, d)
	}
	section := func(heading, text string) {
		if t := clean(text); t != "" {
			parts = append(parts, "## "+heading+"\n\n"+t)
		}
	}
	section("Who it is for", g.For)
	section("Persona", g.Persona)
	if s := g.Stack; s != nil {
		text := clean(s.Note)
		if len(s.Check) > 0 {
			text += "\n\nRun `" + strings.Join(s.Check, "` and `") + "` before you hand over; it must pass."
		}
		if len(s.Allow) > 0 {
			text += " You may also run `" + strings.Join(s.Allow, "`, `") + "`."
		}
		section("Stack and checks", text)
	}
	section("Leave alone", g.LeaveAlone)
	section("How to work", howToWork)
	return strings.Join(parts, "\n\n") + "\n"
}

// answersFrom reads the form; the stack is looked up in the catalog.
func answersFrom(r *http.Request, stacks []coder.Stack) guideAnswers {
	g := guideAnswers{
		Name:        strings.TrimSpace(r.PostFormValue("name")),
		Description: strings.Join(strings.Fields(r.PostFormValue("description")), " "),
		For:         r.PostFormValue("for"),
		Persona:     r.PostFormValue("persona"),
		LeaveAlone:  r.PostFormValue("leave_alone"),
	}
	if id := r.PostFormValue("stack"); id != "" {
		for i := range stacks {
			if stacks[i].ID == id {
				g.Stack = &stacks[i]
				break
			}
		}
	}
	return g
}

// projectGuideBox is the guide's text box, drawn empty on the page and
// filled by the answers.
type projectGuideBox struct{ Text string }

// handleProjectGuide answers the form's answers with the guide in its
// box, which the page swaps in as the operator types, until they edit
// the box themselves.
func (a *app) handleProjectGuide(w http.ResponseWriter, r *http.Request) {
	if a.coder == nil {
		writeFragmentError(w, codingOffNote)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, projectMaxBody)
	if err := r.ParseForm(); err != nil {
		writeFragmentError(w, "Bad form.")
		return
	}
	g := answersFrom(r, a.codingCatalog(r.Context()).Stacks)
	a.writeFragmentTemplate(w, "project-guide-box", projectGuideBox{Text: projectGuide(g)}, "np-result")
}

// projectStep is one step of the result, named for the page.
type projectStep struct{ Label, State, Note string }

var projectStepLabels = map[string]string{
	"reach": "Reach", "name": "Name", "create": "Repository", "files": "Files", "protect": "Protect main", "list": "Allowlist", "task": "First task",
}

// projectResultView is Create's answer: what was made and where, or
// where it stopped and how to go on.
type projectResultView struct {
	OK                  bool
	Message             string // the error's words, as a sentence
	Repo, RepoURL, Base string
	TaskSlug, TaskTitle string
	Steps               []projectStep
	Resume              bool // Create again with the same name goes on from the first step not done
	Taken               bool
	// Repos is the allowlist after the change, for the coding task form's
	// list, swapped out of band; nil leaves that list alone.
	Repos []string
}

func projectStepsOf(steps []coder.Step) []projectStep {
	out := make([]projectStep, 0, len(steps))
	for _, s := range steps {
		label := projectStepLabels[s.Name]
		if label == "" {
			label = s.Name
		}
		out = append(out, projectStep{Label: label, State: s.State, Note: s.Note})
	}
	return out
}

// projectResultOf turns the service's answer into the view. Only
// GitHub links are drawn, and only the task's slug the page can open.
func projectResultOf(res *coder.ProjectResult, err error, taskTitle string) projectResultView {
	var v projectResultView
	fill := func(r coder.ProjectResult) {
		v.Repo, v.Base, v.Steps = r.Repo, r.Base, projectStepsOf(r.Steps)
		if strings.HasPrefix(r.URL, prURLPrefix) {
			v.RepoURL = r.URL
		}
		if validProjectSlug.MatchString(r.Slug) {
			v.TaskSlug, v.TaskTitle = r.Slug, taskTitle
		}
	}
	var stopped *coder.ProjectStopped
	switch {
	case err == nil:
		v.OK = true
		fill(*res)
	case errors.As(err, &stopped):
		v.Message = sentence(stopped.Reason)
		v.Taken, v.Resume = stopped.Taken, !stopped.Taken
		fill(stopped.Result)
	default:
		v.Message = codingErrText(err)
	}
	return v
}

// handleCreateProject is Create. It checks the form for a quick
// message, sends it, and answers with the result, however far the
// service got; the coding task form's repository list follows.
func (a *app) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	if a.coder == nil {
		writeFragmentError(w, codingOffNote)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, projectMaxBody)
	if err := r.ParseForm(); err != nil {
		writeFragmentError(w, "Bad form.")
		return
	}
	cat := a.codingCatalog(r.Context())
	if !cat.On() {
		note := projectsNote(cat)
		if note == "" {
			note = "The coding service isn't answering (is the coding profile up?)."
		}
		writeFragmentError(w, note)
		return
	}
	g := answersFrom(r, cat.Stacks)
	guide := strings.TrimRight(strings.ReplaceAll(r.PostFormValue("claude_md"), "\r\n", "\n"), " \t\n")
	if guide == "" {
		guide = strings.TrimRight(projectGuide(g), "\n")
	}
	p := coder.Project{
		Name: g.Name, Description: g.Description, ClaudeMD: guide, Stack: r.PostFormValue("stack"),
		FirstTaskTitle: strings.Join(strings.Fields(r.PostFormValue("first_task_title")), " "),
		FirstTask:      strings.TrimSpace(r.PostFormValue("first_task")),
	}
	switch {
	case !validProjectName.MatchString(p.Name):
		writeFragmentError(w, "The name is 1 to 100 lower-case letters, digits and hyphens, starting with a letter or digit.")
		return
	case p.Description == "" || utf8.RuneCountInString(p.Description) > projectMaxDescription:
		writeFragmentError(w, fmt.Sprintf("Say what it is in one line, up to %d characters.", projectMaxDescription))
		return
	case g.Stack == nil:
		writeFragmentError(w, "Pick a stack from the list.")
		return
	case utf8.RuneCountInString(g.For) > projectMaxAnswer || utf8.RuneCountInString(g.Persona) > projectMaxAnswer || utf8.RuneCountInString(g.LeaveAlone) > projectMaxAnswer:
		writeFragmentError(w, fmt.Sprintf("Each answer is up to %d characters.", projectMaxAnswer))
		return
	case len(guide) > projectMaxGuide:
		writeFragmentError(w, "CLAUDE.md is up to 16 KB: shorten the answers or the text.")
		return
	case !utf8.ValidString(guide) || strings.ContainsRune(guide, 0):
		writeFragmentError(w, "CLAUDE.md must be plain text.")
		return
	case utf8.RuneCountInString(p.FirstTaskTitle) > 200:
		writeFragmentError(w, "The first task title is up to 200 characters.")
		return
	case p.FirstTask == "" && p.FirstTaskTitle != "":
		writeFragmentError(w, "The first task needs a brief, or leave both empty.")
		return
	case p.FirstTask != "" && (len(p.FirstTask) < codingMinPrompt || len(p.FirstTask) > codingMaxPrompt):
		writeFragmentError(w, fmt.Sprintf("The first task needs a brief of %d to %d characters, or leave it empty.", codingMinPrompt, codingMaxPrompt))
		return
	}
	taskTitle := p.FirstTaskTitle
	if taskTitle == "" {
		taskTitle = p.Name + ": first task"
	}
	hadRepos := len(cat.Repos) > 0

	ctx, cancel := context.WithTimeout(r.Context(), projectWait)
	defer cancel()
	res, err := a.coder.CreateProject(ctx, p)
	a.catalog.reset()
	v := projectResultOf(res, err, taskTitle)
	switch {
	case err == nil:
		log.Printf("coding: created project %s (first task %q)", res.Repo, res.Slug)
		w.Header().Set("HX-Trigger", "projects-changed")
	case v.Resume || v.Taken:
		log.Printf("coding: new project %s stopped (taken %v)", p.Name, v.Taken)
	default:
		log.Printf("coding: new project %s: %v", p.Name, err)
	}
	// The coding task form's list, out of band, when the page drew one.
	if hadRepos && (err == nil || v.Resume) {
		if after := a.codingCatalog(r.Context()); after.Live {
			v.Repos = after.Repos
		}
	}
	a.writeFragmentTemplate(w, "project-result", v, "np-result")
}
