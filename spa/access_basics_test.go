package main

// Access basics: orange is readable where it is text, captures open
// from the keyboard, buttons have names, the detail window is a dialog,
// and the dashboard's dates are in the operator's time zone.

import (
	"io/fs"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// cssToken reads a colour token's hex value from tokens.css.
func cssToken(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(staticFiles, "static/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(regexp.QuoteMeta(name) + `:\s*(#[0-9A-Fa-f]{6})\b`).FindSubmatch(b)
	if m == nil {
		t.Fatalf("tokens.css has no hex value for %s", name)
	}
	return string(m[1])
}

// luminance is WCAG 2 relative luminance of "#rrggbb".
func luminance(t *testing.T, hex string) float64 {
	t.Helper()
	var ch [3]float64
	for i := range ch {
		v, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		if err != nil {
			t.Fatalf("bad colour %q", hex)
		}
		c := float64(v) / 255
		if c <= 0.03928 {
			ch[i] = c / 12.92
		} else {
			ch[i] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*ch[0] + 0.7152*ch[1] + 0.0722*ch[2]
}

func contrast(t *testing.T, a, b string) float64 {
	t.Helper()
	la, lb := luminance(t, a), luminance(t, b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// The ink orange is for text. It has to read on the page (white) and
// on the grey tint rows and notes sit on.
func TestInkOrangeIsReadableAsText(t *testing.T) {
	ink := cssToken(t, "--color-accent-ink")
	for _, bg := range []string{"--color-bg-base", "--color-bg-sec"} {
		if got := contrast(t, ink, cssToken(t, bg)); got < 4.5 {
			t.Errorf("%s on %s is %.2f:1, under 4.5:1", ink, bg, got)
		}
	}
	// The reason for the token: the brand orange isn't readable as text.
	if got := contrast(t, cssToken(t, "--color-accent"), cssToken(t, "--color-bg-base")); got >= 4.5 {
		t.Errorf("the accent now reads as text (%.2f:1); the ink token may no longer be needed", got)
	}
}

// Orange fills, borders and marks stay the brand orange. Text is the
// ink. The one exception is the dashboard's rank numeral: at 1.75rem
// it is large text, which needs 3:1.
func TestOrangeTextUsesTheInk(t *testing.T) {
	rule := regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
	orangeText := regexp.MustCompile(`(?i)(^|[;\s])color\s*:\s*(var\(--color-accent(-hover)?\)|#f05a28|#d94d1f|#c4420f)`)
	check := func(fsys fs.FS, pattern string) {
		names, _ := fs.Glob(fsys, pattern)
		for _, name := range names {
			b, _ := fs.ReadFile(fsys, name)
			for _, m := range rule.FindAllStringSubmatch(string(b), -1) {
				selector := strings.Join(strings.Fields(m[1]), " ")
				if !orangeText.MatchString(m[2]) || strings.Contains(selector, ".focus-rank") {
					continue
				}
				t.Errorf("%s: %q uses the brand orange as a text colour; use var(--color-accent-ink)", name, selector)
			}
		}
	}
	check(templateFiles, "templates/*.html")
	check(staticFiles, "static/*.css")
}

var itemLink = regexp.MustCompile(`<a ([^>]*)hx-get="/item\?path=[^"]*"`)

// A capture's title is a link with an address: it takes keyboard focus,
// opens with Enter, and opens the capture's own page in a new tab.
func TestCaptureTitlesAreRealLinks(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	for _, path := range []string{"/inbox", "/project?slug=" + projSlug} {
		page := pageBody(t, srv.URL+path)
		links := itemLink.FindAllStringSubmatch(page, -1)
		if len(links) == 0 {
			t.Fatalf("%s: no capture links found", path)
		}
		for _, m := range links {
			if !strings.Contains(m[1], `href="/item?path=`) {
				t.Errorf("%s: a capture link has no address: <a %s…", path, m[1])
			}
		}
	}
	// The address is the capture's own page.
	page := pageBody(t, srv.URL+"/inbox")
	href := regexp.MustCompile(`<a href="(/item\?path=[^"]+)" hx-get`).FindStringSubmatch(page)
	if href == nil {
		t.Fatal("no capture address on the inbox")
	}
	resp, err := http.Get(srv.URL + strings.ReplaceAll(href[1], "&amp;", "&"))
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(got, "<html") {
		t.Errorf("GET %s: %d, not a full page", href[1], resp.StatusCode)
	}
}

// ✓, ⏸ and ↺ are symbols; a screen reader needs words.
func TestSymbolButtonsHaveNames(t *testing.T) {
	srv, wf := newInPlaceServer(t)
	// One done and one deferred capture, so every button kind renders.
	setFrontMatter(wf.root, capOpen, map[string]string{"status": "done"})
	setFrontMatter(wf.root, capSuggest, map[string]string{"status": "deferred"})
	button := regexp.MustCompile(`<button[^>]*class="quick [^>]*>([^<]*)</button>`)
	seen := map[string]bool{}
	// The inbox's rows have no buttons; the capture's window and the
	// project page's rows do.
	for _, path := range []string{"/inbox", "/project?slug=" + projSlug, "/item?path=" + capOpen, "/item?path=" + capSuggest} {
		page := pageBody(t, srv.URL+path)
		if strings.HasPrefix(path, "/item") {
			page = windowGet(t, srv.URL, strings.TrimPrefix(path, "/item?path="))
		}
		for _, m := range button.FindAllStringSubmatch(page, -1) {
			seen[strings.TrimSpace(m[1])] = true
			if !regexp.MustCompile(`aria-label="[A-Z][a-z]`).MatchString(m[0]) {
				t.Errorf("%s: a symbol button has no name: %s", path, m[0])
			}
		}
	}
	for _, symbol := range []string{"✓", "⏸", "↺"} {
		if !seen[symbol] {
			t.Errorf("the fixture rendered no %s button; the check above didn't cover it", symbol)
		}
	}
}

// The detail window is a modal dialog: assistive technology stays
// inside it, it can take focus itself, and the script keeps Tab inside
// and gives focus back to where it came from.
func TestDetailWindowIsAModalDialog(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	for _, path := range []string{"/inbox", "/project?slug=" + projSlug} {
		page := pageBody(t, srv.URL+path)
		for _, want := range []string{
			`<div class="detail-panel" role="dialog" aria-modal="true" aria-labelledby="detail-modal-title" tabindex="-1">`,
			"keepFocusInDetail", "detailOpener",
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s lacks %s", path, want)
			}
		}
	}
}

// The dashboard's date, "due today" and "your turn since" follow the
// TZ setting. The image has no zone files, so the binary carries them.
func TestTheBinaryCarriesTimeZoneData(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\s*_ "time/tzdata"`).Match(src) {
		t.Error(`main.go doesn't import _ "time/tzdata"; without it TZ has no effect in the image`)
	}
}
