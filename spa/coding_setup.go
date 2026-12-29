package main

// The coding setup page (/coding/setup; docs/coding-agent.md, "New
// project"): what the coding service is set to, read with the
// dashboard's token, and the maker App's status: its ids, the owner new
// projects go to, whether its key is set, never the key. Check on GitHub
// has the service sign in as the App and asks GitHub who it is and where
// it is installed; the answer names what is off and links the App's
// settings page, where keys are made and revoked. With scheff-coder
// 0.8.0 the signed-in operator can also replace the key here, or go
// back to the deploy's (coding_setup_key.go); with sign-in off the page
// only reads and asks.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
	"github.com/scheff-of-staff/scheff-of-staff/spa/signin"
)

const (
	setupTimeout   = 6 * time.Second
	makerCheckWait = 35 * time.Second // the service bounds its two GitHub calls at 20 s
	githubPrefix   = "https://github.com/"
)

// setupView is the page: the service and the maker, or what stands in
// their place.
type setupView struct {
	Off        string // no coding service on this dashboard
	Service    *setupService
	ServiceErr string
	Maker      *setupMaker
	MakerErr   string
	Older      bool       // a service older than 0.5.0: no maker status
	Key        *setupKey  // a service that takes keys (0.8.0); nil before
	AppResult  *appResult // GitHub's return, when it went wrong (coding_setup_app.go)
}

// setupService is the service's healthz as the page draws it.
type setupService struct {
	Version  string
	Runs     string // "none running · 0 queued · up to 1 at once"
	Model    string
	Repos    int
	Sandbox  string
	Projects setupState
	Checks   setupState
}

// setupState is a feature as healthz reports it: on, off with a reason,
// or not reported (an older service).
type setupState struct {
	On, Known bool
	Reason    string
}

func stateOf(s string) setupState {
	switch {
	case s == "on":
		return setupState{On: true, Known: true}
	case strings.HasPrefix(s, "off: "):
		return setupState{Known: true, Reason: strings.TrimPrefix(s, "off: ")}
	case s != "":
		return setupState{Known: true, Reason: s}
	}
	return setupState{}
}

func runsLine(h *coder.Health) string {
	var b strings.Builder
	switch n := len(h.Running); n {
	case 0:
		b.WriteString("none running")
	case 1:
		b.WriteString(h.Running[0] + " running")
	default:
		fmt.Fprintf(&b, "%d running (%s)", n, strings.Join(h.Running, ", "))
	}
	fmt.Fprintf(&b, " · %d queued", h.Pending)
	if h.MaxRuns > 0 {
		fmt.Fprintf(&b, " · up to %d at once", h.MaxRuns)
	}
	return b.String()
}

// setupMaker is GET /maker as the page draws it.
type setupMaker struct {
	On                           bool
	Off                          string
	AppID, InstallationID, Owner string
	KeySet                       bool
	KeySource                    string // dashboard | deploy | "" (0.8.0)
	Created                      int

	// From 0.9.0: where the App in use came from, and for one made here
	// (only) its slug, its pages on GitHub (kept only when they are
	// GitHub's) and who made it, when. The install page goes once the
	// service has found the installation.
	AppSource   string // dashboard | deploy | ""
	Installed   bool
	Slug        string
	SettingsURL string
	InstallURL  string
	Made        string // "Here, <when>, by <login>."
	// Make offers Create the maker App…; MakeOff says why it isn't, for
	// a service that can make one (coding_setup_app.go).
	Make    bool
	MakeOff string
	Done    *makerDone // what just happened to the App
}

// MadeHere says the App in use was made on this page.
func (m *setupMaker) MadeHere() bool { return m.AppSource == "dashboard" }

// Replaces names the App a new one would replace: an App made here by
// its slug, which only such an App has.
func (m *setupMaker) Replaces() string {
	if m.Slug != "" {
		return m.Slug
	}
	return "App " + m.AppID
}

// madeLine is who made the App here, and when.
func madeLine(m *coder.MakerStatus) string {
	s := "Here"
	if when := whenLabel(m.AppCreatedAt); when != "" {
		s += ", " + when
	}
	if m.AppCreatedBy != "" {
		s += ", by " + m.AppCreatedBy
	}
	return s + "."
}

func setupViewOf(h *coder.Health, herr error, m *coder.MakerStatus, merr error) setupView {
	var v setupView
	if herr != nil {
		v.ServiceErr = codingErrText(herr)
	} else {
		v.Service = &setupService{Version: h.Version, Runs: runsLine(h), Model: h.Model, Repos: h.Repos, Sandbox: h.Sandbox,
			Projects: stateOf(h.Projects), Checks: stateOf(h.Checks)}
	}
	switch {
	case errors.Is(merr, coder.ErrNoMaker):
		v.Older = true
	case merr != nil:
		// One line when the service didn't answer at all.
		if msg := codingErrText(merr); msg != v.ServiceErr {
			v.MakerErr = msg
		}
	default:
		v.Maker = &setupMaker{On: m.On, Off: sentence(m.Off), AppID: m.AppID, InstallationID: m.InstallationID, Owner: m.Owner,
			KeySet: m.Key == "set", KeySource: m.KeySource, Created: m.Created,
			AppSource: m.AppSource, Installed: m.Installed}
		if m.AppSource == "dashboard" {
			v.Maker.Slug, v.Maker.Made = m.AppSlug, madeLine(m)
			v.Maker.SettingsURL, v.Maker.InstallURL = githubLink(m.SettingsURL), githubLink(m.InstallURL)
		}
	}
	return v
}

// handleCodingSetup is GET /coding/setup. Coming back from GitHub with a
// new App (?made=app), the maker card says so, and what comes next.
func (a *app) handleCodingSetup(w http.ResponseWriter, r *http.Request) {
	v := a.setupPage(r)
	if r.URL.Query().Get("made") == "app" && v.Maker != nil && v.Maker.MadeHere() {
		v.Maker.Done = madeDone(v.Maker)
	}
	a.writeSetupPage(w, v)
}

// setupPage reads the service for the page: the two readings run at
// once and the page says what each came back with. The key card goes by
// who the sign-in let in.
func (a *app) setupPage(r *http.Request) setupView {
	if a.coder == nil {
		return setupView{Off: codingOffNote}
	}
	ctx, cancel := context.WithTimeout(r.Context(), setupTimeout)
	defer cancel()
	var (
		wg   sync.WaitGroup
		h    *coder.Health
		m    *coder.MakerStatus
		herr error
		merr error
	)
	wg.Add(2)
	go func() { defer wg.Done(); h, herr = a.coder.Health(ctx) }()
	go func() { defer wg.Done(); m, merr = a.coder.Maker(ctx) }()
	wg.Wait()
	v := setupViewOf(h, herr, m, merr)
	if v.Maker != nil {
		login, signedIn := signin.Operator(r)
		v.Key = setupKeyOf(m, login, signedIn)
		v.Maker.Make, v.Maker.MakeOff = a.canMakeApp(m, login, signedIn)
	}
	return v
}

func (a *app) writeSetupPage(w http.ResponseWriter, v setupView) {
	a.writeSetupPageStatus(w, v, http.StatusOK)
}

// writeSetupPageStatus draws the page with status: the setup page may
// post one form to GitHub, and no other page may (setupCSP).
func (a *app) writeSetupPageStatus(w http.ResponseWriter, v setupView, status int) {
	w.Header().Set("Content-Security-Policy", setupCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := a.templates.ExecuteTemplate(w, "coding_setup.html", v); err != nil {
		log.Printf("execute coding_setup.html: %v", err)
	}
}

// makerCheckView is Check on GitHub's answer.
type makerCheckView struct {
	Class    string // ok | warn | bad
	Headline string
	Message  string // a failure's reason, as a sentence
	App      *makerAppView
	Inst     *makerInstView
	Notes    []string
	Held     []string // GitHub's word on the other keys the service holds
	Checked  string
	// Install is an App made here that isn't installed yet: GitHub's
	// install page, and the owner it is to be installed on.
	Install, InstallOn string
}

type makerAppView struct{ Name, Slug, Owner, URL, SettingsURL, Permissions string }

type makerInstView struct{ Account, Selection, Permissions string }

// permissionsLine writes GitHub's permission map in one line, sorted.
func permissionsLine(p map[string]string) string {
	names := make([]string, 0, len(p))
	for n := range p {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, n := range names {
		parts = append(parts, n+": "+p[n])
	}
	return strings.Join(parts, " · ")
}

// githubLink keeps a link only when it points at GitHub: the service's
// answer is trusted for its words, not for where a link may lead.
func githubLink(u string) string {
	if strings.HasPrefix(u, githubPrefix) {
		return u
	}
	return ""
}

func makerAppViewOf(app *coder.MakerApp) *makerAppView {
	if app == nil {
		return nil
	}
	return &makerAppView{Name: app.Name, Slug: app.Slug, Owner: app.Owner, URL: githubLink(app.URL), SettingsURL: githubLink(app.SettingsURL),
		Permissions: permissionsLine(app.Permissions)}
}

func makerCheckViewOf(res *coder.MakerCheck) makerCheckView {
	v := makerCheckView{Class: "ok", Headline: "GitHub agrees: the key works and the App is installed where new projects go.",
		App: makerAppViewOf(res.App), Notes: res.Notes, Held: heldWords(res.Held), Checked: whenLabel(res.CheckedAt)}
	if i := res.Installation; i != nil {
		sel := "all of its repositories"
		if i.RepositorySelection != "all" {
			sel = "selected repositories only"
		}
		v.Inst = &makerInstView{Account: i.Account, Selection: sel, Permissions: permissionsLine(i.Permissions)}
	}
	if n := len(res.Notes); !res.OK || n > 0 {
		v.Class = "warn"
		things := "one thing"
		if n != 1 {
			things = fmt.Sprintf("%d things", n)
		}
		v.Headline = "The key works; " + things + " to look at."
	}
	return v
}

func makerCheckFailedView(f *coder.MakerCheckFailed) makerCheckView {
	v := makerCheckView{Class: "bad", Headline: "GitHub didn't accept the key.", Message: sentence(f.Reason), App: makerAppViewOf(f.App),
		Held: heldWords(f.Held)}
	if f.App != nil {
		v.Headline = "GitHub knows the App, but not the installation."
	}
	if v.Install = githubLink(f.InstallURL); v.Install != "" {
		v.InstallOn = "GitHub"
		if f.App != nil && f.App.Owner != "" {
			v.InstallOn = f.App.Owner
		}
	}
	return v
}

// handleMakerCheck is POST /api/coding/maker-check: the service asks
// GitHub and the answer lands under the button.
func (a *app) handleMakerCheck(w http.ResponseWriter, r *http.Request) {
	if a.coder == nil {
		writeFragmentError(w, codingOffNote)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), makerCheckWait)
	defer cancel()
	res, err := a.coder.CheckMaker(ctx)
	var failed *coder.MakerCheckFailed
	switch {
	case errors.Is(err, coder.ErrNoMaker):
		writeFragmentError(w, "The coding service has no maker status yet; it needs scheff-coder 0.5.0 or later.")
		return
	case errors.As(err, &failed):
		log.Printf("coding: maker check: GitHub refused (app known %v)", failed.App != nil)
		a.writeFragmentTemplate(w, "maker-check", makerCheckFailedView(failed), "setup-result")
		return
	case err != nil:
		writeFragmentError(w, codingErrText(err))
		return
	}
	log.Printf("coding: maker check: ok %v, %d notes", res.OK, len(res.Notes))
	a.writeFragmentTemplate(w, "maker-check", makerCheckViewOf(res), "setup-result")
}
