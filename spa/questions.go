package main

// R4: the research runner can stop and ask the operator (before gathering,
// or when the reviewer and researcher still disagree after the revision
// rounds). This page lists what it's waiting on and posts the answers back
// to the runner with the answer-only token (RUNNER_ANSWER_TOKEN); the
// runner then resumes the project. See docs/research-network.md §5.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/scheff-of-staff/scheff-of-staff/spa/runner"
)

const (
	maxAnswers    = 3    // the runner asks at most 3 questions per round
	maxAnswerRune = 1000 // the runner's limit, counted in characters
)

// questionCard is one project's round of questions, as the page shows it.
type questionCard struct {
	Slug      string
	Title     string
	Stage     string
	Questions []string
	AskedAt   string
	// Answers pre-fill the boxes after a refusal, so nothing typed is lost.
	Answers []string
	Error   string
	// Answered: the runner took the answers and is resuming.
	Answered bool
}

// Answer returns the pre-filled answer for question i.
func (c questionCard) Answer(i int) string {
	if i < len(c.Answers) {
		return c.Answers[i]
	}
	return ""
}

// Asked is AskedAt in the dashboard's local time, for people.
func (c questionCard) Asked() string {
	t, err := time.Parse(time.RFC3339, c.AskedAt)
	if err != nil {
		return ""
	}
	return t.Local().Format("Mon 2 Jan, 15:04")
}

// StageLabel says, in plain words, when the runner stopped.
func (c questionCard) StageLabel() string {
	switch c.Stage {
	case "clarify":
		return "Before gathering sources"
	case "disagreements":
		return "After review: points the reviewer still disputes"
	}
	return c.Stage
}

func cardFromWaiting(w runner.Waiting) questionCard {
	return questionCard{Slug: w.Slug, Title: w.Title, Stage: w.Stage, Questions: w.Questions, AskedAt: w.AskedAt}
}

// countAwaiting is the number of projects whose research is blocked on
// the operator, read from the vault (no runner call, so the dashboard
// renders even when the research profile is down).
func (a *app) countAwaiting() int {
	projects, err := a.scanner.ListProjects()
	if err != nil {
		log.Printf("list projects: %v", err)
		return 0
	}
	n := 0
	for _, p := range projects {
		if p.ResearchStatus == "awaiting-input" {
			n++
		}
	}
	return n
}

func (a *app) handleQuestions(w http.ResponseWriter, r *http.Request) {
	data := struct {
		RunnerSet bool
		Error     string
		Cards     []questionCard
	}{RunnerSet: a.runner != nil}
	if a.runner != nil {
		ws, err := a.runner.Waiting(r.Context())
		if err != nil {
			log.Printf("runner questions: %v", err)
			data.Error = err.Error()
		}
		for _, wt := range ws {
			data.Cards = append(data.Cards, cardFromWaiting(wt))
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := a.templates.ExecuteTemplate(w, "questions.html", data); err != nil {
		log.Printf("execute questions.html: %v", err)
	}
}

// validateAnswers checks the form before anything reaches the runner.
func validateAnswers(slug string, answers []string) error {
	if !validProjectSlug.MatchString(slug) {
		return errors.New("invalid project slug")
	}
	if len(answers) == 0 || len(answers) > maxAnswers {
		return errors.New("expected one answer per question (at most 3)")
	}
	for i, ans := range answers {
		if utf8.RuneCountInString(ans) > maxAnswerRune {
			return fmt.Errorf("answer %d is longer than %d characters", i+1, maxAnswerRune)
		}
	}
	return nil
}

func (a *app) handleAnswerQuestions(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	slug := strings.TrimSpace(r.PostForm.Get("slug"))
	answers := r.PostForm["answer"]
	if err := validateAnswers(slug, answers); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if a.runner == nil {
		http.Error(w, "the research runner isn't set up", http.StatusServiceUnavailable)
		return
	}
	card := questionCard{Slug: slug, Title: slug}
	err := a.runner.Answer(r.Context(), slug, answers)
	if err == nil {
		card.Answered = true
		if projects, perr := a.scanner.ListProjects(); perr == nil {
			for _, p := range projects {
				if p.Slug == slug && p.Title != "" {
					card.Title = p.Title
				}
			}
		}
	} else {
		var refused *runner.Refused
		if !errors.As(err, &refused) {
			log.Printf("runner answer %s: %v", slug, err)
		}
		card.Error = err.Error()
		card.Answers = answers
		// Re-show the questions with what was typed; if the runner no
		// longer lists them, the card says why and links the project.
		if ws, werr := a.runner.Waiting(r.Context()); werr == nil {
			for _, wt := range ws {
				if wt.Slug == slug {
					c := cardFromWaiting(wt)
					c.Error, c.Answers = card.Error, answers
					card = c
				}
			}
		}
	}
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, "/questions#q-"+slug, http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := a.templates.ExecuteTemplate(w, "question-card", card); err != nil {
		log.Printf("execute question-card: %v", err)
	}
}

// housekeeperLine is the dashboard's one line about the runner's
// housekeeper (H0): its last run, or that it hasn't run yet. "" when off.
func housekeeperLine(s *runner.HousekeeperSummary) string {
	if s == nil || !s.Enabled {
		return ""
	}
	if s.Last == nil {
		if s.DryRun {
			return "Housekeeper (dry run): first run soon."
		}
		return "Housekeeper: first run soon."
	}
	plural := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	dry := s.Last.DryRun
	var parts []string
	add := func(kind, did, would, one, many string) {
		if n := s.Last.Counts[kind]; n > 0 {
			verb := did
			if dry {
				verb = would
			}
			parts = append(parts, verb+" "+plural(n, one, many))
		}
	}
	add("prune-state", "pruned", "prune", "saved state", "saved states")
	add("expire-waiting", "stopped", "stop", "project that waited too long", "projects that waited too long")
	add("delete-finding", "removed", "remove", "irrelevant finding", "irrelevant findings")
	add("fold-finding", "folded", "fold", "noted finding into its report", "noted findings into their reports")
	head := "Housekeeper"
	if dry {
		head += " (dry run)"
	}
	if t, err := time.Parse(time.RFC3339, s.Last.At); err == nil {
		head += " · " + t.Local().Format("Mon 2 Jan")
	}
	switch {
	case len(parts) == 0:
		return head + ": nothing to tidy."
	case dry:
		return head + ": would " + strings.Join(parts, ", ") + "."
	}
	return head + ": " + strings.Join(parts, ", ") + "."
}

// housekeeperSummary asks the runner briefly; the dashboard never waits
// on it for long, and says nothing when the runner is down.
func (a *app) housekeeperSummary(r *http.Request) string {
	if a.runner == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(r.Context(), 800*time.Millisecond)
	defer cancel()
	s, err := a.runner.Housekeeper(ctx)
	if err != nil {
		return ""
	}
	if s.Last != nil && len(s.Last.Errors) > 0 {
		return housekeeperLine(s) + fmt.Sprintf(" %d error(s): see the runner's log.", len(s.Last.Errors))
	}
	return housekeeperLine(s)
}
