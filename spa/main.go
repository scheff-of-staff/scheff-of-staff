// scheff-spa is the Scheff of Staff control-plane SPA. It serves a small
// Go-rendered HTML+htmx UI on top of the vault filesystem, behind
// Tailscale Serve, on port 8444.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	// The image has no zone files; with these built in, the TZ setting
	// decides what "today" is (the masthead date, due dates, times).
	_ "time/tzdata"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
	"github.com/scheff-of-staff/scheff-of-staff/spa/llm"
	"github.com/scheff-of-staff/scheff-of-staff/spa/qdrant"
	"github.com/scheff-of-staff/scheff-of-staff/spa/reader"
	"github.com/scheff-of-staff/scheff-of-staff/spa/render"
	"github.com/scheff-of-staff/scheff-of-staff/spa/runner"
	"github.com/scheff-of-staff/scheff-of-staff/spa/signin"
	"github.com/scheff-of-staff/scheff-of-staff/spa/usage"
	"github.com/scheff-of-staff/scheff-of-staff/spa/vault"
	"github.com/scheff-of-staff/scheff-of-staff/spa/webhook"
)

//go:embed static
var staticFiles embed.FS

//go:embed templates
var templateFiles embed.FS

const (
	// captureWindowDays gates ONLY the Done bucket on the dashboard
	// (see vault.CaptureBuckets). Active + Parked show every capture
	// regardless of age — outstanding work is outstanding.
	captureWindowDays = 30 // "recently completed" scope for the Done bucket; bumped 2026-07-06 from 7
	summaryWindowDays = 7
)

// openWebUIURL is populated from SCHEFF_OPENWEBUI_URL at startup and read
// by the openWebUIURL template func. Set once in main() before any handler
// runs, so no synchronization is needed. Empty string hides the nav link.
var openWebUIURL string

// writerURL is the base URL of the scheff-writer service (P2d: the
// writing surface lives there). Populated from SCHEFF_WRITER_URL at
// startup; read by the writerURL template func and /article's
// redirect. Empty hides the writer links.
var writerURL string

// writerBase is writerURL without a trailing slash, so links and the
// redirect never produce "//article".
func writerBase() string { return strings.TrimRight(writerURL, "/") }

// readerURL is the base URL of scheff-reader (P3d: the reading list
// lives there). Populated from SCHEFF_READER_URL; /reading and
// /reading/saved redirect to it. Empty makes them 404 with a note.
var readerURL string

func readerBase() string { return strings.TrimRight(readerURL, "/") }

// readingRedirect sends the old reading pages to the same page in
// scheff-reader, so bookmarks and the nav keep working.
func readingRedirect(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if readerBase() == "" {
			http.Error(w, "The reading list moved to scheff-reader, but SCHEFF_READER_URL is not set on this dashboard.", http.StatusNotFound)
			return
		}
		http.Redirect(w, r, readerBase()+path, http.StatusFound)
	}
}

func main() {
	addr := envOr("SCHEFF_LISTEN_ADDR", ":8444")
	vaultPath := envOr("SCHEFF_VAULT_PATH", "/vault/ScheffVault")
	n8nBase := envOr("SCHEFF_N8N_BASE_URL", "http://n8n:5678")
	captureTok := os.Getenv("SCHEFF_N8N_CAPTURE_TOKEN")
	briefTok := os.Getenv("SCHEFF_N8N_MORNING_BRIEF_TOKEN")
	resolveTok := os.Getenv("SCHEFF_N8N_CAPTURE_RESOLVE_TOKEN")
	updateTok := os.Getenv("SCHEFF_N8N_CAPTURE_UPDATE_TOKEN")
	projectUpdateTok := os.Getenv("SCHEFF_N8N_PROJECT_UPDATE_TOKEN")
	projectRenameTok := os.Getenv("SCHEFF_N8N_PROJECT_RENAME_TOKEN")
	vaultReindexTok := os.Getenv("SCHEFF_N8N_VAULT_REINDEX_TOKEN")
	litellmBase := envOr("SCHEFF_LITELLM_BASE_URL", "http://litellm:4000")
	searchKey, usageKey := gatewayKeys(os.Getenv)
	embedModel := envOr("SCHEFF_EMBED_MODEL", "openai-embed")
	qdrantURL := envOr("SCHEFF_QDRANT_URL", "http://qdrant:6333")
	openWebUIURL = envOr("SCHEFF_OPENWEBUI_URL", "")
	writerURL = envOr("SCHEFF_WRITER_URL", "")
	readerURL = envOr("SCHEFF_READER_URL", "")

	if _, err := os.Stat(vaultPath); err != nil {
		log.Printf("warn: vault path %q not accessible: %v (the SPA will "+
			"still start but lists will be empty)", vaultPath, err)
	}
	if captureTok == "" {
		log.Print("warn: SCHEFF_N8N_CAPTURE_TOKEN not set; capture form will fail")
	}
	if briefTok == "" {
		log.Print("warn: SCHEFF_N8N_MORNING_BRIEF_TOKEN not set; refresh-brief will fail")
	}
	if resolveTok == "" {
		log.Print("warn: SCHEFF_N8N_CAPTURE_RESOLVE_TOKEN not set; project-suggestion banner actions will fail")
	}
	if updateTok == "" {
		log.Print("warn: SCHEFF_N8N_CAPTURE_UPDATE_TOKEN not set; status / due / priority changes will fail")
	}
	if projectUpdateTok == "" {
		log.Print("warn: SCHEFF_N8N_PROJECT_UPDATE_TOKEN not set; project status changes will fail")
	}
	if projectRenameTok == "" {
		log.Print("warn: SCHEFF_N8N_PROJECT_RENAME_TOKEN not set; project slug rename will fail")
	}
	if vaultReindexTok == "" {
		log.Print("warn: SCHEFF_N8N_VAULT_REINDEX_TOKEN not set; on-demand vault re-index button will fail")
	}
	if searchKey == "" {
		log.Print("warn: SPA_LITELLM_KEY not set; semantic search will fail")
	}
	if usageKey == "" {
		log.Print("warn: SPA_USAGE_KEY not set; the usage pages will say the dashboard has no key")
	}
	if readerURL == "" {
		log.Print("warn: SCHEFF_READER_URL not set; /reading returns 404")
	}
	if writerURL == "" {
		log.Print("warn: SCHEFF_WRITER_URL not set; writer links are hidden and /article returns 404")
	}

	app := newApp(vaultPath, n8nBase, captureTok, briefTok, resolveTok, updateTok, projectUpdateTok,
		projectRenameTok, vaultReindexTok, litellmBase, searchKey, embedModel, qdrantURL)
	// Set after construction rather than growing newApp's positional
	// parameter list further. The usage pages read the spend log with
	// their own key, not the search key newApp was given.
	app.usage = usage.New(litellmBase, usageKey)
	app.forwarder.ResearchCreateToken = os.Getenv("SCHEFF_N8N_RESEARCH_CREATE_TOKEN")
	if app.forwarder.ResearchCreateToken == "" {
		log.Print("warn: SCHEFF_N8N_RESEARCH_CREATE_TOKEN not set; New research is off (the Projects page says so)")
	}
	// The dashboard talks to scheff-runner with its own token: the
	// Questions page lists questions and posts answers (R4), and a
	// stopped project's page asks for another run. It never calls /jobs.
	if tok := os.Getenv("RUNNER_ANSWER_TOKEN"); tok != "" {
		app.runner = runner.New(envOr("SCHEFF_RUNNER_URL", "http://scheff-runner:8080"), tok)
	} else {
		log.Print("warn: RUNNER_ANSWER_TOKEN not set; the Questions page and Run again can't reach the research runner")
	}
	// C3a: the coding page talks to scheff-coder with the dashboard's
	// token, never the service's own. The repository names feed the New
	// coding task form; the service checks its allowlist either way.
	if tok := os.Getenv("CODER_DASHBOARD_TOKEN"); tok != "" {
		app.coder = coder.New(envOr("SCHEFF_CODER_URL", "http://scheff-coder:8080"), tok)
		app.coderRepos = coderRepos(os.Getenv("SCHEFF_CODER_REPOS"))
	} else {
		log.Print("warn: CODER_DASHBOARD_TOKEN not set; coding tasks show as plain projects and New coding task is off")
	}
	// The dashboard's own address, for GitHub to send the browser back to
	// once it has made the maker App. The deploy sets it.
	if raw := os.Getenv("SCHEFF_DASHBOARD_URL"); raw == "" {
		log.Print("warn: SCHEFF_DASHBOARD_URL not set; making the maker App on the Coding setup page is off")
	} else if base, err := dashboardBase(raw); err != nil {
		log.Printf("warn: %v; making the maker App on the Coding setup page is off", err)
	} else {
		app.dashboardURL = base
	}
	// The reading strip asks scheff-reader for the queue's picks with
	// the picks token, which reads that one list and opens nothing else.
	if tok := os.Getenv("READER_PICKS_TOKEN"); tok != "" {
		app.reader = reader.New(envOr("SCHEFF_READER_API_URL", "http://scheff-reader:8446"), tok)
	} else {
		log.Print("warn: READER_PICKS_TOKEN not set; the dashboard's reading strip shows saved items, not the queue's picks")
	}
	// Sign-in (package signin): every page and action needs the
	// operator's tailnet login, believed only on Serve's path through
	// the dashboard's front network. A bad setting stops the start.
	gate, err := signin.New(signin.Config{
		Mode:    os.Getenv("SCHEFF_SIGN_IN"),
		Login:   os.Getenv("SCHEFF_TAILNET_LOGIN"),
		Proxy:   os.Getenv("SCHEFF_TAILNET_PROXY"),
		Network: os.Getenv("SCHEFF_TAILNET_NETWORK"),
	}, app.refuse)
	if err != nil {
		log.Fatalf("sign-in: %v", err)
	}
	switch {
	case gate.Off():
		log.Print("WARNING: sign-in is off (SCHEFF_SIGN_IN=off): anyone who reaches the dashboard can use it")
	case !gate.Configured():
		log.Print("warn: SCHEFF_TAILNET_LOGIN not set; the dashboard turns everyone away until it is (settings: scheff_operator_tailnet_login)")
	default:
		log.Print("sign-in: the operator's tailnet login, through Tailscale Serve")
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           app.handler(gate),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("scheff-spa listening on %s, vault=%s", addr, vaultPath)
		errCh <- srv.ListenAndServe()
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	select {
	case sig := <-sigCh:
		log.Printf("received %s, shutting down", sig)
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}

// app bundles request-scoped dependencies. Constructed once at startup.
type app struct {
	scanner   *vault.Scanner
	forwarder *webhook.Forwarder
	// embedder is the llm.Client for the semantic-search embedding
	// alias (openai-embed → text-embedding-3-small).
	embedder   *llm.Client
	embedModel string
	qdrant     *qdrant.Client
	templates  *template.Template
	// runner is the dashboard's client for scheff-runner (questions and
	// answers, R4; Run again), holding the dashboard's own token. nil
	// when RUNNER_ANSWER_TOKEN isn't set.
	runner *runner.Client
	// coder is scheff-coder's client with the dashboard's token (C3a);
	// nil when CODER_DASHBOARD_TOKEN isn't set. coderRepos are the
	// allowlist's names from the deploy, the New coding task form's
	// fallback when the service doesn't answer; catalog is what the
	// service says (the allowlist, the stacks, new projects; C7).
	coder      *coder.Client
	coderRepos []string
	catalog    codingCatalog
	// reader asks scheff-reader what to read next, with the picks token
	// (reading_picks.go); nil when READER_PICKS_TOKEN isn't set.
	reader *reader.Client
	// usage reads the gateway's spend log for the usage pages
	// (usage_view.go), with the gateway key search already uses.
	usage *usage.Client
	// clock is the time the usage pages go by; nil is time.Now.
	clock func() time.Time
	// dashboardURL is the dashboard's own https address, without a
	// trailing slash, from SCHEFF_DASHBOARD_URL: where GitHub sends the
	// browser back after making the maker App (coding_setup_app.go).
	// Empty turns that off; the address is never taken from a request.
	dashboardURL string
}

// coderRepos reads SCHEFF_CODER_REPOS: owner/name, comma-separated.
func coderRepos(s string) []string {
	var out []string
	for _, r := range strings.Split(s, ",") {
		if r = strings.TrimSpace(r); validRepoName.MatchString(r) {
			out = append(out, r)
		}
	}
	return out
}

func newApp(vaultPath, n8nBase, captureTok, briefTok, resolveTok, updateTok, projectUpdateTok, projectRenameTok,
	vaultReindexTok, litellmBase, litellmKey, embedModel, qdrantURL string) *app {
	tpl := template.Must(template.New("").Funcs(templateFuncs).ParseFS(
		templateFiles, "templates/*.html",
	))
	return &app{
		scanner:    vault.New(vaultPath),
		forwarder:  webhook.New(n8nBase, captureTok, briefTok, resolveTok, updateTok, projectUpdateTok, projectRenameTok, vaultReindexTok),
		embedder:   llm.New(litellmBase, litellmKey, embedModel),
		embedModel: embedModel,
		qdrant:     qdrant.New(qdrantURL, "scheff_vault"),
		templates:  tpl,
		usage:      usage.New(litellmBase, litellmKey),
	}
}

func (a *app) routes() *http.ServeMux {
	mux := http.NewServeMux()

	staticSub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		log.Fatalf("static fs: %v", err)
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/",
		http.FileServer(http.FS(staticSub))))

	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, staticFiles, "static/favicon.png")
	})

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})

	mux.HandleFunc("GET /{$}", a.handleDashboard)
	mux.HandleFunc("GET /inbox", a.handleInbox)
	mux.HandleFunc("GET /brief", a.handleBrief)
	mux.HandleFunc("GET /item", a.handleItem)
	mux.HandleFunc("GET /project", a.handleProject)
	mux.HandleFunc("GET /report", a.handleReport)
	mux.HandleFunc("POST /api/research-create", a.handleResearchCreate)
	// Run again can raise a project's budget: it refuses requests from
	// another site by itself, sign-in gate or not.
	mux.Handle("POST /api/research-retry", http.NewCrossOriginProtection().Handler(http.HandlerFunc(a.handleResearchRetry)))
	mux.HandleFunc("GET /questions", a.handleQuestions)
	mux.HandleFunc("POST /api/answer-questions", a.handleAnswerQuestions)
	mux.HandleFunc("GET /projects", a.handleProjectsIndex)
	mux.HandleFunc("GET /article", handleArticleRedirect)
	mux.HandleFunc("GET /help", a.handleHelp)
	mux.HandleFunc("GET /search", a.handleSearchPage)
	mux.HandleFunc("POST /api/search", a.handleSearch)
	mux.HandleFunc("POST /api/reindex-vault", a.handleReindexVault)
	mux.HandleFunc("GET /api/index-count", a.handleIndexCount)
	mux.HandleFunc("GET /reading", readingRedirect("/"))
	mux.HandleFunc("GET /reading/saved", readingRedirect("/saved"))
	mux.HandleFunc("POST /api/capture", a.handleCapture)
	mux.HandleFunc("POST /api/refresh-brief", a.handleRefreshBrief)
	mux.HandleFunc("POST /api/resolve-capture", a.handleResolveCapture)
	mux.HandleFunc("POST /api/update-capture", a.handleUpdateCapture)
	mux.HandleFunc("POST /api/update-project", a.handleUpdateProject)
	mux.HandleFunc("POST /api/rename-project", a.handleRenameProject)
	mux.HandleFunc("GET /api/attachment", a.handleAttachment)
	a.codingRoutes(mux)
	a.usageRoutes(mux)

	return mux
}

// pageData feeds the inbox.html and dashboard.html templates. Some
// fields are shared, others (Focus, NewestSaved, LatestBriefPath)
// are dashboard-only.
type pageData struct {
	DateLong      string
	Brief         *briefView
	ReadingTeaser *readingTeaserView // compact "Reading — N today · N saved →" one-liner
	// Inbox is the captures as the view asked for (inbox only).
	Inbox    inboxView
	Projects []vault.ProjectMeta

	// Dashboard-only fields — /inbox handler leaves these nil.
	//
	// Focus is the LLM's cockpit output (see vault.FocusPayload). nil
	// until the first brief regenerates with the priority-model
	// prompt; dashboard.html gracefully falls back when absent.
	Focus *vault.FocusPayload

	// ReaderPicks is the reading strip's content when scheff-reader
	// answered: the queue's picks, linked through the reader. nil shows
	// the older strip (Focus.ReadingPicks, then NewestSaved).
	ReaderPicks *readingPicks

	// NewestSaved is the 3 newest reading-saved items, used as a
	// day-one fallback when Focus is nil so the dashboard has
	// something to show. Also used as the "Reading" strip content
	// when Focus.ReadingPicks is empty.
	NewestSaved []vault.SavedReadingItem

	// LatestBriefPath is the vault-relative path of the newest
	// -morning-brief.md, or empty when there's no brief yet. The
	// dashboard renders a "Read the full brief →" link to /item?path=…
	// using this value.
	LatestBriefPath string

	// QuestionsWaiting counts research projects blocked on the operator's
	// answers (research_status: awaiting-input); the dashboard links
	// them to /questions.
	QuestionsWaiting int

	// CodingWaiting lists coding tasks waiting on the operator (C3a),
	// oldest first, read from the vault.
	CodingWaiting []codingWaiting

	// HousekeeperLine is the runner housekeeper's last run, in words
	// (H0); empty when it's off or the runner isn't reachable.
	HousekeeperLine string
}

type briefView struct {
	Title string
	HTML  template.HTML
	// Today is the brief's one line for the inbox's strip.
	Today string
}

type listView struct {
	RelPath      string
	Title        string
	Excerpt      string
	FrontMatter  map[string]any
	RelativeTime string
	// MTime is the file's modification time; MTimeISO the same as
	// RFC3339 for the row's <time>.
	MTime    time.Time
	MTimeISO string
	// Note is what the last action on this row did ("Status: done."),
	// shown in the row's result slot after an in-place swap. Empty on
	// a normal page render.
	Note template.HTML
	// Target is where the row's actions put their answer: the row
	// itself when empty ("closest li"), or the detail window's block.
	Target string
	// OOB marks the row as an out-of-band swap: it rides along with
	// the window's answer and replaces the row with its id in the list.
	OOB bool
}

// captureRowID is the stable id of a capture's row, from its path, so
// an answer from elsewhere (the detail window) can replace the row out
// of band. Short, and safe in markup whatever the path holds.
func captureRowID(relPath string) string {
	sum := sha256.Sum256([]byte(relPath))
	return "cap-" + hex.EncodeToString(sum[:6])
}

// rowView is an Active inbox row: a capture plus the projects its
// link pickers offer.
type rowView struct {
	listView
	Projects []vault.ProjectMeta
}

// handleDashboard renders / — the editorial cockpit. Loads the
// LLM-generated focus payload (05_Briefs/*-focus.json) if present
// and hands it to dashboard.html. Missing focus payload is a
// legitimate state (no brief regenerated with the priority model
// yet) — dashboard.html falls back to a "refresh brief" hint plus
// the newest 3 saved reading items. Deliberately does NOT load the
// full captures list, projects, gmail summaries, or the brief
// markdown: those live at /inbox, /projects, and /brief respectively.
func (a *app) handleDashboard(w http.ResponseWriter, r *http.Request) {
	data := pageData{
		DateLong: time.Now().Format("Monday, January 2, 2006"),
	}

	if focus, err := a.scanner.LatestFocus(); err != nil {
		log.Printf("scan focus: %v", err)
	} else if focus != nil {
		data.Focus = focus
	}

	data.ReaderPicks = a.readingPicks(r.Context())

	// Reading strip fallback — when there's no focus payload yet, the
	// dashboard still shows the 3 newest saved reading items so it
	// isn't an empty page on day one.
	if saved, err := a.scanner.ListSavedReading(); err != nil {
		log.Printf("list saved reading: %v", err)
	} else if len(saved) > 0 {
		n := 3
		if n > len(saved) {
			n = len(saved)
		}
		data.NewestSaved = saved[:n]
	}

	// Latest brief filename so the "Read the full brief →" link on the
	// dashboard resolves to a specific path rather than a directory.
	if brief, err := a.scanner.LatestMorningBrief(); err != nil {
		log.Printf("scan latest brief: %v", err)
	} else if brief != nil {
		data.LatestBriefPath = brief.RelPath
	}
	data.QuestionsWaiting = a.countAwaiting()
	data.CodingWaiting = a.codingWaitingList()
	data.HousekeeperLine = a.housekeeperSummary(r)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := a.templates.ExecuteTemplate(w, "dashboard.html", data); err != nil {
		log.Printf("execute dashboard.html: %v", err)
	}
}

// handleBrief redirects to /item?path=... on the latest morning
// brief. Cheaper than duplicating the item-viewer's markdown pipeline
// in a dedicated handler, and gives us a stable URL for the "Read
// the full brief" link on the dashboard.
func (a *app) handleBrief(w http.ResponseWriter, r *http.Request) {
	brief, err := a.scanner.LatestMorningBrief()
	if err != nil {
		log.Printf("scan latest brief: %v", err)
		http.Error(w, "no brief available", http.StatusNotFound)
		return
	}
	if brief == nil {
		http.Error(w, "no brief has been generated yet", http.StatusNotFound)
		return
	}
	http.Redirect(w, r, "/item?path="+url.QueryEscape(brief.RelPath), http.StatusSeeOther)
}

// handleInbox renders /inbox — the captures + projects + gmail
// summaries surface that used to live at /. Kept its historical
// data-load pattern; only the template name changed (today.html →
// inbox.html) and the brief markdown moved off this page onto /brief.
func (a *app) handleInbox(w http.ResponseWriter, r *http.Request) {
	data := pageData{
		DateLong: time.Now().Format("Monday, January 2, 2006"),
	}

	if brief, err := a.scanner.LatestMorningBrief(); err != nil {
		log.Printf("scan brief: %v", err)
	} else if brief != nil {
		body, err := a.scanner.ReadByRelPath(brief.RelPath)
		if err != nil {
			log.Printf("read brief: %v", err)
		} else {
			html, err := render.Markdown(body.Markdown)
			if err != nil {
				log.Printf("render brief: %v", err)
			} else {
				data.Brief = &briefView{
					Title: body.Title,
					HTML:  enrichBriefHTML(html, a.scanner.SavedReadingURLs()),
					Today: briefToday(body.Markdown),
				}
			}
		}
	}

	// Reading teaser — light-touch counts only; the list itself lives
	// in scheff-reader (/reading redirects there). If either count
	// errors, we surface no teaser rather than a scary count-zero.
	teaser := &readingTeaserView{}
	// Counts match /reading: "today" = added in the last 24h, plus the
	// whole queue so older unread items aren't forgotten.
	if items, err := a.scanner.ListReadingQueue(); err != nil {
		log.Printf("list reading queue: %v", err)
	} else if len(items) > 0 {
		cutoff := time.Now().Add(-24 * time.Hour)
		for _, it := range items {
			if it.AddedAt.After(cutoff) {
				teaser.TodayCount++
			}
		}
		teaser.HasToday = true
		teaser.QueueTotal = len(items)
	}
	if saved, err := a.scanner.ListSavedReading(); err != nil {
		log.Printf("list saved reading: %v", err)
	} else {
		teaser.SavedTotal = len(saved)
	}
	// Only surface a teaser if there's something to point at.
	if teaser.HasToday || teaser.SavedTotal > 0 {
		data.ReadingTeaser = teaser
	}

	var active, parked, done, summaries []listView
	if buckets, err := a.scanner.CaptureBuckets(captureWindowDays); err != nil {
		log.Printf("scan captures: %v", err)
	} else {
		active, parked, done = toListViews(buckets.Active), toListViews(buckets.Parked), toListViews(buckets.Done)
	}
	if sums, err := a.scanner.RecentGmailSummaries(summaryWindowDays); err != nil {
		log.Printf("scan summaries: %v", err)
	} else {
		summaries = toListViews(sums)
	}
	view := inboxViewParam(r.URL.Query().Get("view"))
	q := cleanProjectFilter(r.URL.Query().Get("q"))
	data.Inbox = buildInboxView(active, parked, done, summaries, view, q, time.Now())

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// Typing in the filter replaces the address with the tidy form of
	// the view (a tab click pushes its own).
	switch r.Header.Get("HX-Trigger") {
	case "inbox-filter", "inbox-filter-form":
		w.Header().Set("HX-Replace-Url", inboxHref(view, q))
	}
	if err := a.templates.ExecuteTemplate(w, "inbox.html", data); err != nil {
		log.Printf("execute inbox.html: %v", err)
	}
}

// pickableProjects lists the projects a capture can be linked to:
// active and paused only. Done / archived are hidden; reopen one via
// /project to make it a target again.
func (a *app) pickableProjects() []vault.ProjectMeta {
	projects, err := a.scanner.ListProjects()
	if err != nil {
		log.Printf("list projects: %v", err)
		return nil
	}
	pickable := make([]vault.ProjectMeta, 0, len(projects))
	for _, p := range projects {
		if p.Status == "active" || p.Status == "paused" {
			pickable = append(pickable, p)
		}
	}
	return pickable
}

// validProjectSlug matches the same shape capture_resolve.json
// sanitizes to: lowercase kebab-case alphanumeric, dashes only. We
// double-check at the handler boundary so a forged URL can't sneak
// a traversal sequence past safeJoin even if a future change loosens
// the safeJoin allow-list.
var validProjectSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// handleProject renders the project detail page. The `slug` query
// parameter is validated against `^[a-z0-9-]+$` and the project file
// is read from 04_Projects/<slug>.md. Captures with project_resolved
// equal to the slug are bucketed into Active / Parked / Done — the
// same layout as the inbox, scoped to one project.
func (a *app) handleProject(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("slug")
	if !validProjectSlug.MatchString(slug) {
		http.Error(w, "invalid project slug", http.StatusBadRequest)
		return
	}
	body, err := a.scanner.LoadProject(slug)
	if err != nil {
		log.Printf("load project %q: %v", slug, err)
		http.Error(w, "project not found", http.StatusNotFound)
		return
	}
	if a.coder != nil && isCodingProject(body.FrontMatter) {
		a.renderCodingPage(w, r, slug, body)
		return
	}
	html, err := render.MarkdownForArticle(body.Markdown, slug)
	if err != nil {
		log.Printf("render project: %v", err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	buckets, err := a.scanner.CapturesByProject(slug)
	if err != nil {
		log.Printf("captures by project %q: %v", slug, err)
		// Render the project page anyway — better to show the body than 500.
		buckets = vault.CaptureBuckets{}
	}
	data := struct {
		Slug   string
		Title  string
		Status string
		HTML   template.HTML
		Active []listView
		Parked []listView
		Done   []listView
		// Research is non-nil only for kind: research projects; the
		// template renders the research panel (state, level, budget,
		// directive, seeds) above the body when set.
		Research *vault.ResearchInfo
		// Retry is non-nil when the research is stopped (failed, or
		// parked on its budget): the panel's Run again form.
		Retry *researchRetry
		// Coding marks a kind: coding project: no writer link and no
		// rename (docs/coding-agent.md, "The coding page").
		Coding bool
		// Usage marks a research or coding project: the page loads its
		// Usage section (usage_view.go).
		Usage bool
	}{
		Slug:     slug,
		Title:    body.Title,
		Status:   vault.ProjectStatus(body.FrontMatter),
		HTML:     html,
		Active:   toListViews(buckets.Active),
		Parked:   toListViews(buckets.Parked),
		Done:     toListViews(buckets.Done),
		Research: vault.ResearchFromFrontMatter(body.FrontMatter),
		Coding:   isCodingProject(body.FrontMatter),
	}
	data.Retry = a.retryFor(body, data.Research)
	data.Usage = usageKind(body.FrontMatter) != ""
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := a.templates.ExecuteTemplate(w, "project.html", data); err != nil {
		log.Printf("execute project.html: %v", err)
	}
}

// researchOffNote explains a missing research form. Research needs the
// research network (forager and scheff-runner), which is optional and
// which the demo leaves out because it fetches the live web.
const researchOffNote = "Research isn't set up here: it needs the research network (forager and scheff-runner). See docs/research-network.md."

// researchURLRe pulls http(s) URLs out of the seeds textarea.
var researchURLRe = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)

// handleResearchCreate starts a research project from the Projects
// page form. Validation here is a first pass for good error messages;
// the research_create workflow re-validates everything (defence in
// depth — it is also the entry point the OpenWebUI tool will use).
func (a *app) handleResearchCreate(w http.ResponseWriter, r *http.Request) {
	if a.forwarder.ResearchCreateToken == "" {
		writeFragmentError(w, researchOffNote)
		return
	}
	if err := r.ParseForm(); err != nil {
		writeFragmentError(w, "Bad form.")
		return
	}
	title := strings.TrimSpace(r.PostFormValue("title"))
	request := strings.TrimSpace(r.PostFormValue("request"))
	level := strings.ToLower(strings.TrimSpace(r.PostFormValue("level")))
	budgetRaw := strings.TrimSpace(r.PostFormValue("budget_usd"))
	if title == "" || len(title) > 100 {
		writeFragmentError(w, "Give the research a title (max 100 characters).")
		return
	}
	if len(request) > 8000 {
		writeFragmentError(w, "Request text is too long (max 8000 characters).")
		return
	}
	switch level {
	case "brief", "standard", "deep":
	default:
		level = "standard"
	}
	// An unticked checkbox sends nothing, so absence means "skip review".
	validate := r.PostFormValue("validate") != ""
	payload := map[string]any{"title": title, "request": request, "level": level, "source": "spa", "validate": validate}
	if budgetRaw != "" {
		b, err := strconv.ParseFloat(budgetRaw, 64)
		if err != nil || b <= 0 || b > 100 {
			writeFragmentError(w, "Budget must be a number between 0 and 100 (USD).")
			return
		}
		payload["budget_usd"] = b
	}
	seeds := researchURLRe.FindAllString(r.PostFormValue("seeds"), 20)
	if len(seeds) > 0 {
		payload["seeds"] = seeds
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	resp, err := a.forwarder.ResearchCreate(ctx, payload)
	if err != nil {
		log.Printf("research-create: %v", err)
		writeFragmentError(w, "Could not start research: "+userFacingError(err))
		return
	}
	slug, _ := resp["slug"].(string)
	if !validProjectSlug.MatchString(slug) {
		writeFragmentError(w, "Research was created but the workflow returned no slug; check Projects.")
		return
	}
	w.Header().Set("HX-Trigger", "projects-changed")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<div class="form-result ok">Started <a href="/project?slug=%s">%s</a> — the runner picks it up within a couple of minutes.</div>`,
		template.HTMLEscapeString(slug), template.HTMLEscapeString(title))
}

// handleReport renders /report?slug=X — the research report for a
// kind: research project as a full, readable page, with the toolbar
// and knowledge-collection note a plain /item page doesn't have. The
// report path comes from the project's `report:` front matter, which
// ResearchFromFrontMatter only honours inside 04_Projects/. The raw
// Markdown is embedded for the "Copy as Markdown" button.
func (a *app) handleReport(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("slug")
	if !validProjectSlug.MatchString(slug) {
		http.Error(w, "invalid project slug", http.StatusBadRequest)
		return
	}
	proj, err := a.scanner.ReadByRelPath("04_Projects/" + slug + ".md")
	if err != nil {
		http.Error(w, "project not found", http.StatusNotFound)
		return
	}
	info := vault.ResearchFromFrontMatter(proj.FrontMatter)
	if info == nil || info.ReportPath == "" || !strings.HasPrefix(info.ReportPath, "04_Projects/"+slug+"/research/") {
		http.Error(w, "no report for this project yet", http.StatusNotFound)
		return
	}
	rep, err := a.scanner.ReadByRelPath(info.ReportPath)
	if err != nil {
		http.Error(w, "report file missing", http.StatusNotFound)
		return
	}
	html, err := render.Markdown(rep.Markdown)
	if err != nil {
		log.Printf("render report: %v", err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	data := struct {
		Slug         string
		ProjectTitle string
		Research     *vault.ResearchInfo
		HTML         template.HTML
		Markdown     string
		Generated    string
		Model        string
		Published    bool
	}{
		Slug:         slug,
		ProjectTitle: proj.Title,
		Research:     info,
		HTML:         html,
		Markdown:     rep.Markdown,
		Generated:    fmt.Sprint(rep.FrontMatter["generated"]),
		Model:        fmt.Sprint(rep.FrontMatter["model"]),
		Published:    proj.FrontMatter["openwebui_file_id"] != nil && fmt.Sprint(proj.FrontMatter["openwebui_file_id"]) != "",
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := a.templates.ExecuteTemplate(w, "report.html", data); err != nil {
		log.Printf("execute report.html: %v", err)
	}
}

// firstClauseOf extracts the leading clause of an error string up to
// the first ':' so we surface useful info to the operator without
// bouncing internal-path detail back to the browser.
func firstClauseOf(s string) string {
	if i := strings.IndexByte(s, ':'); i > 0 {
		return s[:i]
	}
	if len(s) > 80 {
		return s[:80]
	}
	return s
}

// userFacingError renders an error from the forwarder into text the
// SPA can safely show in a toast. When the error is a
// *webhook.UpstreamError (n8n returned a non-2xx and we captured the
// body), we surface the extracted message verbatim — that's usually
// the exact string a Code node threw, which is what the operator
// actually needs to see (e.g. "HTTP 403 GET https://darkreading.com/…").
// Anything else falls back to firstClauseOf so pre-network / transport
// errors don't leak stack detail.
func userFacingError(err error) string {
	if err == nil {
		return ""
	}
	var ue *webhook.UpstreamError
	if errors.As(err, &ue) {
		if ue.Message != "" {
			return ue.Message
		}
		return fmt.Sprintf("upstream returned HTTP %d (empty body)", ue.StatusCode)
	}
	return firstClauseOf(err.Error())
}

// handleIndexCount returns the current Qdrant point count as JSON.
// Polled by the Search page during a reindex so the operator sees the
// number rise as documents get embedded, instead of staring at an
// indeterminate spinner. Also called on initial page load if we want
// to refresh without a full reload.
//
// Errors resolve to count=0 with an error field so the client can
// distinguish "empty" from "unreachable" without HTTP-status parsing.
func (a *app) handleIndexCount(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	count, err := a.qdrant.PointsCount(ctx)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		_, _ = fmt.Fprintf(w, `{"count":0,"error":%q}`, err.Error())
		return
	}
	_, _ = fmt.Fprintf(w, `{"count":%d}`, count)
}

// readingTeaserView is what handleToday needs to render the Inbox's
// compact "Reading — N today · N saved →" one-liner. Both counts
// come from a light-touch scan (no full digest parse) — see
// handleToday for the fast path.
type readingTeaserView struct {
	TodayCount int  // queue items added in the last 24h
	QueueTotal int  // everything in the reading queue
	SavedTotal int  // total saved-bucket items
	HasToday   bool // false when there is no digest today
}

// handleSearchPage renders /search — the semantic search surface.
// The initial GET carries no data (empty results); the operator types
// a query and posts to /api/search which returns rendered result HTML
// via htmx.
func (a *app) handleSearchPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")

	// Show the current index size in the page header so the operator
	// can see the collection is populated. Best-effort; if Qdrant is
	// unreachable or the collection is missing, show "index empty".
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	count, err := a.qdrant.PointsCount(ctx)
	if err != nil {
		log.Printf("qdrant count: %v", err)
		count = 0
	}

	data := struct {
		IndexCount int
	}{IndexCount: count}

	if err := a.templates.ExecuteTemplate(w, "search.html", data); err != nil {
		log.Printf("execute search.html: %v", err)
	}
}

// searchHit is what the template renders per result row. Mirrors
// qdrant.Hit but pre-formats a few fields for display.
type searchHit struct {
	RelPath      string
	Href         string // where clicking the result navigates
	Title        string
	Excerpt      string
	Kind         string
	Category     string
	ProjectSlug  string
	RelativeTime string
	Score        int // 0-100 for display
}

// handleSearch runs a semantic search against the vault index. The
// browser POSTs (form-encoded):
//
//	q       the operator's natural-language query
//	limit   optional int, defaults to 20
//
// Returns rendered HTML for the results list (htmx-swaps into the
// results container). Empty query returns an empty fragment.
func (a *app) handleSearch(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	q := strings.TrimSpace(r.PostFormValue("q"))
	if q == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		return
	}
	if len(q) > 2000 {
		writeFragmentError(w, "Query too long (max 2000 chars).")
		return
	}

	limit := 20
	if v := r.PostFormValue("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	// Short-circuit on empty index — friendlier than surfacing a
	// "collection not found" or an empty result list.
	count, err := a.qdrant.PointsCount(ctx)
	if err != nil {
		log.Printf("search: qdrant count: %v", err)
		writeFragmentError(w, "Vector index is unreachable. Is Qdrant running?")
		return
	}
	if count == 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w,
			`<p class="search-empty">The vault index is empty. Click <strong>Re-index vault</strong> above to populate it.</p>`)
		return
	}

	vectors, err := a.embedder.Embed(ctx, a.embedModel, []string{q})
	if err != nil {
		log.Printf("search: embed: %v", err)
		writeFragmentError(w, "Embedding failed. Check LiteLLM's openai-embed alias.")
		return
	}
	if len(vectors) != 1 || len(vectors[0]) == 0 {
		writeFragmentError(w, "Empty embedding returned.")
		return
	}

	hits, err := a.qdrant.Search(ctx, vectors[0], limit)
	if err != nil {
		log.Printf("search: qdrant: %v", err)
		writeFragmentError(w, "Search failed. Check Qdrant is healthy.")
		return
	}

	out := make([]searchHit, 0, len(hits))
	for _, h := range hits {
		out = append(out, searchHit{
			RelPath:      h.RelPath,
			Href:         hrefForHit(h),
			Title:        h.Title,
			Excerpt:      h.Excerpt,
			Kind:         h.Kind,
			Category:     h.Category,
			ProjectSlug:  h.ProjectSlug,
			RelativeTime: relativeTime(h.MTime),
			Score:        int(h.Score*100 + 0.5),
		})
	}

	data := struct {
		Query string
		Hits  []searchHit
	}{Query: q, Hits: out}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.templates.ExecuteTemplate(w, "search-results", data); err != nil {
		log.Printf("execute search-results: %v", err)
	}
}

// hrefForHit maps a semantic search result to the right detail page:
// captures → the /item detail panel, projects → project page,
// briefs / references / daily → the /item detail panel.
func hrefForHit(h qdrant.Hit) string {
	if h.Kind == "project" && h.ProjectSlug != "" {
		return "/project?slug=" + url.QueryEscape(h.ProjectSlug)
	}
	return "/item?path=" + url.QueryEscape(h.RelPath)
}

// handleReindexVault fires the vault-reindex workflow. Used by the
// "Re-index vault" button on the Search page for on-demand refresh
// between the nightly scheduled runs. The workflow itself is idempotent
// and safe to trigger multiple times.
func (a *app) handleReindexVault(w http.ResponseWriter, r *http.Request) {
	// Long deadline — walking + embedding a large vault can take
	// minutes. The workflow's own executionTimeout is 600s; give it
	// the full budget here too.
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()

	result, err := a.forwarder.ReindexVault(ctx)
	if err != nil {
		log.Printf("forward reindex-vault: %v", err)
		writeFragmentError(w, "Reindex failed. Is the vault-reindex workflow imported and active in n8n?")
		return
	}

	var msg string
	if v, ok := result["indexed"]; ok {
		switch n := v.(type) {
		case float64:
			msg = fmt.Sprintf("Re-indexed <strong>%d</strong> item%s. Fresh search results should be available now.", int(n), plural(int(n)))
		case int:
			msg = fmt.Sprintf("Re-indexed <strong>%d</strong> item%s. Fresh search results should be available now.", n, plural(n))
		}
	}
	if msg == "" {
		msg = "Re-index complete."
	}
	writeFragmentOK(w, msg)
}

// handleHelp renders /help — a one-screen reference of the key
// concepts (capture lifecycle, project lifecycle, status meanings,
// Log-split rule) with links into the canonical README on GitHub.
// Static template; no data needed beyond what's baked into the file.
func (a *app) handleHelp(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := a.templates.ExecuteTemplate(w, "help.html", nil); err != nil {
		log.Printf("execute help.html: %v", err)
	}
}

// handleItem serves the detail view (htmx target). The `path` query
// parameter is validated by vault.ReadByRelPath — directory-traversal
// attempts and non-allowlisted folders are rejected there.
func (a *app) handleItem(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	if rel == "" {
		http.Error(w, "missing path", http.StatusBadRequest)
		return
	}
	body, err := a.scanner.ReadByRelPath(rel)
	if err != nil {
		// Don't echo back the user-supplied path in the error message —
		// avoids reflected-XSS surface if a caller smuggles HTML.
		log.Printf("read item %q: %v", filepath.Base(rel), err)
		http.Error(w, "item not found", http.StatusNotFound)
		return
	}
	html, err := render.Markdown(body.Markdown)
	if err != nil {
		log.Printf("render item: %v", err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "HX-Request")
	// htmx (the inbox and project detail modals) gets the fragment; a
	// direct visit (the dashboard's Focus rows, /brief) gets a full page.
	if r.Header.Get("HX-Request") != "true" {
		section, backLabel, backHref := itemSection(rel)
		if err := a.templates.ExecuteTemplate(w, "item_page.html", struct {
			Title, RelPath, Section, BackLabel, BackHref string
			HTML                                         template.HTML
		}{body.Title, rel, section, backLabel, backHref, html}); err != nil {
			log.Printf("execute item_page.html: %v", err)
		}
		return
	}
	// A capture gets its controls in the window: status, and the
	// project it belongs to (or the ways to give it one).
	var capture *rowView
	if strings.HasPrefix(rel, "00_Inbox/") {
		if it, err := a.scanner.ItemByRelPath(rel); err != nil {
			log.Printf("capture for window %q: %v", filepath.Base(rel), err)
		} else {
			capture = &rowView{listView: toListViews([]vault.Item{*it})[0], Projects: a.pickableProjects()}
			capture.Target = "#detail-actions"
		}
	}
	if err := a.templates.ExecuteTemplate(w, "item.html", struct {
		Title       string
		FrontMatter map[string]any
		HTML        template.HTML
		Capture     *rowView
	}{
		Title:       body.Title,
		FrontMatter: body.FrontMatter,
		HTML:        html,
		Capture:     capture,
	}); err != nil {
		log.Printf("execute item.html: %v", err)
	}
}

// itemSection maps a vault path to the nav section a full /item page
// belongs to, and the breadcrumb that leads back to it.
func itemSection(rel string) (section, backLabel, backHref string) {
	switch strings.SplitN(filepath.ToSlash(rel), "/", 2)[0] {
	case "00_Inbox":
		return "inbox", "Inbox", "/inbox"
	case "04_Projects":
		return "projects", "Projects", "/projects"
	default:
		return "dashboard", "Dashboard", "/"
	}
}

// handleCapture proxies a form submit to the n8n capture webhook.
// The browser POSTs `text` (form-encoded); the SPA attaches the
// server-side shared-secret token and re-issues the request to n8n.
// On success returns a small htmx-friendly HTML fragment.
//
// The frontend will replace the form's hx-target with this response.
// A success response includes `<meta http-equiv="refresh"...>` so the
// page reloads after a couple of seconds to surface the new capture
// in the list.
func (a *app) handleCapture(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	text := strings.TrimSpace(r.PostFormValue("text"))
	if text == "" {
		writeFragmentError(w, "Capture text was empty.")
		return
	}
	// Defensive length cap. The capture workflow truncates anyway,
	// but bounding it here keeps a runaway client from filling memory.
	const maxLen = 4000
	if len(text) > maxLen {
		text = text[:maxLen]
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	resp, err := a.forwarder.Capture(ctx, text)
	if err != nil {
		log.Printf("forward capture: %v", err)
		writeFragmentError(w, "n8n rejected the capture. Check workflow is active.")
		return
	}

	category, _ := resp["category"].(string)
	filename, _ := resp["filename"].(string)
	// The inbox refreshes its Active list on this event; the message
	// stays under the capture box.
	w.Header().Set("HX-Trigger", "captures-changed")
	writeFragmentOK(w,
		fmt.Sprintf("Captured as <em>%s</em> → <code>%s</code>",
			templateEscape(category), templateEscape(filename)))
}

// handleResolveCapture proxies a project-suggestion banner action to
// the n8n capture-resolve webhook. The browser POSTs (form-encoded):
//
//	capture_path  vault-relative path of the capture being resolved
//	action        confirm | change | new | reject
//	slug          required for confirm/change/new (kebab-case)
//	description   optional, only used for action=new
//
// We do light validation here so that obviously wrong requests don't
// even hit n8n. The workflow re-validates everything authoritatively.
func (a *app) handleResolveCapture(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	capturePath := strings.TrimSpace(r.PostFormValue("capture_path"))
	action := strings.ToLower(strings.TrimSpace(r.PostFormValue("action")))
	slug := strings.TrimSpace(r.PostFormValue("slug"))
	description := strings.TrimSpace(r.PostFormValue("description"))

	if capturePath == "" {
		writeRowError(w, "resolve-result", "Missing capture path.")
		return
	}
	switch action {
	case "confirm", "change", "new", "reject":
	default:
		writeRowError(w, "resolve-result", "Unknown action.")
		return
	}
	if action != "reject" && slug == "" {
		writeRowError(w, "resolve-result", "Pick a project slug first.")
		return
	}
	// Defensive caps — workflow truncates description anyway.
	const maxDesc = 200
	if len(description) > maxDesc {
		description = description[:maxDesc]
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	if _, err := a.forwarder.ResolveCapture(ctx, capturePath, action, slug, description); err != nil {
		log.Printf("forward resolve-capture: %v", err)
		writeRowError(w, "resolve-result", "n8n rejected the resolve. Check workflow is active.")
		return
	}

	var msg string
	switch action {
	case "confirm":
		msg = fmt.Sprintf("Linked to project <code>%s</code>.", templateEscape(slug))
	case "change":
		msg = fmt.Sprintf("Linked to project <code>%s</code>.", templateEscape(slug))
	case "new":
		msg = fmt.Sprintf("Created project <code>%s</code> and linked.", templateEscape(slug))
	case "reject":
		msg = "Capture marked unfiled."
	}
	a.writeCaptureRow(w, r.PostFormValue("row"), capturePath, msg, "resolve-result")
}

// handleUpdateCapture proxies a status / due / priority change to the
// n8n capture-update webhook. The browser POSTs (form-encoded):
//
//	capture_path  vault-relative path of the capture being updated
//	status        optional: one of open|done|deferred|future|tbd
//	due           optional: YYYY-MM-DD, or "null" to clear
//	priority      optional: high|med|low, or "null" to clear
//
// At least one of status/due/priority must be provided. Light
// validation here keeps obviously-wrong requests off n8n; the
// workflow re-validates authoritatively.
func (a *app) handleUpdateCapture(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	capturePath := strings.TrimSpace(r.PostFormValue("capture_path"))
	status := strings.ToLower(strings.TrimSpace(r.PostFormValue("status")))
	due := strings.TrimSpace(r.PostFormValue("due"))
	priority := strings.ToLower(strings.TrimSpace(r.PostFormValue("priority")))

	if capturePath == "" {
		writeRowError(w, "status-result", "Missing capture path.")
		return
	}
	if status == "" && due == "" && priority == "" {
		writeRowError(w, "status-result", "Nothing to update.")
		return
	}
	if status != "" {
		switch status {
		case "open", "done", "deferred", "future", "tbd":
		default:
			writeRowError(w, "status-result", "Unknown status.")
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	if _, err := a.forwarder.UpdateCapture(ctx, capturePath, status, due, priority); err != nil {
		log.Printf("forward update-capture: %v", err)
		writeRowError(w, "status-result", "n8n rejected the update. Check workflow is active.")
		return
	}

	var msg string
	switch {
	case status != "":
		msg = fmt.Sprintf("Status: <strong>%s</strong>.", templateEscape(status))
	case due != "":
		msg = "Due updated."
	case priority != "":
		msg = "Priority updated."
	}
	a.writeCaptureRow(w, r.PostFormValue("row"), capturePath, msg, "status-result")
}

// handleUpdateProject proxies a project status change to the n8n
// project-update webhook. The browser POSTs (form-encoded):
//
//	slug     kebab-case project slug
//	status   one of active|done|paused|archived
//
// Status is the orchestrator's (contracts §1). Body edits moved to
// scheff-writer in P2d, so a `body` field is refused rather than
// forwarded. The workflow re-validates authoritatively.
func (a *app) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	slug := strings.TrimSpace(r.PostFormValue("slug"))
	status := strings.ToLower(strings.TrimSpace(r.PostFormValue("status")))

	if !validProjectSlug.MatchString(slug) {
		writeRowError(w, "status-result", "Invalid project slug.")
		return
	}
	if r.PostForm.Has("body") {
		writeRowError(w, "status-result", "Project bodies are edited in the writer now.")
		return
	}
	switch status {
	case "active", "done", "paused", "archived":
	case "":
		writeRowError(w, "status-result", "Nothing to update.")
		return
	default:
		writeRowError(w, "status-result", "Unknown status.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if _, err := a.forwarder.UpdateProject(ctx, slug, status, ""); err != nil {
		log.Printf("forward update-project: %v", err)
		writeRowError(w, "status-result", "n8n rejected the update. Check workflow is active.")
		return
	}
	note := fmt.Sprintf("Project status: <strong>%s</strong>.", templateEscape(status))
	if body, err := a.scanner.LoadProject(slug); err == nil {
		status = vault.ProjectStatus(body.FrontMatter)
	} else {
		log.Printf("reload project %q: %v", slug, err)
	}
	a.writeFragmentTemplate(w, "project-status", map[string]any{
		"Slug": slug, "Status": status, "Note": template.HTML(note),
	}, "status-result")
}

// isCodingProject reports a kind: coding project: a task for the coding
// agent, whose request is the record of what ran and whose slug names
// the agent's branch (coder/<slug>). It is neither edited in the writer
// nor renamed (docs/coding-agent.md, "The coding page").
func isCodingProject(fm map[string]any) bool { return vault.ProjectKind(fm) == "coding" }

// handleArticleRedirect sends the old /article?slug=… editor URL to the
// same piece in scheff-writer, so bookmarks keep working. The slug is
// validated before it goes into the Location header.
func handleArticleRedirect(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("slug")
	if !validProjectSlug.MatchString(slug) {
		http.Error(w, "invalid project slug", http.StatusBadRequest)
		return
	}
	if writerBase() == "" {
		http.Error(w, "The writing surface moved to scheff-writer, but SCHEFF_WRITER_URL is not set on this dashboard.", http.StatusNotFound)
		return
	}
	http.Redirect(w, r, writerBase()+"/article?slug="+url.QueryEscape(slug), http.StatusFound)
}

// handleRenameProject proxies an atomic project slug rename to the
// n8n project-rename webhook. The browser POSTs (form-encoded):
//
//	old_slug  the current project slug
//	new_slug  the target slug (kebab-case, ≤40 chars)
//
// The workflow performs the full atomic rename (project file, revisions
// dir, capture references in 00_Inbox + 99_Archive) and returns
// captures_updated counts.
//
// On success the fragment redirects the browser to /project?slug=<new>
// so the operator lands on the renamed project's page (the old URL
// would 404 since the file has moved).
func (a *app) handleRenameProject(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	oldSlug := strings.TrimSpace(r.PostFormValue("old_slug"))
	newSlug := strings.TrimSpace(r.PostFormValue("new_slug"))

	if !validProjectSlug.MatchString(oldSlug) {
		writeFragmentError(w, "Invalid current slug.")
		return
	}
	if !validProjectSlug.MatchString(newSlug) {
		writeFragmentError(w, "New slug must be kebab-case alphanumeric, max 40 chars.")
		return
	}
	if oldSlug == newSlug {
		writeFragmentError(w, "New slug is the same as the current slug.")
		return
	}
	// The page hides Rename slug for a coding task; the endpoint refuses
	// it too, so a hand-made request can't cut a project from its branch.
	if body, err := a.scanner.LoadProject(oldSlug); err == nil && isCodingProject(body.FrontMatter) {
		writeFragmentError(w, "A coding task can't be renamed: its name is tied to the agent's branch (coder/"+oldSlug+") and its run.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	result, err := a.forwarder.RenameProject(ctx, oldSlug, newSlug)
	if err != nil {
		log.Printf("forward rename-project: %v", err)
		writeFragmentError(w, "n8n rejected the rename. Check workflow is active and target slug isn't taken.")
		return
	}

	// Extract counts for the success message; fall back gracefully
	// if the workflow's shape ever changes.
	var updatedNote string
	if v, ok := result["captures_updated"]; ok {
		switch n := v.(type) {
		case float64:
			if n > 0 {
				updatedNote = fmt.Sprintf(" %d capture reference%s rewritten.", int(n), plural(int(n)))
			}
		case int:
			if n > 0 {
				updatedNote = fmt.Sprintf(" %d capture reference%s rewritten.", n, plural(n))
			}
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w,
		`<div class="form-result ok">Renamed to <strong>%s</strong>.%s Redirecting…</div>
<script>setTimeout(function(){ window.location.assign('/project?slug=%s'); }, 1500);</script>`,
		templateEscape(newSlug), updatedNote, templateEscape(newSlug))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// handleRefreshBrief triggers a fresh morning-brief run. The workflow
// takes 10-20 seconds (LLM call) and has written the brief when it
// answers; the brief-refreshed event tells the inbox and the
// dashboard to fetch their brief sections again.
func (a *app) handleRefreshBrief(w http.ResponseWriter, r *http.Request) {
	// hours window stays at 24 for now. Future: accept a query param.
	const hours = 24

	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	resp, err := a.forwarder.RefreshMorningBrief(ctx, hours)
	if err != nil {
		log.Printf("forward refresh-brief: %v", err)
		writeFragmentError(w, "n8n rejected the refresh. Check workflow is active.")
		return
	}
	filename, _ := resp["filename"].(string)
	w.Header().Set("HX-Trigger", "brief-refreshed")
	writeFragmentOK(w,
		fmt.Sprintf("New brief: <code>%s</code>",
			templateEscape(filename)))
}

// Attachment upload / serve endpoints. Two paths:
//
//   POST /api/upload-attachment  — multipart form with slug + image;
//     validates size + MIME + magic bytes, base64-encodes, forwards to
//     the workflow which writes the file to
//     04_Projects/<slug>/attachments/<timestamp>-<hexrand>.<ext>.
//     Returns JSON { filename: "..." } which the paste handler
//     inserts as `![](attachments/<filename>)` at the cursor.
//
//   GET /api/attachment?slug=X&name=Y  — reads the file back from
//     the vault (via vault.LoadAttachment which enforces the same
//     name-shape regex the workflow does) and serves it with a
//     stable extension-inferred Content-Type. Used by the preview
//     renderer via the URL-rewrite in render.MarkdownForArticle.

// handleAttachment serves an attachment file back to the browser so
// the live preview's <img src="/api/attachment?slug=X&name=Y"> tags
// resolve. Read-only — no write path exists here.
func (a *app) handleAttachment(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("slug")
	if !validProjectSlug.MatchString(slug) {
		http.Error(w, "invalid project slug", http.StatusBadRequest)
		return
	}
	name := r.URL.Query().Get("name")
	// vault.LoadAttachment enforces the same name shape the workflow
	// does — no path traversal past it.
	data, contentType, err := a.scanner.LoadAttachment(slug, name)
	if err != nil {
		log.Printf("attachment %q/%q: %v", slug, filepath.Base(name), err)
		http.Error(w, "attachment not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

// writeFragmentOK writes a small success fragment that triggers a
// client-side reload after `reloadSec` seconds. Pass reloadSec <= 0
// to skip the reload (used by the article surface so a save mid-edit
// doesn't blow away the operator's cursor and scroll position).
func writeFragmentOK(w http.ResponseWriter, html string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<div class="form-result ok">%s</div>`, html)
}

// writeRowError answers a failed row action. The form targets its
// whole row, so the response is re-aimed at the result slot next to
// the control (resultClass): the row stays as it was and the message
// lands where the operator tapped.
func writeRowError(w http.ResponseWriter, resultClass, msg string) {
	w.Header().Set("HX-Retarget", "next ."+resultClass)
	w.Header().Set("HX-Reswap", "innerHTML")
	writeFragmentError(w, msg)
}

// writeCaptureRow answers a successful capture action with the
// capture's row, re-read from the vault (the workflow has written the
// change by the time it answers), so it swaps in place: same spot in
// the list, new state, note in its result slot. row picks the
// answer: project (a project page's row), window (the detail window's
// controls plus the inbox row out of band), or anything else for an
// inbox row (one line, no controls).
func (a *app) writeCaptureRow(w http.ResponseWriter, row, relPath, note, resultClass string) {
	it, err := a.scanner.ItemByRelPath(relPath)
	if err != nil {
		// The change went through; only the redraw failed.
		log.Printf("reload capture row: %v", err)
		w.Header().Set("HX-Retarget", "next ."+resultClass)
		w.Header().Set("HX-Reswap", "innerHTML")
		writeFragmentOK(w, note)
		return
	}
	lv := toListViews([]vault.Item{*it})[0]
	lv.Note = template.HTML(note) //nolint:gosec // note is built from templateEscape'd values
	switch row {
	case "window":
		// From the detail window: its controls again (the note in
		// them), then the inbox row for the list behind, out of band.
		lv.Target, lv.OOB = "#detail-actions", true
		var buf bytes.Buffer
		if err := a.templates.ExecuteTemplate(&buf, "capture-window-controls", rowView{listView: lv, Projects: a.pickableProjects()}); err != nil {
			log.Printf("execute capture-window-controls: %v", err)
			writeRowError(w, resultClass, "Saved, but the page couldn't redraw it. Reload to see it.")
			return
		}
		if err := a.templates.ExecuteTemplate(&buf, "inbox-row", toInboxRow(lv, captureState(lv.FrontMatter))); err != nil {
			log.Printf("execute inbox-row: %v", err)
			writeRowError(w, resultClass, "Saved, but the page couldn't redraw it. Reload to see it.")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(buf.Bytes())
	case "project":
		a.writeFragmentTemplate(w, "project-capture-row", lv, resultClass)
	default:
		// The inbox's rows (active, bucket): one line, no controls.
		a.writeFragmentTemplate(w, "inbox-row", toInboxRow(lv, captureState(lv.FrontMatter)), resultClass)
	}
}

// writeFragmentTemplate renders one {{define}} as the response. If
// rendering fails, the operator gets a message at the control instead
// of half a row.
func (a *app) writeFragmentTemplate(w http.ResponseWriter, name string, data any, resultClass string) {
	var buf bytes.Buffer
	if err := a.templates.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("execute %s: %v", name, err)
		writeRowError(w, resultClass, "Saved, but the page couldn't redraw it. Reload to see it.")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

func writeFragmentError(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK) // keep htmx happy; surface via class
	_, _ = fmt.Fprintf(w, `<div class="form-result err">%s</div>`,
		templateEscape(msg))
}

// templateEscape is the same escape Go's html/template uses for
// untrusted text inside element content. We use it explicitly when
// composing fragment HTML by hand.
func templateEscape(s string) string {
	return template.HTMLEscapeString(s)
}

// briefAnchorRe matches an <a href="URL">TEXT</a> in the brief HTML.
// Group 1 is the href value, group 2 is the anchor's inner text.
// Non-greedy on both so back-to-back links don't collapse. Anchored
// on the closing </a> so a naked href="..." inside another tag can't
// match.
var briefAnchorRe = regexp.MustCompile(`(?s)<a\s+href="([^"]+)"[^>]*>(.*?)</a>`)

// enrichBriefHTML decorates already-persisted anchors in a rendered
// morning-brief with a "Saved" pill so the operator sees at a glance
// which links live in the 07_Reading/saved/ bucket vs. which are
// still ephemeral to today's brief. Called on every Today-page
// render — cheap (regex over the brief body, saved set built once).
//
// Href comparison uses html.UnescapeString-style logic on & → &amp;
// only, since that's the sole entity Go's markdown pipeline emits
// inside href values.
func enrichBriefHTML(html template.HTML, saved map[string]bool) template.HTML {
	if len(saved) == 0 || html == "" {
		return html
	}
	out := briefAnchorRe.ReplaceAllStringFunc(string(html), func(match string) string {
		m := briefAnchorRe.FindStringSubmatch(match)
		if m == nil {
			return match
		}
		href := strings.ReplaceAll(m[1], "&amp;", "&")
		if !saved[href] {
			return match
		}
		return match + ` <span class="brief-saved-pill" title="Already in your Reading Saved bucket">saved</span>`
	})
	return template.HTML(out)
}

// toListViews preserves caller-supplied order. CaptureBuckets sorts
// Active by due/priority and Done by done_at; mtime ordering for
// other lists comes from vault.Scanner.list() upstream.
func toListViews(items []vault.Item) []listView {
	out := make([]listView, 0, len(items))
	for _, it := range items {
		out = append(out, listView{
			RelPath:      it.RelPath,
			Title:        it.Title,
			Excerpt:      it.Excerpt,
			FrontMatter:  it.FrontMatter,
			RelativeTime: relativeTime(it.ModTime),
			MTime:        it.ModTime,
			MTimeISO:     it.ModTime.UTC().Format(time.RFC3339),
		})
	}
	return out
}

// relativeTime renders an mtime as a short human-friendly age.
func relativeTime(t time.Time) string {
	d := time.Since(t)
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
	default:
		return t.Format("Jan 2")
	}
}

// templateFuncs is the function map handed to html/template.
var templateFuncs = template.FuncMap{
	// openWebUIURL returns the base URL of the sibling OpenWebUI chat
	// surface on the tailnet, or "" if unset. Templates use it to
	// conditionally render the cross-app "Chat ↗" nav link.
	"openWebUIURL": func() string { return openWebUIURL },
	// writerURL is the scheff-writer base URL (no trailing slash), or
	// "" when SCHEFF_WRITER_URL is unset.
	"writerURL": writerBase,
	// add — integer addition. Used on the dashboard's focus list to
	// render 1-based rank numbers over a 0-based range index
	// ({{add $i 1}}).
	"add": func(a, b int) int { return a + b },
	// activeRow pairs an Active inbox row with the projects its link
	// pickers offer ({{template "active-row" (activeRow . $.Projects)}}).
	"activeRow": func(lv listView, projects []vault.ProjectMeta) rowView {
		return rowView{listView: lv, Projects: projects}
	},
	// rowID is a capture row's stable id ({{rowID .RelPath}}).
	"rowID": captureRowID,
	// noteParts splits a note from the coding service into its words
	// and the pages on GitHub it names, for the "note-words" template.
	"noteParts": noteParts,
	// dict builds a map from alternating key/value args so we can pass
	// keyword-style params into sub-templates ({{template "x" (dict
	// "Label" "Active" "Items" .Active)}}). Standard html/template
	// has no equivalent — this is the smallest possible replacement.
	"dict": func(args ...any) (map[string]any, error) {
		if len(args)%2 != 0 {
			return nil, fmt.Errorf("dict: odd number of args")
		}
		m := make(map[string]any, len(args)/2)
		for i := 0; i < len(args); i += 2 {
			k, ok := args[i].(string)
			if !ok {
				return nil, fmt.Errorf("dict: key %d is not a string", i)
			}
			m[k] = args[i+1]
		}
		return m, nil
	},
	// fmField pulls a value from a front-matter map. Returns "" when
	// missing — keeps templates terse without ugly index-or-default
	// chains.
	"fmField": func(fm map[string]any, key string) string {
		if v, ok := fm[key]; ok {
			if v == nil {
				return ""
			}
			return fmt.Sprintf("%v", v)
		}
		return ""
	},
	// status, due, priority — pull the task-state fields out of front
	// matter, defaulting to safe values when missing so legacy captures
	// (created before the schema existed) render sensibly.
	"status":        vault.CaptureStatus,
	"due":           vault.CaptureDue,
	"priority":      vault.CapturePriority,
	"project":       vault.CaptureProject,
	"projectStatus": vault.ProjectStatus,
	// dueLabel renders a due-date string as a short human label
	// ("Today", "Tomorrow", "Overdue 2d", "May 22") so the badge stays
	// scannable. Returns "" if the date is missing or unparseable.
	"dueLabel":     dueLabel,
	"dueClass":     dueClass,
	"needsResolve": captureNeedsResolve,
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func dueLabel(date string) string {
	if date == "" {
		return ""
	}
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	days := int(t.Sub(today).Hours() / 24)
	switch {
	case days < 0:
		return fmt.Sprintf("Overdue %dd", -days)
	case days == 0:
		return "Today"
	case days == 1:
		return "Tomorrow"
	case days < 7:
		return t.Format("Mon")
	default:
		return t.Format("Jan 2")
	}
}

// dueClass returns a CSS modifier class for due-date badges so
// overdue/today/soon items get different colors without inline
// styles.
func dueClass(date string) string {
	if date == "" {
		return ""
	}
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return ""
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	days := int(t.Sub(today).Hours() / 24)
	switch {
	case days < 0:
		return "overdue"
	case days == 0:
		return "today"
	case days <= 3:
		return "soon"
	default:
		return "later"
	}
}
