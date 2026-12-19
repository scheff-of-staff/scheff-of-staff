package main

// The coding guides page (C5b, docs/coding-agent.md "Guides and prompt
// files"): the operator's overall guide, a repository's prompt files,
// and the repository's CLAUDE.md as the next run gets it. The dashboard
// reads the vault (read-only mount) to show and edit; every save goes
// through scheff-coder, which owns those writes. A save carries the hash
// of what the page showed, so it never overwrites a newer version.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
)

const (
	guidesDir        = "06_Reference/coding"
	guideMaxBytes    = 16 << 10
	localMaxFiles    = 20
	localMaxBytes    = 32 << 10
	guidesResultSlot = "guides-result"
)

// localNameRe is scheff-coder's rule for a prompt file's name.
var localNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}\.(md|txt)$`)

func validLocalName(n string) bool { return localNameRe.MatchString(n) && !strings.Contains(n, "..") }

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

type guidesOverall struct {
	Text, SHA string
	Bytes     int
	Note      string
	NoteErr   bool
}

type guidesFile struct {
	Name, Text, SHA string
	Bytes           int
}

type guidesRepoTab struct {
	Repo, Href string
	Current    bool
}

type guidesRepo struct {
	Repo       string
	Project    coder.ProjectGuide
	ProjectErr string
	Files      []guidesFile
	Count      int
	KB         string
	Note       string
	NoteErr    bool
}

type guidesPage struct {
	Off     string
	NoRepos string
	Tabs    []guidesRepoTab
	Overall guidesOverall
	Repo    *guidesRepo
}

// readVaultText reads a regular file under the vault of at most max
// bytes: "" and false when it isn't there (a link counts as not there).
func readVaultText(path string, max int) (string, bool) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil {
		return "", false
	}
	return string(b), true
}

func (a *app) overallGuide() guidesOverall {
	text, ok := readVaultText(filepath.Join(a.scanner.Root, guidesDir, "CLAUDE.md"), guideMaxBytes*2)
	if !ok || strings.TrimSpace(text) == "" {
		return guidesOverall{SHA: "none"}
	}
	return guidesOverall{Text: text, SHA: sha256Hex(text), Bytes: len(text)}
}

// localFolder is a repository's prompt-file folder: owner--name.
func localFolder(repo string) string { return strings.Replace(repo, "/", "--", 1) }

func (a *app) promptFiles(repo string) []guidesFile {
	dir := filepath.Join(a.scanner.Root, guidesDir, "local", localFolder(repo))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []guidesFile
	for _, e := range entries {
		if !e.Type().IsRegular() || !validLocalName(e.Name()) {
			continue
		}
		text, ok := readVaultText(filepath.Join(dir, e.Name()), localMaxBytes*2)
		if !ok {
			continue
		}
		out = append(out, guidesFile{Name: e.Name(), Text: text, SHA: sha256Hex(text), Bytes: len(text)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (a *app) allowedRepo(repo string) bool {
	for _, r := range a.coderRepos {
		if r == repo {
			return true
		}
	}
	return false
}

func (a *app) guidesRepoView(ctx context.Context, repo, note string, noteErr bool) *guidesRepo {
	v := &guidesRepo{Repo: repo, Files: a.promptFiles(repo), Note: note, NoteErr: noteErr}
	total := 0
	for _, f := range v.Files {
		total += f.Bytes
	}
	v.Count, v.KB = len(v.Files), fmt.Sprintf("%.1f", float64(total)/1024)
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	c, err := a.coder.Context(cctx, repo)
	if err != nil {
		v.ProjectErr = codingErrText(err)
	} else {
		v.Project = c.Project
	}
	return v
}

func (a *app) handleGuidesPage(w http.ResponseWriter, r *http.Request) {
	p := guidesPage{}
	switch {
	case a.coder == nil:
		p.Off = codingOffNote
	default:
		p.Overall = a.overallGuide()
		if len(a.coderRepos) == 0 {
			p.NoRepos = codingNoReposNote
			break
		}
		repo := r.URL.Query().Get("repo")
		if !a.allowedRepo(repo) {
			repo = a.coderRepos[0]
		}
		for _, rp := range a.coderRepos {
			p.Tabs = append(p.Tabs, guidesRepoTab{Repo: rp, Href: guidesHref(rp), Current: rp == repo})
		}
		p.Repo = a.guidesRepoView(r.Context(), repo, "", false)
	}
	w.Header().Set("Content-Security-Policy", codingCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := a.templates.ExecuteTemplate(w, "coding_guides.html", p); err != nil {
		log.Printf("execute coding_guides.html: %v", err)
	}
}

// formText is a textarea's value as the operator meant it: browsers send
// CRLF line ends.
func formText(r *http.Request, name string) string {
	return strings.ReplaceAll(r.PostFormValue(name), "\r\n", "\n")
}

func (a *app) handleSaveOverall(w http.ResponseWriter, r *http.Request) {
	if a.coder == nil {
		writeRowError(w, guidesResultSlot, codingOffNote)
		return
	}
	if err := r.ParseForm(); err != nil {
		writeRowError(w, guidesResultSlot, "Bad form.")
		return
	}
	text := formText(r, "text")
	previous := r.PostFormValue("previous_sha256")
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := a.coder.SaveOverall(ctx, text, previous); err != nil {
		// The operator's text stays in the box, with the reason under it.
		v := guidesOverall{Text: text, SHA: previous, Bytes: len(text), Note: codingErrText(err), NoteErr: true}
		a.writeFragmentTemplate(w, "guides-overall", v, guidesResultSlot)
		return
	}
	log.Printf("coding: overall guide saved (%d bytes)", len(text))
	v := guidesOverall{Text: text, SHA: sha256Hex(text), Bytes: len(text), Note: "Saved."}
	if strings.TrimSpace(text) == "" {
		v = guidesOverall{SHA: "none", Note: "Removed: runs get no overall guide."}
	}
	a.writeFragmentTemplate(w, "guides-overall", v, guidesResultSlot)
}

// localForm reads a prompt-file form, answering the refusal itself.
func (a *app) localForm(w http.ResponseWriter, r *http.Request) (repo, name string, ok bool) {
	if a.coder == nil {
		writeRowError(w, guidesResultSlot, codingOffNote)
		return "", "", false
	}
	if err := r.ParseForm(); err != nil {
		writeRowError(w, guidesResultSlot, "Bad form.")
		return "", "", false
	}
	repo, name = r.PostFormValue("repo"), strings.TrimSpace(r.PostFormValue("name"))
	if !a.allowedRepo(repo) {
		writeRowError(w, guidesResultSlot, "That repository isn't on the coding allowlist.")
		return "", "", false
	}
	if !validLocalName(name) {
		writeRowError(w, guidesResultSlot, "A prompt file's name is lower-case letters, digits, dots, dashes or underscores, ending in .md or .txt (for example sketch.md).")
		return "", "", false
	}
	return repo, name, true
}

func (a *app) handleSaveLocal(w http.ResponseWriter, r *http.Request) {
	repo, name, ok := a.localForm(w, r)
	if !ok {
		return
	}
	text := formText(r, "text")
	if strings.TrimSpace(text) == "" {
		writeRowError(w, guidesResultSlot, "The file is empty. Write something, or Remove it.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := a.coder.SaveLocal(ctx, repo, name, text, r.PostFormValue("previous_sha256")); err != nil {
		writeRowError(w, guidesResultSlot, codingErrText(err))
		return
	}
	log.Printf("coding: prompt file saved (%s, %d bytes)", repo, len(text))
	a.writeFragmentTemplate(w, "guides-repo", a.guidesRepoView(r.Context(), repo, "Saved .local/"+name+".", false), guidesResultSlot)
}

func (a *app) handleRemoveLocal(w http.ResponseWriter, r *http.Request) {
	repo, name, ok := a.localForm(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	note := "Removed .local/" + name + "."
	if err := a.coder.RemoveLocal(ctx, repo, name); err != nil {
		if !errors.Is(err, coder.ErrNotFound) {
			writeRowError(w, guidesResultSlot, codingErrText(err))
			return
		}
		note = ".local/" + name + " was already gone."
	}
	log.Printf("coding: prompt file removed (%s)", repo)
	a.writeFragmentTemplate(w, "guides-repo", a.guidesRepoView(r.Context(), repo, note, false), guidesResultSlot)
}

// guidesHref is the guides page for a repository, for links elsewhere.
func guidesHref(repo string) string {
	if repo == "" {
		return "/coding/guides"
	}
	// An allowlisted owner/name is letters, digits, - _ . and one slash:
	// nothing to escape, and the slash stays readable.
	return "/coding/guides?repo=" + repo
}
