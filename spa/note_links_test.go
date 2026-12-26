package main

// A note from the coding service can name a page on GitHub: the coding
// App's installation, where its repository access is set, when a new
// project's repository would be outside it (scheff-coder 0.6.1). The
// dashboard draws that address as a link, draws nothing else in a note
// as one, and keeps a long address from widening a phone's page.

import (
	"encoding/json"
	"io/fs"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

const installationPage = "https://github.com/organizations/acme/settings/installations/88"

// reachNote is the service's note, word for word, for an installation
// on selected repositories.
const reachNote = "the coding App is installed on selected repositories of acme, so it couldn't reach a new one: open " +
	installationPage + " and set Repository access to All repositories"

const installationLink = `<a href="` + installationPage + `" target="_blank" rel="noopener noreferrer">` + installationPage + `</a>`

func TestNoteParts(t *testing.T) {
	words := func(s string) notePart { return notePart{Text: s} }
	link := func(a string) notePart { return notePart{Text: a, Href: a} }
	for _, tc := range []struct {
		name, note string
		want       []notePart
	}{
		{"no address", "the App lacks administration: write (has none)", []notePart{words("the App lacks administration: write (has none)")}},
		{"an address among the words", "open " + installationPage + " and set Repository access",
			[]notePart{words("open "), link(installationPage), words(" and set Repository access")}},
		{"an address last", "it is at " + installationPage, []notePart{words("it is at "), link(installationPage)}},
		{"an address first", installationPage + " is the page", []notePart{link(installationPage), words(" is the page")}},
		{"only an address", installationPage, []notePart{link(installationPage)}},
		{"a sentence's full stop stays outside", "It is at " + installationPage + ".", []notePart{words("It is at "), link(installationPage), words(".")}},
		{"so do other closing marks", "(see " + installationPage + "), then check; or " + installationPage + ": it is there",
			[]notePart{words("(see "), link(installationPage), words("), then check; or "), link(installationPage), words(": it is there")}},
		{"a question's mark", "is it at " + installationPage + "? Then save", []notePart{words("is it at "), link(installationPage), words("? Then save")}},
		{"two addresses, one space apart", installationPage + " https://github.com/settings/installations/9",
			[]notePart{link(installationPage), words(" "), link("https://github.com/settings/installations/9")}},
		{"dots inside an address stay", "see https://github.com/acme/tide.git/blob/v1.2/README.md now",
			[]notePart{words("see "), link("https://github.com/acme/tide.git/blob/v1.2/README.md"), words(" now")}},
		{"a line break ends one", "open\n" + installationPage + "\nand save", []notePart{words("open\n"), link(installationPage), words("\nand save")}},
		{"brackets right around one", "the page (" + installationPage + ") has it", []notePart{words("the page ("), link(installationPage), words(") has it")}},

		// Anything that isn't plainly a page on GitHub stays words: a
		// link drawn for part of an address would lead somewhere the
		// note didn't say.
		{"another host", "open https://evil.example/settings now", []notePart{words("open https://evil.example/settings now")}},
		{"a look-alike host", "open https://github.com.evil.example/x now", []notePart{words("open https://github.com.evil.example/x now")}},
		{"a host behind a sign-in part", "open https://github.com@evil.example/x now", []notePart{words("open https://github.com@evil.example/x now")}},
		{"GitHub inside another address", "open https://evil.example/https://github.com/acme now",
			[]notePart{words("open https://evil.example/https://github.com/acme now")}},
		{"plain http", "open http://github.com/acme now", []notePart{words("open http://github.com/acme now")}},
		{"another scheme", "open javascript:alert(1) now", []notePart{words("open javascript:alert(1) now")}},
		{"a query", "open https://github.com/acme?next=https://evil.example now", []notePart{words("open https://github.com/acme?next=https://evil.example now")}},
		{"a fragment", "open https://github.com/acme#readme now", []notePart{words("open https://github.com/acme#readme now")}},
		{"markup after it", `open https://github.com/acme"><script>alert(1)</script> now`, []notePart{words(`open https://github.com/acme"><script>alert(1)</script> now`)}},
		{"a backslash", `open https://github.com/\evil.example now`, []notePart{words(`open https://github.com/\evil.example now`)}},
		{"glued to a word", "seehttps://github.com/acme now", []notePart{words("seehttps://github.com/acme now")}},
		{"the bare host", "open https://github.com/ now", []notePart{words("open https://github.com/ now")}},
		{"capitals in the host", "open HTTPS://GITHUB.COM/acme now", []notePart{words("open HTTPS://GITHUB.COM/acme now")}},
		{"letters that aren't plain ones after it", "open https://github.com/acmé now", []notePart{words("open https://github.com/acmé now")}},
		{"nothing", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := noteParts(tc.note)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("noteParts(%q)\n got %#v\nwant %#v", tc.note, got, tc.want)
			}
			// The words are all there, in order, and a link says where
			// it leads: its text is its address, on GitHub over https,
			// with nothing but a path.
			var joined strings.Builder
			for _, p := range got {
				joined.WriteString(p.Text)
				if p.Href == "" {
					continue
				}
				u, err := url.Parse(p.Href)
				if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || p.Text != p.Href {
					t.Errorf("a link to %q (text %q, %v)", p.Href, p.Text, err)
				}
			}
			if joined.String() != tc.note {
				t.Errorf("the parts read %q, the note %q", joined.String(), tc.note)
			}
		})
	}
}

// An address may hold letters, digits and / - _ . after the host. Any
// other character glued into it leaves the whole of it as words.
func TestNoteParts_AnAddressWithOtherCharactersStaysWords(t *testing.T) {
	for _, c := range "@%:+~=&$*,;!?#'\"<>\\|{}[]^`()" {
		note := "open https://github.com/acme" + string(c) + "evil.example now"
		if got := noteParts(note); len(got) != 1 || got[0].Href != "" || got[0].Text != note {
			t.Errorf("with %q in it: %#v", c, got)
		}
	}
}

// notesOf is Check on GitHub's answer with these notes.
func notesOf(t *testing.T, notes ...string) string {
	t.Helper()
	b, err := json.Marshal(notes)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(makerAgrees, `"notes":[]`, `"notes":`+string(b), 1)
}

// notesList is the notes' list in a fragment.
func notesList(t *testing.T, frag string) string {
	t.Helper()
	from := strings.Index(frag, `<ul class="cs-notes">`)
	if from < 0 {
		t.Fatalf("no notes drawn: %s", frag)
	}
	to := strings.Index(frag[from:], "</ul>")
	if to < 0 {
		t.Fatalf("the notes' list doesn't close: %s", frag)
	}
	return frag[from : from+to]
}

func TestMakerCheck_ANotesGitHubAddressIsALink(t *testing.T) {
	note := strings.ReplaceAll(reachNote, "acme", "my-org")
	page := strings.ReplaceAll(installationLink, "acme", "my-org")
	srv := setupServer(t, withMaker(makerOn, 200, notesOf(t, note, "the App lacks administration: write (has none)")), true)
	_, frag := htmxPost(t, srv.URL+"/api/coding/maker-check", url.Values{})
	mustContain(t, frag, `class="cs-check warn"`, `The key works; 2 things to look at.`,
		`<li>the coding App is installed on selected repositories of my-org, so it couldn&#39;t reach a new one: open `+page+` and set Repository access to All repositories</li>`,
		// A note without an address is drawn as it was.
		`<li>the App lacks administration: write (has none)</li>`)
	if n := strings.Count(notesList(t, frag), "<a "); n != 1 {
		t.Errorf("%d links in the notes, want the one address: %s", n, frag)
	}
}

func TestMakerCheck_ANoteLinksNowhereElse(t *testing.T) {
	srv := setupServer(t, withMaker(makerOn, 200, notesOf(t,
		"open https://evil.example/settings and sign in",
		"open https://github.com.evil.example/settings and sign in",
		"open https://github.com@evil.example/settings and sign in",
		"open https://github.com/acme?next=https://evil.example and sign in",
		`open https://github.com/acme"><script>alert(1)</script> and sign in`,
		"open javascript:alert(1) and sign in",
		`<a href="https://evil.example/">the page</a>`)), true)
	_, frag := htmxPost(t, srv.URL+"/api/coding/maker-check", url.Values{})
	list := notesList(t, frag)
	mustContain(t, list, `<li>open https://evil.example/settings and sign in</li>`,
		// The words are shown, escaped; none of them is markup.
		`&lt;script&gt;alert(1)&lt;/script&gt;`, `&lt;a href=`)
	for _, never := range []string{"<a ", "<script"} {
		if strings.Contains(list, never) {
			t.Errorf("the notes hold %q: only a page on GitHub is a link, and a note is never markup\n%s", never, list)
		}
	}
}

func TestNewProject_ARefusedReachLinksThePageToSetItOn(t *testing.T) {
	note, err := json.Marshal(reachNote)
	if err != nil {
		t.Fatal(err)
	}
	said, _ := json.Marshal("reach: " + reachNote)
	f := withProjects("on")
	f.code, f.reply = 502, `{"error":`+string(said)+`,"complete":false,"steps":[{"name":"reach","state":"failed","note":`+string(note)+`},
		{"name":"name","state":"pending"},{"name":"create","state":"pending"},{"name":"files","state":"pending"},
		{"name":"protect","state":"pending"},{"name":"list","state":"pending"},{"name":"task","state":"pending"}]}`
	srv := newProjectServer(t, f, false)
	resp, body := htmxPost(t, srv.URL+"/api/coding/project", url.Values{"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"}})
	if resp.Header.Get("HX-Trigger") != "" {
		t.Error("a refused project announced a change")
	}
	const words = "the coding App is installed on selected repositories of acme, so it couldn&#39;t reach a new one: open " + installationLink + " and set Repository access to All repositories"
	mustContain(t, body, `<div class="form-result err">`,
		// What stopped it, with the page one tap away, and how to go on.
		`<p>Reach: `+words+`. Create again with the same name to go on from the first step not done; nothing is deleted.</p>`,
		`<li class="failed"><span class="what">Reach</span><span class="state">failed</span><span class="note">`+words+`</span></li>`,
		`<li class="pending"><span class="what">Name</span><span class="state">pending</span></li>`)
}

func TestNewProject_ARefusalLinksNowhereElse(t *testing.T) {
	said, _ := json.Marshal(`reach: open https://evil.example/settings or https://github.com/acme"><script>alert(1)</script> now`)
	f := withProjects("on")
	f.code, f.reply = 502, `{"error":`+string(said)+`,"complete":false,"steps":[{"name":"reach","state":"failed","note":"open https://github.com.evil.example/x now"}]}`
	srv := newProjectServer(t, f, false)
	_, body := htmxPost(t, srv.URL+"/api/coding/project", url.Values{"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"}})
	mustContain(t, body, `<div class="form-result err">`, `Reach: open https://evil.example/settings or https://github.com/acme`, `&lt;script&gt;`,
		`<span class="note">open https://github.com.evil.example/x now</span>`)
	for _, never := range []string{"<a ", "<script"} {
		if strings.Contains(body, never) {
			t.Errorf("the refusal holds %q: %s", never, body)
		}
	}
}

// cssGives reports whether a sheet has a rule for exactly this selector
// whose body holds the declaration's start ("color:", say). Comments
// are dropped first: one before a rule would read as its selector.
func cssGives(sheet, selector, declaration string) bool {
	sheet = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(sheet, "")
	rule := regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
	for _, m := range rule.FindAllStringSubmatch(sheet, -1) {
		body := " " + strings.Join(strings.Fields(m[2]), " ")
		if !strings.Contains(body, " "+declaration) {
			continue
		}
		for _, sel := range strings.Split(m[1], ",") {
			if strings.Join(strings.Fields(sel), " ") == selector {
				return true
			}
		}
	}
	return false
}

// A long address has no place to break, and Check on GitHub's answer is
// a grid: without the rule the whole setup page scrolls sideways on a
// phone (measured at 375px with a 39-letter organisation name).
func TestSetupCheck_WrapsALongAddress(t *testing.T) {
	sheet, err := fs.ReadFile(staticFiles, "static/site.css")
	if err != nil {
		t.Fatal(err)
	}
	if !cssGives(string(sheet), ".cs-check", "overflow-wrap: anywhere") {
		t.Error("site.css has no rule that breaks long words in .cs-check (overflow-wrap: anywhere)")
	}
}

// The Projects page styles its links one place at a time, so a link in
// a new place has no colour and shows in the browser's blue: the page
// named in Create's answer, and the form's own links to Coding setup.
func TestProjectsPage_TheNewProjectFormsLinksHaveAColour(t *testing.T) {
	page, err := fs.ReadFile(templateFiles, "templates/projects.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, sel := range []string{".form-result.err a", "ol.np-steps .note a", ".nr-hint a"} {
		if !cssGives(string(page), sel, "color:") {
			t.Errorf("projects.html gives %q no colour", sel)
		}
	}
}
