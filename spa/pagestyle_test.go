package main

// Guards for the shared styles: every full page loads site.css (the
// phone rules live there), and every CSS variable a page or sheet uses
// is defined, since an undefined one silently computes to nothing
// (two cards had zero padding from --space-5 and --space-10).

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func TestEveryPageLoadsSharedStyles(t *testing.T) {
	names, err := fs.Glob(templateFiles, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		b, _ := fs.ReadFile(templateFiles, name)
		s := string(b)
		if !strings.Contains(s, "<html") {
			continue // fragment
		}
		style := strings.Index(s, "</style>")
		link := strings.Index(s, `href="/static/site.css"`)
		if link < 0 {
			t.Errorf("%s doesn't load /static/site.css", name)
		} else if style >= 0 && link < style {
			t.Errorf("%s loads site.css before its own <style>; it must come after to win", name)
		}
	}
}

func TestCSSVariablesAreDefined(t *testing.T) {
	tokens, err := fs.ReadFile(staticFiles, "static/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	defined := map[string]bool{}
	for _, m := range regexp.MustCompile(`(--[a-z0-9-]+)\s*:`).FindAllStringSubmatch(string(tokens), -1) {
		defined[m[1]] = true
	}
	use := regexp.MustCompile(`var\((--[a-z0-9-]+)`)
	check := func(fsys fs.FS, pattern string) {
		names, _ := fs.Glob(fsys, pattern)
		for _, name := range names {
			b, _ := fs.ReadFile(fsys, name)
			// Variables a file defines for itself count too.
			local := map[string]bool{}
			for _, m := range regexp.MustCompile(`(--[a-z0-9-]+)\s*:`).FindAllStringSubmatch(string(b), -1) {
				local[m[1]] = true
			}
			for _, m := range use.FindAllStringSubmatch(string(b), -1) {
				if !defined[m[1]] && !local[m[1]] {
					t.Errorf("%s uses %s, which tokens.css doesn't define", name, m[1])
				}
			}
		}
	}
	check(templateFiles, "templates/*.html")
	check(staticFiles, "static/*.css")
}

// A project's title is a flex item in the card's header, so one long
// unbroken word (an address in the title, say) sets its narrowest width:
// on a phone the title ran past the card and the page scrolled sideways
// (measured at 375px with an address in the title: the project page was
// 701px wide, the coding page 589px). Both pages share the header.
func TestProjectTitle_WrapsALongWord(t *testing.T) {
	sheet, err := fs.ReadFile(staticFiles, "static/site.css")
	if err != nil {
		t.Fatal(err)
	}
	if !cssGives(string(sheet), ".card-header h2", "overflow-wrap: anywhere") {
		t.Error("site.css has no rule that breaks long words in .card-header h2 (overflow-wrap: anywhere)")
	}
	for _, name := range []string{"templates/project.html", "templates/coding.html"} {
		page, err := fs.ReadFile(templateFiles, name)
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`<div class="card-header">\s*<h2>\{\{\.Title\}\}</h2>`).Match(page) {
			t.Errorf("%s: the title is no longer an h2 in .card-header, so the rule misses it", name)
		}
	}
}
