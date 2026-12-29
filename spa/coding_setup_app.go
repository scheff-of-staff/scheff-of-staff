package main

// Making the maker App on the coding setup page (docs/coding-agent.md,
// "Making the maker App here"; scheff-coder 0.9.0), by GitHub's App
// manifest flow:
//
//   - Create the maker App…: the service builds the maker's manifest
//     for the dashboard's return address. The page checks it is the
//     maker's and draws a form that posts what it checked to GitHub's
//     new-App page on the owner new projects go to, with a state that a
//     cookie only this site gets back holds too.
//   - On GitHub's page the operator says Create. GitHub sends the browser
//     back to /coding/setup/maker-app/created with a code and the state.
//   - The page gives the code to the service only when the state is the
//     one this browser holds, and only once. The service trades it with
//     GitHub for the App and its key and uses both at once: the key goes
//     from GitHub to the service, never through the dashboard.
//   - The App is installed on GitHub; Check on GitHub then has the
//     service find the installation, and the cards are drawn again.
//
// The code and the state never reach a page or a log. The return
// address is built from SCHEFF_DASHBOARD_URL, never from a request.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
	"github.com/scheff-of-staff/scheff-of-staff/spa/signin"
)

const (
	// appStateCookie holds a start's state: the __Host- prefix keeps it
	// to this host, over https, for the whole site.
	appStateCookie = "__Host-maker-app-state"
	// appStateAge: a start is good for a quarter of an hour.
	appStateAge = 15 * 60
	// appReturnPath is where GitHub sends the browser back.
	appReturnPath = "/coding/setup/maker-app/created"
	// maxManifest bounds the manifest the page reads: it is under 1 KB.
	maxManifest = 8 << 10
)

var (
	// appCodeRe is a manifest code as the service takes it.
	appCodeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)
	// githubLoginRe is an organisation's login as GitHub makes them.
	githubLoginRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	// makerPermissions is what the maker App asks for, and all it may.
	makerPermissions = map[string]string{"administration": "write", "contents": "write", "metadata": "read"}
)

const (
	appSignInOff = "Making the maker App here needs the dashboard's sign-in, and it is off (SCHEFF_SIGN_IN=off): anyone who reached the page could do it."
	appLoginOff  = "Making the maker App here needs a sign-in login of plain ASCII characters, without spaces; this one has others."
	appNoAddress = "Making the maker App here needs SCHEFF_DASHBOARD_URL, the dashboard's own https address, for GitHub to send you back to; the deploy sets it."
	appNoRoutes  = "The coding service can't make the maker App yet; it needs scheff-coder 0.9.0 or later."
	appNotUsed   = "The dashboard didn't use GitHub's code."
	appNotTaken  = "The coding service didn't take the App."
	appNoStart   = "GitHub sent you back here, but not from a start on this browser in the last 15 minutes, so its code wasn't used."
	appNoCode    = "GitHub's return didn't carry a code the coding service could use, so nothing was made here."
)

// dashboardBase is SCHEFF_DASHBOARD_URL as the return address is built
// on: plain https, a host, and nothing after it.
func dashboardBase(s string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || u.User != nil || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("SCHEFF_DASHBOARD_URL must be the dashboard's https address, with nothing after the host")
	}
	return "https://" + strings.ToLower(u.Host), nil
}

// canMakeApp says whether the page offers Create the maker App…, or why
// not; nothing at all for a service older than 0.9.0.
func (a *app) canMakeApp(m *coder.MakerStatus, login string, signedIn bool) (bool, string) {
	switch {
	case m.AppWrites == "":
		return false, ""
	case m.AppWrites != "on":
		return false, "Making the maker App here is off: " + fullStop(strings.TrimPrefix(m.AppWrites, "off: "))
	case !signedIn:
		return false, appSignInOff
	case !coder.ValidOperator(login):
		return false, appLoginOff
	case a.dashboardURL == "":
		return false, appNoAddress
	}
	return true, ""
}

// makerManifest is the maker's manifest as GitHub's form takes it. The
// page reads the service's into it, refusing anything it doesn't know,
// and sends GitHub what it read: what was checked is all that goes.
type makerManifest struct {
	Name           string `json:"name"`
	URL            string `json:"url"`
	Description    string `json:"description"`
	Public         bool   `json:"public"`
	HookAttributes struct {
		URL    string `json:"url"`
		Active bool   `json:"active"`
	} `json:"hook_attributes"`
	RedirectURL        string            `json:"redirect_url"`
	DefaultPermissions map[string]string `json:"default_permissions"`
	DefaultEvents      []string          `json:"default_events"`
}

// appStartView is the step before GitHub's page: what GitHub will be
// asked to make, and the form that goes there.
type appStartView struct {
	Name, Owner, Permissions, Return string
	Manifest                         string // the JSON the form posts
	Action                           string // GitHub's new-App page, with the state
}

// checkMakerManifest says whether the service's manifest is the maker's:
// for an organisation, back to this dashboard, private, without a hook,
// events or anything this page doesn't know, with the maker's three
// permissions and nothing more.
func checkMakerManifest(m *coder.MakerAppManifest, ret string) (appStartView, error) {
	if !githubLoginRe.MatchString(m.Owner) {
		return appStartView{}, errors.New("it names no organisation GitHub knows")
	}
	if len(m.Manifest) > maxManifest {
		return appStartView{}, errors.New("it is longer than a manifest")
	}
	dec := json.NewDecoder(strings.NewReader(m.Manifest))
	dec.DisallowUnknownFields()
	var mf makerManifest
	if err := dec.Decode(&mf); err != nil {
		return appStartView{}, errors.New("it isn't JSON, or asks GitHub for something this page doesn't check")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return appStartView{}, errors.New("it has something after the manifest")
	}
	switch {
	case mf.Name == "":
		return appStartView{}, errors.New("it names no App")
	case mf.RedirectURL != ret:
		return appStartView{}, errors.New("it sends GitHub's code to another address than this dashboard's")
	case mf.Public:
		return appStartView{}, errors.New("it makes a public App, which any account could install")
	case mf.HookAttributes.Active:
		return appStartView{}, errors.New("it turns a webhook on")
	case len(mf.DefaultEvents) > 0:
		return appStartView{}, errors.New("it asks for events")
	case !maps.Equal(mf.DefaultPermissions, makerPermissions):
		return appStartView{}, errors.New("it asks for other permissions than the maker's three")
	}
	mf.DefaultEvents = []string{}
	b, err := json.Marshal(mf)
	if err != nil {
		return appStartView{}, err
	}
	return appStartView{Name: mf.Name, Owner: m.Owner, Permissions: permissionsLine(mf.DefaultPermissions), Return: ret, Manifest: string(b)}, nil
}

// newAppState is a start's state: 32 random bytes.
func newAppState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// stateCookieFor is the state cookie holding value; an empty value with
// a negative age deletes it.
func stateCookieFor(value string, age int) *http.Cookie {
	return &http.Cookie{Name: appStateCookie, Value: value, Path: "/", MaxAge: age, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
}

// appErrText is a refusal of the App's routes as the page says it: the
// service's words as a sentence, ending with a full stop.
func appErrText(err error) string {
	var refused *coder.KeyRefused
	switch {
	case errors.Is(err, coder.ErrNoAppRoutes):
		return appNoRoutes
	case errors.As(err, &refused):
		return fullStop(sentence(refused.Reason))
	}
	return keyErrText(err)
}

// handleMakerAppStart is POST /api/coding/maker-app/start: the maker's
// manifest from the service, checked, in a form for GitHub's page.
func (a *app) handleMakerAppStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.coder == nil {
		writeFragmentError(w, codingOffNote)
		return
	}
	by, ok := signedInAs(w, r, appSignInOff, appLoginOff)
	if !ok {
		return
	}
	if a.dashboardURL == "" {
		writeFragmentError(w, appNoAddress)
		return
	}
	ret := a.dashboardURL + appReturnPath
	ctx, cancel := context.WithTimeout(r.Context(), keyWait)
	defer cancel()
	m, err := a.coder.MakerAppManifest(ctx, by, ret)
	if err != nil {
		log.Printf("coding: maker app: no manifest (%s)", keyRefusalLog(err))
		writeFragmentError(w, appErrText(err))
		return
	}
	v, err := checkMakerManifest(m, ret)
	if err != nil {
		log.Printf("coding: maker app: the manifest isn't the maker's (%v)", err)
		writeFragmentError(w, "The coding service's manifest isn't the maker's: "+err.Error()+". Nothing went to GitHub.")
		return
	}
	state, err := newAppState()
	if err != nil {
		log.Printf("coding: maker app: no state: %v", err)
		writeFragmentError(w, "The dashboard couldn't make a state for GitHub's return; try again.")
		return
	}
	v.Action = githubPrefix + "organizations/" + m.Owner + "/settings/apps/new?state=" + state
	http.SetCookie(w, stateCookieFor(state, appStateAge))
	log.Printf("coding: maker app: on its way to GitHub")
	a.writeFragmentTemplate(w, "maker-app-start", v, "setup-result")
}

// handleMakerAppCreated is GET /coding/setup/maker-app/created, where
// GitHub sends the browser back with the code. A code the page uses goes
// to the service, and the browser to the setup page, so the code leaves
// the address bar; one it doesn't use is never sent anywhere.
func (a *app) handleMakerAppCreated(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// One try a start: whatever happens next, the state is spent.
	http.SetCookie(w, stateCookieFor("", -1))
	if a.coder == nil {
		a.writeSetupPageStatus(w, setupView{Off: codingOffNote}, http.StatusBadRequest)
		return
	}
	held, _ := r.Cookie(appStateCookie)
	q := r.URL.Query()
	state, code := q.Get("state"), q.Get("code")
	login, signedIn := signin.Operator(r)
	switch {
	case !signedIn:
		a.appNotUsed(w, r, appSignInOff, "the sign-in is off")
		return
	case !coder.ValidOperator(login):
		a.appNotUsed(w, r, appLoginOff, "a login that can't travel")
		return
	case held == nil || held.Value == "" || state == "" || subtle.ConstantTimeCompare([]byte(held.Value), []byte(state)) != 1:
		a.appNotUsed(w, r, appNoStart, "a return without its start")
		return
	case !appCodeRe.MatchString(code):
		a.appNotUsed(w, r, appNoCode, "a return without a code")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), keyWait)
	defer cancel()
	made, err := a.coder.CreateMakerApp(ctx, login, code)
	if err != nil {
		log.Printf("coding: maker app: not taken (%s)", keyRefusalLog(err))
		a.appNotTaken(w, r, err)
		return
	}
	slug := ""
	if made.App != nil {
		slug = made.App.Slug
	}
	log.Printf("coding: maker app: made %s", slug)
	http.Redirect(w, r, "/coding/setup?made=app#cs-maker", http.StatusSeeOther)
}

// appResult is what came of GitHub's return, when it went wrong: drawn
// above the cards.
type appResult struct {
	Headline, Message string
	Stray             *strayView // an App GitHub made that the service won't use
	AppsURL           string     // the organisation's GitHub Apps, to delete one made all the same
	AppsLabel         string
}

type strayView struct{ Slug, SettingsURL string }

// appNotUsed answers a return the page didn't give the service.
func (a *app) appNotUsed(w http.ResponseWriter, r *http.Request, msg, why string) {
	log.Printf("coding: maker app: %s; the code wasn't used", why)
	a.writeAppResult(w, r, &appResult{Headline: appNotUsed, Message: msg}, http.StatusBadRequest)
}

// appNotTaken answers a code the service didn't take, in its words, with
// the App GitHub made when it names one.
func (a *app) appNotTaken(w http.ResponseWriter, r *http.Request, err error) {
	res := &appResult{Headline: appNotTaken, Message: appErrText(err)}
	status := http.StatusBadGateway
	var refused *coder.KeyRefused
	if errors.As(err, &refused) {
		if refused.Status >= 400 && refused.Status <= 599 {
			status = refused.Status
		}
		if s := refused.Stray; s != nil && s.Slug != "" {
			res.Stray = &strayView{Slug: s.Slug, SettingsURL: githubLink(s.SettingsURL)}
		}
	}
	a.writeAppResult(w, r, res, status)
}

// writeAppResult draws the setup page with res above the cards.
func (a *app) writeAppResult(w http.ResponseWriter, r *http.Request, res *appResult, status int) {
	v := a.setupPage(r)
	if v.Maker != nil && res.Stray == nil && githubLoginRe.MatchString(v.Maker.Owner) {
		res.AppsURL = githubPrefix + "organizations/" + v.Maker.Owner + "/settings/apps"
		res.AppsLabel = v.Maker.Owner + "'s GitHub Apps ↗"
	}
	v.AppResult = res
	a.writeSetupPageStatus(w, v, status)
}

// makerDone is what just happened to the maker App: drawn at the top of
// its card.
type makerDone struct {
	Class, Headline, Message string
	Notes                    []string
}

// madeDone is the maker card's word on coming back from GitHub with an
// App the service took.
func madeDone(m *setupMaker) *makerDone {
	d := &makerDone{Class: "ok", Headline: "GitHub made the maker App, and the coding service keeps its key."}
	switch {
	case m.On:
		d.Message = "It is installed on " + m.Owner + ", and new projects are on."
	case m.Installed:
		d.Message = "It is installed on " + m.Owner + "; the line below says what new projects still wait for."
	default:
		d.Message = "Next, install it on " + m.Owner + ", on All repositories: new projects wait for that."
	}
	return d
}

// madeName is an App made here, by its slug.
func madeName(m *coder.MakerStatus) string {
	if m.AppSlug != "" {
		return m.AppSlug
	}
	return "App " + m.AppID
}

// backFrom is the key card's way back from an App made here: to the
// deploy's App, or, without one, no App at all.
func backFrom(m *coder.MakerStatus) *keyBack {
	here := "the App made here (" + madeName(m) + ")"
	if m.DeployAppID == "" {
		return &keyBack{Title: "Stop using the App made here", Button: "Stop using the App made here…",
			Note: "The service sets " + here + " and its key aside; the deploy has no App of its own, so new projects are off until a maker App is made again. " +
				"The App stays on GitHub until you delete it there."}
	}
	return &keyBack{Title: "Go back to the deploy's App", Button: "Go back to the deploy's App…",
		Note: "The service stops using " + here + " and its key, and uses the deploy's App " + m.DeployAppID + " and its key again. " +
			"GitHub is asked about the deploy's key first. The App made here stays on GitHub until you delete it there."}
}

// appBackView is the step before going back from an App made here:
// GitHub's word on the deploy's App and key, when the deploy has one.
func appBackView(m *coder.MakerStatus, deploy *coder.MakerHeld, why string) keyBackView {
	here := "the App made here (" + madeName(m) + ")"
	v := keyBackView{Class: "warn", Button: "Go back anyway", Confirm: m.Fingerprint}
	switch {
	case m.DeployAppID == "":
		v.Headline, v.Button = "The deploy has no maker App of its own.", "Stop using the App made here"
		v.Message = "Going back sets " + here + " and its key aside: new projects are off until a maker App is made again. The App stays on GitHub until you delete it there."
	case m.DeployFingerprint == "":
		v.Headline = "The deploy's App has no key."
		v.Message = "Going back stops using " + here + " for the deploy's App " + m.DeployAppID +
			", which has no key: new projects wait until one is pasted here or set in the secrets store."
	case deploy != nil && deploy.Accepted:
		v.Class, v.Button = "ok", "Go back to the deploy's App"
		v.Headline = "GitHub still takes the deploy's App and key."
		v.Message = "Going back stops using " + here + " and its key, and uses the deploy's App " + m.DeployAppID +
			" and its key (" + m.DeployFingerprint + ") again, at once. The App made here stays on GitHub until you delete it there."
	case deploy != nil && deploy.Err == "":
		v.Headline = "GitHub refuses the deploy's key."
		v.Message = "Going back from " + here + " would leave new projects with the deploy's App " + m.DeployAppID +
			" and a key GitHub turns down (" + m.DeployFingerprint + "): they stop until it is replaced."
	default:
		if deploy != nil {
			why = "The service couldn't check it: " + fullStop(deploy.Err)
		}
		v.Headline = "GitHub couldn't be asked about the deploy's key."
		v.Message = strings.TrimSpace(why + " Going back from " + here + " uses the deploy's App " + m.DeployAppID +
			" and its key (" + m.DeployFingerprint + ") all the same.")
	}
	return v
}

// appBackDone is what going back from an App made here did.
func appBackDone(before *coder.MakerStatus, res *coder.MakerKeyResult) keyDone {
	name := madeName(before)
	done := keyDone{Headline: "Back on the deploy's App.",
		Message: "The App made here (" + name + ") stays on GitHub until you delete it on its settings page."}
	if res.InUse == "" {
		done.Headline = "The App made here is set aside, and no maker App is in use: new projects are off until one is made again."
	}
	if link := githubLink(before.SettingsURL); link != "" {
		done.Link, done.LinkText = link, name+" on GitHub ↗"
	}
	return done
}

// handleMakerAppCheck is POST /api/coding/maker-app/check: Check on
// GitHub for an App made here that waits for its installation. Once
// GitHub knows it the service has recorded it, and the cards are drawn
// again from the service's new state; until then the answer lands under
// the button.
func (a *app) handleMakerAppCheck(w http.ResponseWriter, r *http.Request) {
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
		log.Printf("coding: maker app: not installed yet (app known %v)", failed.App != nil)
		a.writeFragmentTemplate(w, "maker-check", makerCheckFailedView(failed), "setup-result")
		return
	case err != nil:
		writeFragmentError(w, codingErrText(err))
		return
	}
	log.Printf("coding: maker app: installed, %d notes", len(res.Notes))
	done := makerDone{Class: "ok", Headline: "Installed: GitHub agrees, and new projects are on."}
	if n := len(res.Notes); !res.OK || n > 0 {
		things := "one thing"
		if n != 1 {
			things = fmt.Sprintf("%d things", n)
		}
		done = makerDone{Class: "warn", Headline: "Installed, with " + things + " to look at.", Notes: res.Notes}
	}
	a.writeMakerDone(w, r, done)
}

// writeMakerDone answers a check that found the installation: the setup
// page drawn again from the service's new state, swapped in for the
// cards, with what happened at the top of the maker card, in view.
func (a *app) writeMakerDone(w http.ResponseWriter, r *http.Request, done makerDone) {
	v := a.setupPage(r)
	if v.Maker == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<div class="form-result ok">` + templateEscape(done.Headline+" Reload to see the new state.") + `</div>`))
		return
	}
	v.Maker.Done = &done
	w.Header().Set("HX-Retarget", "#cs-cards")
	w.Header().Set("HX-Reselect", "#cs-cards")
	w.Header().Set("HX-Reswap", "outerHTML show:#maker-app-done:top")
	a.writeSetupPage(w, v)
}
