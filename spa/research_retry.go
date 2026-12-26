package main

// Run again: a stopped research project (failed, or parked on its
// budget) goes back in the queue from its own page. The dashboard only
// asks. scheff-runner owns the change (POST /retry, opened by the
// dashboard's runner token, RUNNER_ANSWER_TOKEN) and decides whether
// the project may run; its refusal is shown at the form. See
// docs/research-network.md §5.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/scheff-of-staff/scheff-of-staff/spa/runner"
	"github.com/scheff-of-staff/scheff-of-staff/spa/vault"
)

// maxResearchBudgetUSD is the most a research budget can be: the same
// limit the runner and the research_create workflow hold.
const maxResearchBudgetUSD = 100

// logHeadingRe finds the project's Log section, which the page renders
// with the id "log".
var logHeadingRe = regexp.MustCompile(`(?m)^## Log\s*$`)

// researchRetry is what the research panel shows for a stopped project:
// the Run again form, or why there isn't one.
type researchRetry struct {
	// NoRunner: this dashboard holds no runner token, so it can't ask.
	NoRunner bool
	// Capped: the project has spent the most a budget can be.
	Capped bool
	// Spent is what the project has spent ("$5.03") once that reaches
	// its budget: the next run needs a higher one. "" while there is room.
	Spent string
	// Budget fills the box: the project's own, a higher one when it is
	// spent, or what was typed when the answer was no.
	Budget string
	// HasLog: the page has a Log section to point at.
	HasLog bool
	// Error is why the project wasn't queued, shown at the form.
	Error string
}

// Max is the most a budget can be, for the panel's words.
func (researchRetry) Max() int { return maxResearchBudgetUSD }

// researchPanel is the data of the research-panel template when it is
// rendered alone; the project page's own data has the same fields.
type researchPanel struct {
	Slug     string
	Research *vault.ResearchInfo
	Retry    *researchRetry
}

// stoppedResearch reports whether a research state is one the runner
// will run again: failed, or parked on its budget.
func stoppedResearch(state string) bool {
	return state == "failed" || state == "parked-budget"
}

// usd reads an amount from front matter. Anything that isn't a finite
// number counts as none.
func usd(s string) float64 {
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0
	}
	return n
}

// retryFor builds the Run again view of a project, or nil when its
// research isn't stopped.
func (a *app) retryFor(body *vault.Body, info *vault.ResearchInfo) *researchRetry {
	if info == nil || !stoppedResearch(info.Status) {
		return nil
	}
	v := &researchRetry{NoRunner: a.runner == nil, HasLog: logHeadingRe.MatchString(body.Markdown)}
	budget, spend := usd(info.BudgetUSD), usd(info.SpendUSD)
	if budget <= 0 {
		return v // no cap: the box stays empty
	}
	v.Budget = strconv.FormatFloat(budget, 'f', -1, 64)
	if spend < budget {
		return v
	}
	// Spending counts across runs, so the same budget would park the
	// next run at once. Start from one with as much room again.
	v.Spent = fmt.Sprintf("$%.2f", spend)
	v.Capped = spend >= maxResearchBudgetUSD
	v.Budget = strconv.FormatFloat(math.Min(math.Ceil(spend+budget), maxResearchBudgetUSD), 'f', -1, 64)
	return v
}

// parseRetryBudget reads the budget box. Empty means the project keeps
// its own budget. problem is "" or what is wrong, in words for the page.
func parseRetryBudget(typed string) (budget *float64, problem string) {
	if typed == "" {
		return nil, ""
	}
	n, err := strconv.ParseFloat(typed, 64)
	if err != nil || math.IsNaN(n) || n <= 0 || n > maxResearchBudgetUSD {
		return nil, fmt.Sprintf("A budget is a number of dollars: more than 0 and at most %d.", maxResearchBudgetUSD)
	}
	return &n, ""
}

// runAgain asks the runner to queue the project. It returns 0, or the
// HTTP status that fits what went wrong and the reason in words.
func (a *app) runAgain(ctx context.Context, slug, typed string) (int, string) {
	budget, problem := parseRetryBudget(typed)
	if problem != "" {
		return http.StatusBadRequest, problem
	}
	err := a.runner.Retry(ctx, slug, budget)
	if err == nil {
		return 0, ""
	}
	var refused *runner.Refused
	if errors.As(err, &refused) {
		return http.StatusConflict, err.Error()
	}
	log.Printf("runner retry %s: %v", slug, err)
	return http.StatusBadGateway, err.Error()
}

// handleResearchRetry asks the runner to run a stopped project again.
// The browser POSTs (form-encoded):
//
//	slug     the project
//	budget   optional: the project's new budget in USD
//
// With htmx the answer is the research panel, swapped in place: the new
// state (and the status beside the title, out of band), or the form
// again with the reason and what was typed. Without scripts it is a
// redirect to the project's page, or the reason in plain words.
func (a *app) handleResearchRetry(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	slug := r.PostForm.Get("slug")
	if !validProjectSlug.MatchString(slug) {
		http.Error(w, "invalid project slug", http.StatusBadRequest)
		return
	}
	body, err := a.scanner.LoadProject(slug)
	if err != nil {
		http.Error(w, "project not found", http.StatusNotFound)
		return
	}
	info := vault.ResearchFromFrontMatter(body.FrontMatter)
	if info == nil {
		http.Error(w, "not a research project", http.StatusBadRequest)
		return
	}
	htmx := r.Header.Get("HX-Request") == "true"
	typed := strings.TrimSpace(r.PostForm.Get("budget"))

	// Ask only for what the page offers: a stopped project, a runner to
	// ask, and room under the limit. Otherwise the answer is the panel
	// as it stands (another tab may have run it again already).
	retry := a.retryFor(body, info)
	queued, failure := false, 0
	if retry != nil && !retry.NoRunner && !retry.Capped {
		if failure, retry.Error = a.runAgain(r.Context(), slug, typed); failure != 0 {
			retry.Budget = typed
		}
		queued = failure == 0
	}
	w.Header().Set("Cache-Control", "no-store")
	page := "/project?slug=" + slug
	if !htmx {
		if failure != 0 {
			http.Error(w, retry.Error, failure)
			return
		}
		http.Redirect(w, r, page, http.StatusSeeOther)
		return
	}
	// If the panel can't be drawn, the project's page says what is there.
	toPage := func(what string, err error) {
		log.Printf("%s %s: %v", what, slug, err)
		w.Header().Set("HX-Redirect", page)
	}
	if queued {
		// The runner has rewritten the file by the time it answers.
		if body, err = a.scanner.LoadProject(slug); err != nil {
			toPage("reload after run again", err)
			return
		}
		info = vault.ResearchFromFrontMatter(body.FrontMatter)
		retry = a.retryFor(body, info)
	}
	var buf bytes.Buffer
	if err := a.templates.ExecuteTemplate(&buf, "research-panel", researchPanel{Slug: slug, Research: info, Retry: retry}); err != nil {
		toPage("execute research-panel", err)
		return
	}
	if queued {
		// The coarse status beside the title changed with it.
		status := map[string]any{"Slug": slug, "Status": vault.ProjectStatus(body.FrontMatter), "Note": "", "OOB": true}
		if err := a.templates.ExecuteTemplate(&buf, "project-status", status); err != nil {
			toPage("execute project-status", err)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}
