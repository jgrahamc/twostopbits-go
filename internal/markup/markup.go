// Package markup holds the text rules of the site: the small markdown dialect
// used for comments, HTML escaping, and URL helpers.
package markup

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FromForm converts text submitted in a form to stored HTML. Links are only
// generated when links is true.
func FromForm(s string, links bool) string {
	s = strings.ReplaceAll(EscapeTags(s), "\r", "")
	return Markdown(strings.TrimRightFunc(s, unicode.IsSpace), 60, links)
}

// Markdown renders the site's markdown: blank lines separate paragraphs,
// indented paragraphs are code, *asterisks* are italics and URLs are linked
// (with their text cut to maxURL characters). s must already be escaped.
func Markdown(text string, maxURL int, links bool) string {
	s := []rune(text)
	var b strings.Builder
	italic := false
	for i := 0; i < len(s); i++ {
		if start, spaces, ok := indentedCode(s, i); ok {
			from := start - spaces
			end := codeEnd(s, from)
			b.WriteString("<p><pre><code>" + string(s[from:end]) + "</code></pre>")
			i = end - 1
			continue
		}
		if next, ok := paragraphBreak(s, i); ok {
			if i > 0 {
				b.WriteString("<p>")
			}
			i = next - 1
			continue
		}
		if s[i] == '*' && (italic || i == len(s)-1 ||
			!unicode.IsSpace(s[i+1]) && slices.Contains(s[i+1:], '*')) {
			if italic {
				b.WriteString("</i>")
			} else {
				b.WriteString("<i>")
			}
			italic = !italic
			continue
		}
		if links && s[i] == 'h' && (hasPrefix(s[i:], "http://") || hasPrefix(s[i:], "https://")) {
			end := urlEnd(s, i)
			url := CleanURL(string(s[i:end]))
			fmt.Fprintf(&b, `<a href="%s" rel="nofollow">%s</a>`, url, Ellipsize(url, maxURL))
			i = end - 1
			continue
		}
		b.WriteRune(s[i])
	}
	return b.String()
}

func hasPrefix(s []rune, p string) bool {
	return len(s) >= len(p) && string(s[:len(p)]) == p
}

// indentedCode reports whether a code block follows the whitespace at i:
// a blank line (or the start of the text) and then at least two spaces.
func indentedCode(s []rune, i int) (start, spaces int, ok bool) {
	newlines := 0
	if i == 0 {
		newlines = 2
	}
	for ; i < len(s); i++ {
		switch {
		case !unicode.IsSpace(s[i]):
			return i, spaces, newlines > 1 && spaces > 1
		case s[i] == '\n':
			newlines, spaces = newlines+1, 0
		default:
			spaces++
		}
	}
	return 0, 0, false
}

// codeEnd returns the end of the code block starting at i: the first newline
// that is followed by an unindented line, or the end of the text.
func codeEnd(s []rune, i int) int {
	for ; i < len(s); i++ {
		if len(s)-i > 2 && s[i] == '\n' && !unicode.IsSpace(s[i+1]) {
			return i
		}
	}
	return i
}

func paragraphBreak(s []rune, i int) (next int, ok bool) {
	newlines := 0
	if i == 0 {
		newlines = 1
	}
	for ; ; i++ {
		if !unicode.IsSpace(s[i]) || i == len(s)-1 {
			return i, newlines > 1
		}
		if s[i] == '\n' {
			newlines++
		}
	}
}

func openDelim(c rune) bool  { return strings.ContainsRune("<([{", c) }
func closeDelim(c rune) bool { return strings.ContainsRune(">)]}", c) }

// urlEnd returns the index just past the URL starting at i. Trailing
// punctuation is excluded, but a closing delimiter that balances an earlier
// opening one is kept.
func urlEnd(s []rune, i int) int {
	inDelim := false
	for ; ; i++ {
		c := s[i]
		space, punct := unicode.IsSpace(c), unicode.IsPunct(c)
		if i == len(s)-1 {
			if closeDelim(c) && inDelim || !closeDelim(c) && !punct && !space && !openDelim(c) {
				return i + 1
			}
			return i
		}
		next := s[i+1]
		nextSpace := unicode.IsSpace(next)
		if space || punct && nextSpace ||
			(nextSpace || unicode.IsPunct(next)) && (openDelim(c) || closeDelim(c) && !inDelim) {
			return i
		}
		inDelim = openDelim(c) || inDelim && !closeDelim(c)
	}
}

// Unmarkdown turns stored HTML back into the text a user would have typed.
func Unmarkdown(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		rest := s[i:]
		switch {
		case strings.HasPrefix(rest, "<p>"):
			if i > 0 {
				b.WriteString("\n\n")
			}
			i += 3
			continue
		case strings.HasPrefix(rest, "<i>"):
			b.WriteByte('*')
			i += 3
			continue
		case strings.HasPrefix(rest, "</i>"):
			b.WriteByte('*')
			i += 4
			continue
		case strings.HasPrefix(rest, `<a href="`):
			url, tail, ok := strings.Cut(rest[9:], `"`)
			if ok {
				b.WriteString(url)
				if _, after, ok := strings.Cut(tail, "</a>"); ok {
					tail = after
				}
				i = len(s) - len(tail)
				continue
			}
		case strings.HasPrefix(rest, "<pre><code>"):
			if code, after, ok := strings.Cut(rest[11:], "</code></pre>"); ok {
				b.WriteString(code)
				i = len(s) - len(after)
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

var (
	tagEscaper  = strings.NewReplacer("<", "&#60;", ">", "&#62;", "&", "&#38;")
	attrEscaper = strings.NewReplacer("<", "&#60;", ">", "&#62;", `"`, "&#34;", "&", "&#38;")
	htmlEscaper = strings.NewReplacer("<", "&#60;", ">", "&#62;", `"`, "&#34;", "'", "&#39;", "&", "&#38;")
)

// EscapeTags escapes <, > and &.
func EscapeTags(s string) string { return tagEscaper.Replace(s) }

// EscapeAttr escapes s for a double-quoted attribute.
func EscapeAttr(s string) string { return attrEscaper.Replace(s) }

// Escape escapes s for use anywhere in HTML or XML.
func Escape(s string) string { return htmlEscaper.Replace(s) }

// StripTags removes everything between < and >.
func StripTags(s string) string {
	inTag := false
	return strings.Map(func(c rune) rune {
		switch {
		case c == '<':
			inTag = true
		case c == '>':
			inTag = false
		case !inTag:
			return c
		}
		return -1
	}, s)
}

// CleanURL removes the characters that could end an attribute or tag.
func CleanURL(s string) string {
	return strings.Map(func(c rune) rune {
		if c == '"' || c == '<' || c == '>' {
			return -1
		}
		return c
	}, s)
}

// ValidURL reports whether s is an acceptable http or https URL.
func ValidURL(s string) bool {
	l := strings.ToLower(s)
	return utf8.RuneCountInString(s) > 10 && !strings.ContainsAny(s, `<>"`) &&
		(strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://"))
}

// Countries whose sites are registered one level down, as in example.co.uk.
var multiTLD = strings.Fields(`uk jp au in ph tr za my nz br mx th sg id pk eg il at pl`)

// Hosts where each subdomain is a separate site.
var longDomains = strings.Fields(`blogspot wordpress livejournal blogs typepad weebly
	posterous blog-city supersized dreamhosters eurekster blogsome edogo blog com`)

// SiteName returns the part of a URL's host that identifies the site, such as
// example.com or example.co.uk, or "" if there is none.
func SiteName(url string) string {
	if !ValidURL(url) {
		return ""
	}
	url = strings.ReplaceAll(url, " ", "")
	parts := strings.FieldsFunc(url, func(c rune) bool { return c == '/' || c == '?' })
	if len(parts) < 2 {
		return ""
	}
	host := strings.FieldsFunc(parts[1], func(c rune) bool { return c == '.' })
	n := len(host)
	if n == 0 {
		return ""
	}
	if strings.Trim(host[n-1], "0123456789") == "" {
		return strings.Join(host, ".") // an IP address
	}
	if n >= 3 && host[n-3] != "www" &&
		(slices.Contains(multiTLD, host[n-1]) || slices.Contains(longDomains, host[n-2])) {
		return strings.Join(host[n-3:], ".")
	}
	if n >= 2 {
		return strings.Join(host[n-2:], ".")
	}
	return ""
}

// Ellipsize cuts s to limit characters, marking the cut with "...".
func Ellipsize(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "..."
}

// Plural returns a phrase such as "1 point" or "3 points".
func Plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
