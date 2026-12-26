package main

import "strings"

// notePart is a run of a note's words, or an address on GitHub among
// them, which the page draws as a link.
type notePart struct{ Text, Href string }

// noteParts splits a note from the coding service into words and
// links, in order; the parts' texts, joined, are the note again. The
// service's notes are trusted for their words, not for where a link
// may lead, so one thing only becomes a link: an address on GitHub
// over https that is nothing but a path and stands as a word of its
// own. A sentence's closing marks stay outside it. An address with
// more to it (a query, markup, another host in front) stays words,
// whole: a link to a part of it would lead somewhere the note didn't
// say.
func noteParts(s string) []notePart {
	var out []notePart
	words := func(t string) {
		if t != "" {
			out = append(out, notePart{Text: t})
		}
	}
	done := 0 // s[:done] is in out
	for from := 0; ; {
		i := strings.Index(s[from:], githubPrefix)
		if i < 0 {
			break
		}
		start := from + i
		path := start + len(githubPrefix)
		end := path
		for end < len(s) && addressByte(s[end]) {
			end++
		}
		// A full stop that ends the sentence isn't the address's; the
		// prefix's own slash stops this.
		for s[end-1] == '.' {
			end--
		}
		from = end
		if end == path || start > 0 && !opensAddress(s[start-1]) || !closesAddress(s[end:]) {
			continue
		}
		words(s[done:start])
		out = append(out, notePart{Text: s[start:end], Href: s[start:end]})
		done = end
	}
	words(s[done:])
	return out
}

// addressByte is a character a linked address may hold after the
// host: enough for GitHub's pages, and nothing a browser reads as the
// start of a query, a fragment, another host or markup.
func addressByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '/' || c == '-' || c == '_' || c == '.'
}

func spaceByte(c byte) bool { return c == ' ' || c == '\n' || c == '\t' || c == '\r' }

// opensAddress is what may stand right before an address.
func opensAddress(c byte) bool { return spaceByte(c) || c == '(' }

// closesAddress reports whether what follows an address ends it as a
// word: nothing, a space, or closing marks and then one of those.
func closesAddress(rest string) bool {
	i := 0
	for i < len(rest) && strings.IndexByte(".,;:!?)", rest[i]) >= 0 {
		i++
	}
	return i == len(rest) || spaceByte(rest[i])
}
