// Package vault reads Scheff's on-disk Markdown vault.
//
// The vault layout is fixed by the rest of the project:
//
//	<root>/00_Inbox/                       — capture notes (one .md per capture)
//	<root>/04_Projects/<slug>.md           — project files (article body lives here)
//	<root>/04_Projects/<slug>/sources/     — per-article research sources, one .md each
//	<root>/05_Briefs/                      — gmail summaries + morning briefs
//	<root>/06_Reference/                   — long-lived reference (profile, tone, contacts, feeds)
//	<root>/_templates/                     — Obsidian templates (skipped by the SPA)
//
// This package never writes to the vault. The directory is mounted
// read-only in the SPA container as a defense in depth. All writes
// route through n8n workflows (capture, capture_resolve, project_update,
// source_ingest, etc.) which mount the vault read-write.
package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/adrg/frontmatter"
)

// Item is a single Markdown file in the vault.
type Item struct {
	// RelPath is the path relative to the vault root, using forward
	// slashes. Suitable for use as a URL parameter (after validation
	// in ReadByRelPath, which is the only safe way to read it back).
	RelPath string

	// AbsPath is the absolute filesystem path. Set when scanning;
	// useful for the handler that reads the body.
	AbsPath string

	// Title is the document's H1 if found, otherwise the filename stem.
	Title string

	// Excerpt is a short single-line preview of the body — first
	// non-empty, non-heading, non-email-header line, capped at 120
	// chars. Empty when the body has nothing to show. Used as the
	// secondary text under the title on inbox / project cards so
	// the operator can scan content without opening each item.
	Excerpt string

	// ModTime is the file's mtime — used to sort by recency.
	ModTime time.Time

	// FrontMatter holds the parsed YAML front matter as a generic
	// map. The schema differs per file kind (capture / gmail summary /
	// morning brief) so the SPA inspects fields it knows by name and
	// ignores the rest.
	FrontMatter map[string]any
}

// Body is an Item plus its Markdown body (everything after the front
// matter). The body is only loaded when the operator asks to view the
// item; the list views work off front matter alone.
type Body struct {
	Item
	Markdown string
}

// Scanner reads the vault at the given root directory.
type Scanner struct {
	Root string
}

// New returns a Scanner rooted at the given absolute path.
func New(root string) *Scanner {
	return &Scanner{Root: root}
}

// LatestMorningBrief returns the most recent *-morning-brief.md in
// 05_Briefs/, or nil + nil error if none exists yet.
func (s *Scanner) LatestMorningBrief() (*Item, error) {
	items, err := s.list("05_Briefs", "-morning-brief.md", 0)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil //nolint:nilnil // legitimate "no data yet" signal
	}
	// list() returns newest first.
	return &items[0], nil
}

// RecentCaptures lists capture notes in 00_Inbox/ touched in the last
// `days` days. Returns newest first. Always returns a non-nil slice
// (possibly empty).
func (s *Scanner) RecentCaptures(days int) ([]Item, error) {
	cutoff := time.Now().AddDate(0, 0, -days)
	all, err := s.list("00_Inbox", ".md", 0)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, it := range all {
		if it.ModTime.After(cutoff) {
			out = append(out, it)
		}
	}
	return out, nil
}

// CaptureBuckets splits the capture list into the three status groups
// the SPA renders as separate sections.
//
//	Active: status is "open" or missing (the default)
//	Parked: status in {deferred, future, tbd}
//	Done:   status is "done"
//
// Active is sorted by due date ascending (null-last), then by priority
// descending (null-last), then by mtime descending. The intent is
// "what should I be looking at" — overdue first, then urgent unscheduled,
// then everything else newest-first.
//
// Done is sorted by done_at descending (falling back to mtime when
// done_at is missing), so the most recently completed work shows
// first.
//
// Parked is sorted by mtime descending — they're set-aside items and
// the only useful ordering is "recently parked first".
type CaptureBuckets struct {
	Active []Item
	Parked []Item
	Done   []Item
}

// CaptureBuckets returns Active/Parked/Done buckets over the captures
// in 00_Inbox/, each sorted as documented above.
//
// doneWindowDays gates ONLY the Done bucket — captures with status=done
// older than this many days are omitted from the dashboard so the
// "recently completed" list stays scannable. Active and Parked buckets
// intentionally have NO time filter: outstanding work is outstanding
// regardless of age, and a capture the operator explicitly parked as
// "future" or "deferred" is exactly the kind of thing they need to
// keep seeing to eventually act on. Pre-2026-07-06 the window applied
// to all three buckets, which silently hid legitimate open work older
// than a week — a real friction the operator flagged when their inbox
// shrunk to two visible items despite months of captures on disk.
func (s *Scanner) CaptureBuckets(doneWindowDays int) (CaptureBuckets, error) {
	all, err := s.list("00_Inbox", ".md", 0)
	if err != nil {
		return CaptureBuckets{}, err
	}
	doneCutoff := time.Now().AddDate(0, 0, -doneWindowDays)
	var b CaptureBuckets
	for _, it := range all {
		switch CaptureStatus(it.FrontMatter) {
		case "done":
			// Prefer done_at when set; fall back to mtime so a legacy
			// or hand-edited capture without done_at still ages out
			// correctly rather than being pinned to the dashboard.
			doneAt := it.ModTime
			if s, ok := it.FrontMatter["done_at"].(string); ok && s != "" {
				if t, err := time.Parse(time.RFC3339, s); err == nil {
					doneAt = t
				}
			}
			if doneAt.After(doneCutoff) {
				b.Done = append(b.Done, it)
			}
		case "deferred", "future", "tbd":
			b.Parked = append(b.Parked, it)
		default:
			b.Active = append(b.Active, it)
		}
	}
	sort.SliceStable(b.Active, func(i, j int) bool {
		return activeLess(b.Active[i], b.Active[j])
	})
	sort.SliceStable(b.Done, func(i, j int) bool {
		return doneLess(b.Done[i], b.Done[j])
	})
	// Parked inherits newest-first order from list().
	return b, nil
}

// CaptureStatus reads the status field from a capture's front matter,
// defaulting to "open" when missing, null, or empty so legacy captures
// (created before the status schema existed) still appear in Active.
func CaptureStatus(fm map[string]any) string {
	v, ok := fm["status"]
	if !ok || v == nil {
		return "open"
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return "open"
	}
	return strings.ToLower(s)
}

// CaptureDue reads the due field as a YYYY-MM-DD string, or "" if
// unset / non-string / not parseable.
func CaptureDue(fm map[string]any) string {
	v, ok := fm["due"]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

// CapturePriority reads the priority field as high|med|low or "" if
// unset.
func CapturePriority(fm map[string]any) string {
	v, ok := fm["priority"]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.ToLower(s)
}

// captureDoneAt returns the done_at timestamp as a time.Time, falling
// back to mtime if the field is missing or unparseable.
func captureDoneAt(it Item) time.Time {
	v, ok := it.FrontMatter["done_at"]
	if !ok || v == nil {
		return it.ModTime
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return it.ModTime
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return it.ModTime
	}
	return t
}

// priorityRank maps priority strings to a numeric order so sort
// comparisons stay terse. Higher rank means more urgent.
func priorityRank(p string) int {
	switch p {
	case "high":
		return 3
	case "med":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func activeLess(a, b Item) bool {
	// Due dates: non-empty due dates sort before empty (null-last).
	// Within non-empty, ascending (earlier first).
	da, db := CaptureDue(a.FrontMatter), CaptureDue(b.FrontMatter)
	if da != "" && db == "" {
		return true
	}
	if da == "" && db != "" {
		return false
	}
	if da != db {
		return da < db
	}
	// Priority: high before med before low before unset.
	pa, pb := priorityRank(CapturePriority(a.FrontMatter)), priorityRank(CapturePriority(b.FrontMatter))
	if pa != pb {
		return pa > pb
	}
	// Tiebreaker: most recently captured first.
	return a.ModTime.After(b.ModTime)
}

func doneLess(a, b Item) bool {
	return captureDoneAt(a).After(captureDoneAt(b))
}

// ProjectMeta is the small subset of a project file the SPA needs for
// both the "Change…" picker on a capture's project-suggestion banner
// AND the /projects index page. Status is carried so the picker can
// hide done/archived projects (linking new work to a finished project
// is almost always a mistake — the operator should reopen it first
// via the project page).
type ProjectMeta struct {
	Slug   string // filename stem, used as the suggestion's slug
	Title  string // best-effort title for display
	Status string // active|done|paused|archived (default "active")

	// Kind is the front-matter `kind` — "research" for projects created
	// by research_create (from the SPA, chat or mail via scheff-intake) and driven by the runner; "" for
	// ordinary capture-resolved projects. Status above stays the coarse
	// enum every existing consumer understands; the fine-grained
	// research machine lives in ResearchStatus. See
	// docs/research-network.md §4.1.
	Kind string

	// ResearchStatus: requested|researching|validating|revising|
	// reporting|awaiting-input|parked-budget|done. Empty unless Kind
	// is "research".
	ResearchStatus string

	// Level: brief|standard|deep. Empty unless Kind is "research".
	Level string

	// CodingStatus is a kind: coding project's state
	// (docs/coding-agent.md); YourTurnSince is when its last run came
	// back to the operator. Created is the project's creation time.
	CodingStatus  string
	YourTurnSince string
	Created       string

	// ModTime is when the project note last changed. The Projects page
	// orders by it, together with the project's linked captures (see
	// CapturesPerProject).
	ModTime time.Time
}

// CodingWaitsOnOperator reports whether a coding task waits on the
// operator: for approval (proposed) or on their turn after a run
// (review, awaiting-input, blocked, failed).
func CodingWaitsOnOperator(status string) bool {
	switch status {
	case "proposed", "review", "awaiting-input", "blocked", "failed":
		return true
	}
	return false
}

// CaptureProject reads project_resolved from a capture's front
// matter, returning "" when unresolved (null, missing, or empty).
// Use this to filter captures on a project detail page or to render
// a "→ slug" link in the inbox.
func CaptureProject(fm map[string]any) string {
	v, ok := fm["project_resolved"]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

// CapturesByProject returns Active/Parked/Done buckets containing
// only the captures whose project_resolved matches the given slug.
// Unlike CaptureBuckets, there's no time window — once a capture is
// linked to a project, it stays visible on that project's page
// regardless of mtime (otherwise old work would silently fall off
// the project view).
func (s *Scanner) CapturesByProject(slug string) (CaptureBuckets, error) {
	all, err := s.list("00_Inbox", ".md", 0)
	if err != nil {
		return CaptureBuckets{}, err
	}
	var b CaptureBuckets
	for _, it := range all {
		if CaptureProject(it.FrontMatter) != slug {
			continue
		}
		switch CaptureStatus(it.FrontMatter) {
		case "done":
			b.Done = append(b.Done, it)
		case "deferred", "future", "tbd":
			b.Parked = append(b.Parked, it)
		default:
			b.Active = append(b.Active, it)
		}
	}
	sort.SliceStable(b.Active, func(i, j int) bool {
		return activeLess(b.Active[i], b.Active[j])
	})
	sort.SliceStable(b.Done, func(i, j int) bool {
		return doneLess(b.Done[i], b.Done[j])
	})
	return b, nil
}

// ProjectCaptures is what a project's linked captures add to its row
// on the Projects page.
type ProjectCaptures struct {
	// Open counts linked captures that are neither done nor parked,
	// the same rule as the Active bucket in CapturesByProject.
	Open int
	// Latest is the newest change among all linked captures, whatever
	// their status: closing a capture is movement too.
	Latest time.Time
}

// CapturesPerProject reads the inbox once and groups the captures
// linked to a project by its slug. Projects with no linked capture
// have no entry.
func (s *Scanner) CapturesPerProject() (map[string]ProjectCaptures, error) {
	all, err := s.list("00_Inbox", ".md", 0)
	if err != nil {
		return nil, err
	}
	out := map[string]ProjectCaptures{}
	for _, it := range all {
		slug := CaptureProject(it.FrontMatter)
		if slug == "" {
			continue
		}
		pc := out[slug]
		switch CaptureStatus(it.FrontMatter) {
		case "done", "deferred", "future", "tbd":
		default:
			pc.Open++
		}
		if it.ModTime.After(pc.Latest) {
			pc.Latest = it.ModTime
		}
		out[slug] = pc
	}
	return out, nil
}

// ListProjects lists all *.md files in 04_Projects/ with slug,
// title, and status. Sorted alphabetically by slug for a stable
// order. Callers filter by status as needed.
func (s *Scanner) ListProjects() ([]ProjectMeta, error) {
	items, err := s.list("04_Projects", ".md", 0)
	if err != nil {
		return nil, err
	}
	out := make([]ProjectMeta, 0, len(items))
	for _, it := range items {
		slug := stemNoExt(filepath.Base(it.AbsPath))
		out = append(out, ProjectMeta{
			Slug:           slug,
			Title:          it.Title,
			Status:         ProjectStatus(it.FrontMatter),
			Kind:           ProjectKind(it.FrontMatter),
			ResearchStatus: ResearchStatus(it.FrontMatter),
			Level:          ResearchLevel(it.FrontMatter),
			CodingStatus:   CodingStatus(it.FrontMatter),
			YourTurnSince:  fmTime(it.FrontMatter, "your_turn_since"),
			Created:        fmTime(it.FrontMatter, "created"),
			ModTime:        it.ModTime,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

// chatTurnHeader matches "## User 2026-06-25T14:00:15Z" /
// "## Assistant 2026-06-25T14:00:18Z" section headers. Anchored to
// line start so a "## User" appearing inside a code block in someone
// else's response can't be misparsed as a new turn.
var chatTurnHeader = regexp.MustCompile(`(?m)^##\s+(User|Assistant)\s+(\S+)\s*$`)

// validAttachmentName matches the filename shape the attachment_upload
// workflow produces: <YYYY-MM-DD-HHMMSS>-<hex8>.<ext>. Enforced BEFORE
// touching the filesystem — this is the traversal barrier since
// LoadAttachment bypasses safeJoin's .md-only rule.
var validAttachmentName = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{6}-[a-f0-9]{8}\.(png|jpg|jpeg|webp|gif)$`)

// validRevisionName gates the ?name= parameter on the SPA's
// /api/load-revision endpoint before it hits the filesystem — matches
// the shape the project_update workflow emits (YYYY-MM-DD-HHMMSS).
var validRevisionName = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{6}$`)

// LoadAttachment reads the raw bytes of an attachment file under
// 04_Projects/<slug>/attachments/<name>. Both slug and name MUST be
// validated by the caller (validProjectSlug + validAttachmentName)
// — the strict name regex here is defence-in-depth so a caller who
// forgot to validate can't smuggle "../foo/bar.png" past this
// function. Returns the raw bytes + best-guess Content-Type inferred
// from the extension so the SPA handler can serve the file back with
// the right header.
func (s *Scanner) LoadAttachment(slug, name string) ([]byte, string, error) {
	if !validAttachmentName.MatchString(name) {
		return nil, "", errors.New("invalid attachment name")
	}
	abs := filepath.Join(s.Root, "04_Projects", slug, "attachments", name)
	// Final belt-and-suspenders check: canonical form must still be
	// under Root (guards against symlink shenanigans if someone ever
	// dropped one into attachments/).
	clean := filepath.Clean(abs)
	rootAbs := filepath.Clean(s.Root)
	if !strings.HasPrefix(clean, rootAbs+string(filepath.Separator)) {
		return nil, "", errors.New("attachment path escapes vault root")
	}
	data, err := os.ReadFile(clean) //nolint:gosec // path validated above
	if err != nil {
		return nil, "", err
	}
	// Extension → MIME. Fixed lookup, not http.DetectContentType, so
	// the response header stays predictable and can't be steered by
	// pathological file contents.
	ext := strings.ToLower(filepath.Ext(name))
	var ct string
	switch ext {
	case ".png":
		ct = "image/png"
	case ".jpg", ".jpeg":
		ct = "image/jpeg"
	case ".webp":
		ct = "image/webp"
	case ".gif":
		ct = "image/gif"
	default:
		return nil, "", errors.New("attachment has an unexpected extension after name-regex passed")
	}
	return data, ct, nil
}

// RecentGmailSummaries lists *-gmail-summary.md files in 05_Briefs/
// touched in the last `days` days. Newest first.
func (s *Scanner) RecentGmailSummaries(days int) ([]Item, error) {
	cutoff := time.Now().AddDate(0, 0, -days)
	all, err := s.list("05_Briefs", "-gmail-summary.md", 0)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, it := range all {
		if it.ModTime.After(cutoff) {
			out = append(out, it)
		}
	}
	return out, nil
}

// LoadProject loads 04_Projects/<slug>.md. Returns os.ErrNotExist if
// the project file doesn't exist. The slug must already be validated
// by the caller (kebab-case alphanumeric only) — safeJoin gives a
// second check but doesn't enforce the project-slug shape.
func (s *Scanner) LoadProject(slug string) (*Body, error) {
	return s.ReadByRelPath("04_Projects/" + slug + ".md")
}

// ProjectStatus reads the status field from a project's front matter,
// defaulting to "active" when missing or unrecognised so legacy
// projects (created before the status schema was enforced) render
// with a sensible default.
func ProjectStatus(fm map[string]any) string {
	v, ok := fm["status"]
	if !ok || v == nil {
		return "active"
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return "active"
	}
	return strings.ToLower(s)
}

// fmString returns front-matter key `key` as a trimmed, lower-cased
// string, or "" when missing / null / not a string. Shared by the
// research-project accessors below so each stays a one-liner.
func fmString(fm map[string]any, key string) string {
	v, ok := fm[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// fmRawString is fmString without lower-casing — for free text such
// as a research directive where case carries meaning.
func fmRawString(fm map[string]any, key string) string {
	v, ok := fm[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case int, int64, uint64:
		return fmt.Sprintf("%d", x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

// ProjectKind returns front-matter `kind` ("research") or "" for an
// ordinary project. capture_resolve writes `type: project`; research
// intake writes `kind: research` alongside it so nothing that reads
// `type` changes behaviour.
func ProjectKind(fm map[string]any) string { return fmString(fm, "kind") }

// ResearchStatus returns `research_status` or "" when absent. See
// docs/research-network.md §4.1 for the machine.
func ResearchStatus(fm map[string]any) string { return fmString(fm, "research_status") }

// CodingStatus returns `coding_status` for a kind: coding project, or "".
func CodingStatus(fm map[string]any) string {
	if ProjectKind(fm) != "coding" {
		return ""
	}
	return fmString(fm, "coding_status")
}

// fmTime reads a timestamp key as RFC 3339, whether the parser handed
// it over as a string or a time; "" otherwise.
func fmTime(fm map[string]any, key string) string {
	switch v := fm[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case time.Time:
		return v.UTC().Format(time.RFC3339)
	}
	return ""
}

// ResearchLevel returns `level` (brief|standard|deep) or "".
func ResearchLevel(fm map[string]any) string { return fmString(fm, "level") }

// ResearchInfo is the research-specific slice of a project's front
// matter that the project page renders in its research panel. Nil
// when the project isn't a research project.
type ResearchInfo struct {
	Status    string   // research_status
	Level     string   // brief|standard|deep
	BudgetUSD string   // budget_usd as written (e.g. "3"); display only
	SpendUSD  string   // spend_usd as written; "" until the runner updates it
	Directive string   // one-line directive from front matter (full text is in the body)
	Seeds     []string // seed URLs supplied in the request

	// Set by the runner when a pass completes (R1+).
	ReportPath    string // vault-relative report.md, e.g. 04_Projects/x/research/report.md
	FindingsCount string
	SourcesCount  string

	// Set when the R2 validator has reviewed the findings.
	Validated         bool
	ValidationScore   string // "0".."10"
	FindingsValidated string
	FindingsDisputed  string
	FindingsRejected  string
}

// ResearchFromFrontMatter extracts ResearchInfo, or returns nil when
// `kind` isn't "research". Seeds accept the inline-bracket list form
// the intake workflow writes (`seeds: ["https://a", "https://b"]`).
func ResearchFromFrontMatter(fm map[string]any) *ResearchInfo {
	if ProjectKind(fm) != "research" {
		return nil
	}
	info := &ResearchInfo{
		Status:        ResearchStatus(fm),
		Level:         ResearchLevel(fm),
		BudgetUSD:     fmRawString(fm, "budget_usd"),
		SpendUSD:      fmRawString(fm, "spend_usd"),
		Directive:     fmRawString(fm, "directive"),
		ReportPath:    fmRawString(fm, "report"),
		FindingsCount: fmRawString(fm, "findings_count"),
		SourcesCount:  fmRawString(fm, "sources_count"),

		Validated:         fmString(fm, "validated") == "true" || fm["validated"] == true,
		ValidationScore:   fmRawString(fm, "validation_score"),
		FindingsValidated: fmRawString(fm, "findings_validated"),
		FindingsDisputed:  fmRawString(fm, "findings_disputed"),
		FindingsRejected:  fmRawString(fm, "findings_rejected"),
	}
	// Only trust a report path inside this vault's research subtree;
	// the SPA links it straight into /item?path=.
	if !strings.HasPrefix(info.ReportPath, "04_Projects/") || strings.Contains(info.ReportPath, "..") {
		info.ReportPath = ""
	}
	switch v := fm["seeds"].(type) {
	case string:
		info.Seeds = parseYAMLList(v)
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				info.Seeds = append(info.Seeds, strings.TrimSpace(s))
			}
		}
	}
	return info
}

// ReadByRelPath loads the body for a vault file given its
// vault-relative path. The path is validated against directory
// traversal and must point to a .md file under an allowed subfolder.
// Returns os.ErrNotExist if the file is missing.
func (s *Scanner) ReadByRelPath(relPath string) (*Body, error) {
	abs, err := s.safeJoin(relPath)
	if err != nil {
		return nil, err
	}
	return readBody(abs, relPath)
}

// ItemByRelPath loads one file's list entry (front matter, title,
// excerpt, mtime) the way list() builds each row, so a handler can
// re-render a single row after a change. Same path rules as
// ReadByRelPath.
func (s *Scanner) ItemByRelPath(relPath string) (*Item, error) {
	abs, err := s.safeJoin(relPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	fm, title, excerpt, err := parseHeader(abs, filepath.Base(abs))
	if err != nil {
		return nil, err
	}
	return &Item{
		RelPath:     filepath.ToSlash(filepath.Clean(relPath)),
		AbsPath:     abs,
		Title:       title,
		Excerpt:     excerpt,
		ModTime:     info.ModTime(),
		FrontMatter: fm,
	}, nil
}

// list returns every .md file matching `suffix` (e.g. "-morning-brief.md",
// ".md", "-gmail-summary.md") inside the named subdirectory, sorted by
// mtime descending. limit==0 means "no limit".
//
// Each returned Item has its front matter parsed but body left empty —
// callers that need the body call ReadByRelPath.
func (s *Scanner) list(subdir, suffix string, limit int) ([]Item, error) {
	dir := filepath.Join(s.Root, subdir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}

	items := make([]Item, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), suffix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		abs := filepath.Join(dir, e.Name())
		fm, title, excerpt, err := parseHeader(abs, e.Name())
		if err != nil {
			// Skip unparseable files; don't fail the whole list.
			continue
		}
		items = append(items, Item{
			RelPath:     filepath.ToSlash(filepath.Join(subdir, e.Name())),
			AbsPath:     abs,
			Excerpt:     excerpt,
			Title:       title,
			ModTime:     info.ModTime(),
			FrontMatter: fm,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].ModTime.After(items[j].ModTime)
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

// safeJoin resolves a vault-relative path to an absolute path,
// rejecting anything that would escape the vault root or target a
// non-.md file. The allow-list of top-level directories matches the
// folders that workflows write into.
var allowedDirs = map[string]bool{
	"00_Inbox":     true,
	"01_Daily":     true,
	"02_Tasks":     true,
	"03_Writing":   true,
	"04_Projects":  true,
	"05_Briefs":    true,
	"06_Reference": true,
	"07_Reading":   true,
	"99_Archive":   true,
}

func (s *Scanner) safeJoin(relPath string) (string, error) {
	if relPath == "" {
		return "", errors.New("empty path")
	}
	// Reject anything with a leading slash, drive letter, or weird
	// scheme — keep it strictly relative.
	if strings.HasPrefix(relPath, "/") || strings.Contains(relPath, ":") {
		return "", errors.New("path must be relative")
	}
	// Suffix must be .md so the SPA never serves arbitrary files.
	if !strings.HasSuffix(relPath, ".md") {
		return "", errors.New("only .md files are served")
	}
	clean := filepath.Clean(relPath)
	// After Clean, the path must not start with ".." or "/".
	if strings.HasPrefix(clean, "..") || strings.HasPrefix(clean, string(filepath.Separator)) {
		return "", errors.New("path escapes vault root")
	}
	// First path component must be in the allow-list. This blocks
	// reads of _templates/ and any future hidden folders.
	parts := strings.Split(filepath.ToSlash(clean), "/")
	if len(parts) < 2 || !allowedDirs[parts[0]] {
		return "", errors.New("directory not allowed")
	}
	abs := filepath.Join(s.Root, clean)
	// Final belt-and-suspenders check that abs is still inside Root.
	rel, err := filepath.Rel(s.Root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", errors.New("path escapes vault root")
	}
	return abs, nil
}

// parseHeader reads just the front matter from a Markdown file.
// Returns the parsed map, a best-effort title (front-matter "title"
// field if present, then the first H1 in the body, else the filename
// stem with extension stripped), and a short excerpt of the body
// (first non-empty, non-heading, non-email-header line, capped at
// 120 chars) for use as inbox / project card preview text.
func parseHeader(absPath, filename string) (map[string]any, string, string, error) {
	f, err := os.Open(absPath) //nolint:gosec // absPath comes from safeJoin / a readdir of a fixed root
	if err != nil {
		return nil, "", "", err
	}
	defer f.Close()

	fm := map[string]any{}
	body, err := frontmatter.Parse(f, &fm)
	if err != nil {
		return nil, "", "", err
	}

	bodyStr := string(body)
	title := stemNoExt(filename)
	if t, ok := fm["title"].(string); ok && t != "" {
		title = t
	} else if h1 := firstH1(bodyStr); h1 != "" {
		title = h1
	}
	excerpt := firstExcerpt(bodyStr)
	return fm, title, excerpt, nil
}

// readBody loads front matter + body together. Used by the detail
// view. We trust absPath because the caller is expected to have used
// safeJoin.
func readBody(absPath, relPath string) (*Body, error) {
	f, err := os.Open(absPath) //nolint:gosec // absPath comes from safeJoin
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	fm := map[string]any{}
	body, err := frontmatter.Parse(f, &fm)
	if err != nil {
		return nil, err
	}
	title := stemNoExt(filepath.Base(absPath))
	if t, ok := fm["title"].(string); ok && t != "" {
		title = t
	} else if h1 := firstH1(string(body)); h1 != "" {
		title = h1
	}
	return &Body{
		Item: Item{
			RelPath:     filepath.ToSlash(relPath),
			AbsPath:     absPath,
			Title:       title,
			ModTime:     info.ModTime(),
			FrontMatter: fm,
		},
		// Strip any leading H1 from the body. The SPA already renders
		// Title separately in the card/detail header, so keeping the
		// H1 in the body would visually duplicate the heading. The
		// original file on disk is unchanged.
		Markdown: stripLeadingH1(string(body)),
	}, nil
}

// stripLeadingH1 removes the first `# Heading` line from a Markdown
// body if it's the first non-blank line. Anything after that — even a
// subsequent `# Other H1` — is left alone. Returns the original body
// unchanged when no leading H1 is present.
func stripLeadingH1(body string) string {
	trimmed := strings.TrimLeft(body, " \t\n\r")
	if !strings.HasPrefix(trimmed, "# ") {
		return body
	}
	// Drop everything up to and including the newline at end of the H1 line.
	if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
		return strings.TrimLeft(trimmed[idx+1:], "\n")
	}
	// File contained nothing but an H1 line — body is now empty.
	return ""
}

func stemNoExt(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name))
}

// firstH1 returns the text of the first `# Heading` line in the
// Markdown body, or "" if none is found in the first 50 lines.
func firstH1(body string) string {
	const maxLines = 50
	for i, line := range strings.Split(body, "\n") {
		if i >= maxLines {
			break
		}
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(s, "# "))
		}
	}
	return ""
}

// firstExcerpt returns a short single-line preview of a Markdown body
// suitable for card-level rendering. Skips empty lines, heading lines
// (`#`, `##`, …), and email-header-style prefixes (`From:`, `To:`,
// `Subject:`, `Date:`, `Cc:`, `Bcc:` — which appear at the top of
// capture-email captures). The first qualifying line wins; the result
// is capped at 120 characters. Returns "" when nothing qualifies.
func firstExcerpt(body string) string {
	const maxLines = 50
	const maxChars = 120
	for i, line := range strings.Split(body, "\n") {
		if i >= maxLines {
			break
		}
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "#") {
			continue
		}
		lower := strings.ToLower(s)
		if strings.HasPrefix(lower, "from:") ||
			strings.HasPrefix(lower, "to:") ||
			strings.HasPrefix(lower, "subject:") ||
			strings.HasPrefix(lower, "date:") ||
			strings.HasPrefix(lower, "cc:") ||
			strings.HasPrefix(lower, "bcc:") {
			continue
		}
		if len(s) > maxChars {
			// Trim at word boundary if possible so we don't cut a
			// word in half right before the ellipsis.
			cut := s[:maxChars]
			if idx := strings.LastIndexByte(cut, ' '); idx > maxChars/2 {
				cut = cut[:idx]
			}
			return cut + "…"
		}
		return s
	}
	return ""
}
