package main

// The maker key on the coding setup page (docs/coding-agent.md, "The
// maker key"; scheff-coder 0.8.0). Only the operator the sign-in let in
// changes it, and only with a service that keeps keys:
//
//   - Check this key: the pasted text goes to the service, which signs
//     a request to GitHub with it and says which App GitHub took it for,
//     and its fingerprint. Nothing changes.
//   - Use this key: the text again, with the fingerprint the check
//     showed. The service proves it once more, seals it on its own data
//     folder and uses it at once; the cards are drawn again from the
//     service's new state.
//   - Go back to the deploy's key: GitHub's word on that key first, then
//     the service deletes the pasted one.
//
// The dashboard never reads, keeps or logs the pasted text: it goes to
// the service and nowhere else, and no answer carries it back. The
// service audits each change with the login sent here, and refuses any
// token but the dashboard's.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
	"github.com/scheff-of-staff/scheff-of-staff/spa/signin"
)

const (
	// maxKeyForm bounds a key request's body: a key file is under 4 KB.
	maxKeyForm = 16 << 10
	// maxKeyText is the most pasted text sent on, inside the service's
	// own 16 KiB limit with JSON's escapes.
	maxKeyText = 12 << 10
	// keyWait: the service bounds its GitHub call at 20 s.
	keyWait = makerCheckWait
)

const (
	keySignInOff = "Changing the key needs the dashboard's sign-in, and it is off here (SCHEFF_SIGN_IN=off): anyone who reached the page could do it. " +
		"Set the key in the server's secrets store instead: make secrets-set NAME=CODER_MAKER_APP_KEY."
	keyTooMuch    = "That's more than a key file holds: paste the .pem file's text alone (at most 12 KB)."
	keyNoStep     = "That isn't a step this page takes."
	keyNoRoutes   = "The coding service takes no keys yet; it needs scheff-coder 0.8.0 or later."
	keyPasteFirst = "Paste the key file's text first."
)

// setupKey is the key card for a service that keeps keys.
type setupKey struct {
	Writes      bool   // the form is offered
	WritesOff   string // why it isn't, as a sentence
	Source      string // dashboard | deploy | ""
	InUse       string // the key in use, in words
	Fingerprint string
	Deploy      string // the deploy's key, while a pasted one is in use
	Previous    string // a pasted key it replaced, kept until GitHub refuses it
	Problem     string // why a stored key was set aside, as a sentence
	History     []keyLine
	Done        *keyDone // what a change just did
	// From 0.9.0: the App can be made on the setup page (Apps), and the
	// App in use may be one made there, whose key came from GitHub with
	// it. Going back from it (Back) is to the deploy's App, if there is
	// one; nil for a key pasted for the deploy's App.
	Apps bool
	Back *keyBack
}

// keyBack is going back from an App made here, in words.
type keyBack struct{ Title, Note, Button string }

// keyLine is one change in the key's history: words, with fingerprints
// set apart.
type keyLine struct {
	When  string
	Parts []keyPart
	By    string
}

type keyPart struct {
	Text string
	Mono bool
}

// keyDone is what Use this key or Go back just did; Link is a page on
// GitHub that comes next, as LinkText.
type keyDone struct{ Headline, Message, Link, LinkText string }

// setupKeyOf is the key card from GET /maker, for whoever the sign-in
// let in; nil for a service older than 0.8.0, which keeps no keys.
func setupKeyOf(m *coder.MakerStatus, login string, signedIn bool) *setupKey {
	if m == nil || m.KeyWrites == "" {
		return nil
	}
	k := &setupKey{Source: m.KeySource, Fingerprint: m.Fingerprint, Previous: m.PreviousFingerprint, Problem: sentence(m.KeyProblem),
		History: keyHistory(m.History), Apps: m.AppWrites != ""}
	noApp := k.Apps && m.AppID == ""
	if m.AppSource == "dashboard" {
		k.Back = backFrom(m)
	}
	switch m.KeySource {
	case "dashboard":
		k.InUse = "Pasted here"
		if m.AppSource == "dashboard" && keyFromGitHub(m) {
			k.InUse = "From GitHub, when the App was made here"
		}
		if when := whenLabel(m.KeySetAt); when != "" {
			k.InUse += ", " + when
		}
		if m.KeySetBy != "" {
			k.InUse += ", by " + m.KeySetBy
		}
		k.InUse += "."
		k.Deploy = m.DeployFingerprint
	case "deploy":
		k.InUse = "The deploy's, from the server's secrets store."
	default:
		k.InUse = "None: new projects wait for a key, pasted here or set in the secrets store."
		if noApp {
			k.InUse = "None: there's no maker App yet."
		}
	}
	switch {
	case m.KeyWrites != "on":
		k.WritesOff = "Pasting a key here is off: " + fullStop(strings.TrimPrefix(m.KeyWrites, "off: "))
	case noApp:
		k.WritesOff = "There's no maker App yet to set a key for: make it above, and its key comes with it."
	case !signedIn:
		k.WritesOff = "Pasting a key here needs the dashboard's sign-in, and it is off (SCHEFF_SIGN_IN=off): anyone who reached the page could change the key."
	case !coder.ValidOperator(login):
		k.WritesOff = "Pasting a key here needs a sign-in login of plain ASCII characters, without spaces; this one has others."
	default:
		k.Writes = true
	}
	return k
}

// keyFromGitHub says whether the key in use is the one GitHub made with
// the App made here, as the changes record it: the newest change with
// its fingerprint made the App, rather than pasting the key.
func keyFromGitHub(m *coder.MakerStatus) bool {
	for _, e := range m.History {
		if e.Fingerprint != m.Fingerprint {
			continue
		}
		switch e.Action {
		case "app-created":
			return true
		case "replace":
			return false
		}
	}
	// The changes kept may not reach back that far: the App and its key
	// were set at once.
	return m.KeySetAt != "" && m.KeySetAt == m.AppCreatedAt
}

// fullStop ends s with a full stop unless it ends a sentence already.
func fullStop(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "!") {
		return s
	}
	return s + "."
}

// shortPrint is a fingerprint cut to tell keys apart in the history; the
// card shows them whole, as GitHub does.
func shortPrint(fp string) string {
	if strings.HasPrefix(fp, "SHA256:") && len(fp) > 15 {
		return fp[:15] + "…"
	}
	return fp
}

func keyHistory(entries []coder.MakerKeyEntry) []keyLine {
	lines := make([]keyLine, 0, len(entries))
	for _, e := range entries {
		t := func(s string) keyPart { return keyPart{Text: s} }
		fp := func(s string) keyPart { return keyPart{Text: shortPrint(s), Mono: true} }
		app := keyPart{Text: e.Slug, Mono: true}
		if e.Slug == "" {
			app.Text = e.App
		}
		var parts []keyPart
		switch e.Action {
		case "app-created":
			parts = []keyPart{t("Made the maker App "), app, t(" with the key "), fp(e.Fingerprint)}
			if e.Reason != "" {
				parts = append(parts, t("; "+e.Reason))
			}
		case "installed":
			parts = []keyPart{t("Found the App "), app, t(" installed")}
			if e.Reason != "" {
				parts[2] = t(" " + e.Reason)
			}
		case "app-refused":
			parts = []keyPart{t("Refused: " + fullStop(e.Reason))}
		case "remove":
			switch {
			case e.Slug != "" && e.Fingerprint != "":
				parts = []keyPart{t("Stopped using the App "), app, t(" made here; back to the deploy's App and its key "), fp(e.Fingerprint)}
			case e.Slug != "":
				parts = []keyPart{t("Stopped using the App "), app, t(" made here; no maker App is in use")}
			case e.Fingerprint == "":
				parts = []keyPart{t("Removed "), fp(e.Previous), t("; the deploy has no key, so none is in use")}
			default:
				parts = []keyPart{t("Went back to the deploy's key "), fp(e.Fingerprint)}
			}
		case "replace":
			if e.Previous == "" {
				parts = []keyPart{t("Set "), fp(e.Fingerprint), t("; the App had no key")}
			} else {
				parts = []keyPart{t("Replaced "), fp(e.Previous), t(" with "), fp(e.Fingerprint)}
			}
		case "refused":
			parts = []keyPart{t("Refused "), fp(e.Fingerprint), t(": " + fullStop(e.Reason))}
		case "previous-revoked":
			parts = []keyPart{t("GitHub refuses the replaced key "), fp(e.Fingerprint), t("; the service let go of its copy")}
		default:
			parts = []keyPart{t(e.Action + " "), fp(e.Fingerprint)}
		}
		lines = append(lines, keyLine{When: whenLabel(e.At), Parts: parts, By: e.By})
	}
	return lines
}

// heldWords is GitHub's word on the keys the service holds besides the
// one in use, for Check on GitHub's answer.
func heldWords(held []coder.MakerHeld) []string {
	var out []string
	for _, h := range held {
		switch {
		case h.Role == "deploy" && h.Err != "":
			out = append(out, "The deploy's key ("+h.Fingerprint+") couldn't be checked: "+fullStop(h.Err))
		case h.Role == "deploy" && h.Accepted:
			out = append(out, "The deploy's key ("+h.Fingerprint+") still works on GitHub, if you go back to it.")
		case h.Role == "deploy":
			out = append(out, "GitHub refuses the deploy's key ("+h.Fingerprint+"): going back to it would stop new projects.")
		case h.Err != "":
			out = append(out, "The key it replaced ("+h.Fingerprint+") couldn't be checked: "+fullStop(h.Err))
		case h.Accepted:
			out = append(out, "The key it replaced ("+h.Fingerprint+") still works on GitHub: delete it on the App's settings page.")
		case h.Dropped:
			out = append(out, "GitHub refuses the key it replaced ("+h.Fingerprint+"); the service has let go of its copy.")
		default:
			out = append(out, "GitHub refuses the key it replaced ("+h.Fingerprint+"), but the service couldn't let go of its copy; check again.")
		}
	}
	return out
}

// keyOperator is who the sign-in let in, when that login can say who
// changed the key; otherwise the refusal is written and ok is false.
func keyOperator(w http.ResponseWriter, r *http.Request) (string, bool) {
	return signedInAs(w, r, keySignInOff, sentence(coder.ErrOperator.Error()))
}

// signedInAs is who the sign-in let in, when that login can say who
// made a change; otherwise off (no sign-in) or bad (a login that can't
// travel) is written and ok is false.
func signedInAs(w http.ResponseWriter, r *http.Request, off, bad string) (string, bool) {
	login, ok := signin.Operator(r)
	if !ok {
		writeFragmentError(w, off)
		return "", false
	}
	if !coder.ValidOperator(login) {
		writeFragmentError(w, bad)
		return "", false
	}
	return login, true
}

// keyForm reads a key request's form within its bound.
func keyForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxKeyForm)
	if err := r.ParseForm(); err != nil {
		writeFragmentError(w, keyTooMuch)
		return false
	}
	return true
}

// pastedKey is the form's key text: line ends as a file has them, and
// without the blank space around it.
func pastedKey(r *http.Request) string {
	return strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get("pem"), "\r\n", "\n"))
}

// keyErrText is a key change's refusal as the page says it.
func keyErrText(err error) string {
	var refused *coder.KeyRefused
	switch {
	case errors.Is(err, coder.ErrNoKeyRoutes):
		return keyNoRoutes
	case errors.As(err, &refused):
		return sentence(refused.Reason)
	}
	return codingErrText(err)
}

// keyRefusalLog is a refusal for the log: its status, never its words.
func keyRefusalLog(err error) string {
	var refused *coder.KeyRefused
	if errors.As(err, &refused) {
		return http.StatusText(refused.Status)
	}
	if errors.Is(err, coder.ErrNoKeyRoutes) {
		return "older service"
	}
	return "no answer"
}

// handleMakerKey is POST /api/coding/maker-key: step check (a dry run)
// or use (with the fingerprint the check showed).
func (a *app) handleMakerKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.coder == nil {
		writeFragmentError(w, codingOffNote)
		return
	}
	by, ok := keyOperator(w, r)
	if !ok || !keyForm(w, r) {
		return
	}
	step := r.PostForm.Get("step")
	if step != "check" && step != "use" {
		writeFragmentError(w, keyNoStep)
		return
	}
	pem := pastedKey(r)
	switch {
	case pem == "":
		writeFragmentError(w, keyPasteFirst)
		return
	case len(pem) > maxKeyText:
		writeFragmentError(w, keyTooMuch)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), keyWait)
	defer cancel()
	if step == "check" {
		res, err := a.coder.CheckMakerKey(ctx, by, pem)
		if err != nil {
			log.Printf("coding: maker key: check refused (%s)", keyRefusalLog(err))
			writeFragmentError(w, keyErrText(err))
			return
		}
		log.Printf("coding: maker key: checked, GitHub took it")
		a.writeFragmentTemplate(w, "maker-key-confirm", keyConfirmView{App: makerAppViewOf(res.App), Fingerprint: res.Fingerprint, InUse: res.InUse},
			"setup-result")
		return
	}
	confirm := strings.TrimSpace(r.PostForm.Get("confirm"))
	if confirm == "" {
		writeFragmentError(w, "Check the key first: Check this key shows its fingerprint, and Use this key sends it back.")
		return
	}
	res, err := a.coder.UseMakerKey(ctx, by, pem, confirm)
	if err != nil {
		log.Printf("coding: maker key: use refused (%s)", keyRefusalLog(err))
		writeFragmentError(w, keyErrText(err))
		return
	}
	log.Printf("coding: maker key: replaced")
	done := keyDone{Headline: "In use: new projects sign in with this key now."}
	if res.Previous != "" {
		done.Message = "The key it replaced (" + res.Previous + ") still works on GitHub until you delete it on the App's settings page; " +
			"Check on GitHub then says whether GitHub has let go of it."
	} else {
		done.Message = "The App had no key before this one; new projects are on."
	}
	a.writeKeyDone(w, r, done)
}

// keyConfirmView is Check this key's answer: the App GitHub took the key
// for, its fingerprint, the key it would replace, and Use this key.
type keyConfirmView struct {
	App         *makerAppView
	Fingerprint string
	InUse       string
}

// keyBackView is the step before going back: GitHub's word on the
// deploy's key, and the button that goes back.
type keyBackView struct {
	Class, Headline, Message, Button, Confirm string
}

// handleMakerKeyRemove is POST /api/coding/maker-key/remove: step check
// asks GitHub about the deploy's key; go deletes the pasted key, with
// its fingerprint as the check showed it.
func (a *app) handleMakerKeyRemove(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.coder == nil {
		writeFragmentError(w, codingOffNote)
		return
	}
	by, ok := keyOperator(w, r)
	if !ok || !keyForm(w, r) {
		return
	}
	switch r.PostForm.Get("step") {
	case "check":
		a.keyBackCheck(w, r)
	case "go":
		confirm := strings.TrimSpace(r.PostForm.Get("confirm"))
		if confirm == "" {
			writeFragmentError(w, "Ask about the deploy's key first: Go back to the deploy's key… does, then shows the button that goes back.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), keyWait)
		defer cancel()
		// Which App is in use says what going back leaves: read before.
		before, _ := a.coder.Maker(ctx)
		res, err := a.coder.RemoveMakerKey(ctx, by, confirm)
		if err != nil {
			log.Printf("coding: maker key: going back refused (%s)", keyRefusalLog(err))
			writeFragmentError(w, keyErrText(err))
			return
		}
		if before != nil && before.AppSource == "dashboard" {
			log.Printf("coding: maker app: the App made here set aside")
			a.writeKeyDone(w, r, appBackDone(before, res))
			return
		}
		log.Printf("coding: maker key: back to the deploy's")
		done := keyDone{Headline: "Back on the deploy's key."}
		if res.InUse == "" {
			done.Headline = "The pasted key is gone, and the App has no key now: new projects wait for one."
		}
		if res.Previous != "" {
			done.Message = "The key pasted here (" + res.Previous + ") still works on GitHub until you delete it on the App's settings page."
		}
		a.writeKeyDone(w, r, done)
	default:
		writeFragmentError(w, keyNoStep)
	}
}

// keyBackCheck is the step before going back: the key in use must be a
// pasted one, and GitHub is asked about the deploy's.
func (a *app) keyBackCheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), keyWait)
	defer cancel()
	m, err := a.coder.Maker(ctx)
	switch {
	case errors.Is(err, coder.ErrNoMaker):
		writeFragmentError(w, keyNoRoutes)
		return
	case err != nil:
		writeFragmentError(w, codingErrText(err))
		return
	case m.KeyWrites == "":
		writeFragmentError(w, keyNoRoutes)
		return
	case m.KeySource != "dashboard":
		writeFragmentError(w, "There's nothing to go back from: no key pasted here is in use.")
		return
	}
	// The check also has the service let go of a replaced key GitHub
	// refuses, so it runs even when the deploy has no key to ask about.
	var held []coder.MakerHeld
	var why string
	res, err := a.coder.CheckMaker(ctx)
	var failed *coder.MakerCheckFailed
	switch {
	case errors.As(err, &failed):
		held = failed.Held
	case err != nil:
		why = codingErrText(err)
	default:
		held = res.Held
	}
	var deploy *coder.MakerHeld
	for i := range held {
		if held[i].Role == "deploy" {
			deploy = &held[i]
		}
	}
	if m.AppSource == "dashboard" {
		v := appBackView(m, deploy, why)
		log.Printf("coding: maker app: asked about the deploy's App (%s)", v.Class)
		a.writeFragmentTemplate(w, "maker-key-back", v, "setup-result")
		return
	}
	v := keyBackView{Class: "warn", Button: "Go back anyway", Confirm: m.Fingerprint}
	switch {
	case m.DeployFingerprint == "":
		v.Headline = "The deploy has no key of its own."
		v.Message = "Going back deletes the key pasted here (" + m.Fingerprint + ") from the service, and new projects wait until a key is pasted here or set in the secrets store."
	case deploy != nil && deploy.Accepted:
		v.Class, v.Button = "ok", "Go back to the deploy's key"
		v.Headline = "GitHub still takes the deploy's key."
		v.Message = "Going back deletes the key pasted here (" + m.Fingerprint + ") from the service and uses the deploy's (" + m.DeployFingerprint + ") again, at once."
	case deploy != nil && deploy.Err == "":
		v.Headline = "GitHub refuses the deploy's key."
		v.Message = "Going back would leave new projects with a key GitHub turns down (" + m.DeployFingerprint + "): they stop until it is replaced."
	default:
		if deploy != nil {
			why = "The service couldn't check it: " + fullStop(deploy.Err)
		}
		v.Headline = "GitHub couldn't be asked about the deploy's key."
		v.Message = strings.TrimSpace(why + " Going back uses it (" + m.DeployFingerprint + ") all the same.")
	}
	log.Printf("coding: maker key: asked about the deploy's key (%s)", v.Class)
	a.writeFragmentTemplate(w, "maker-key-back", v, "setup-result")
}

// writeKeyDone answers a change that went through: the setup page drawn
// again from the service's new state, swapped in for the cards, with
// what happened at the top of the key card, scrolled into view.
func (a *app) writeKeyDone(w http.ResponseWriter, r *http.Request, done keyDone) {
	v := a.setupPage(r)
	if v.Key == nil {
		// The change went through but the new state didn't come: say so
		// where the button was.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<div class="form-result ok">` + templateEscape(done.Headline+" Reload to see the key's new state.") + `</div>`))
		return
	}
	v.Key.Done = &done
	w.Header().Set("HX-Retarget", "#cs-cards")
	w.Header().Set("HX-Reselect", "#cs-cards")
	w.Header().Set("HX-Reswap", "outerHTML show:#maker-key-done:top")
	a.writeSetupPage(w, v)
}
