package main

import (
	"log"
	"net/http"

	"github.com/scheff-of-staff/scheff-of-staff/spa/signin"
)

// handler is the dashboard as the server runs it: every route behind
// the sign-in gate (package signin), which also refuses cross-site
// writes on all of them.
func (a *app) handler(g *signin.Gate) http.Handler { return g.Wrap(a.routes()) }

// refuse is the page the sign-in gate shows a visitor it turned away
// (signin.Refuser): what happened and what to do, in the template's
// words, never whose login it wanted. Uncached, so a device that signs
// in afterwards doesn't keep seeing it.
func (a *app) refuse(w http.ResponseWriter, r *http.Request, why signin.Reason) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	if r.Method == http.MethodHead {
		return
	}
	if err := a.templates.ExecuteTemplate(w, "signed_out.html", struct{ Reason string }{string(why)}); err != nil {
		log.Printf("signed-out page: %v", err)
	}
}
