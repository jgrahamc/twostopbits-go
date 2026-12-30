package site

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jgrahamc/twostopbits-go/internal/markup"
	"github.com/jgrahamc/twostopbits-go/internal/sexp"
)

// Text that is written to a page unescaped is always one of: a constant, a
// checked name, tag or number, or stored HTML that was escaped on input.
// Titles and profile fields have had < and > removed on input.

const bar = " | "

func link(text, to string) string { return `<a href="` + to + `">` + text + `</a>` }

func underlink(text, to string) string { return link("<u>"+text+"</u>", to) }

func hidden(name, value string) string {
	return `<input type=hidden name="` + name + `" value="` + markup.EscapeAttr(value) + `">`
}

func textInput(name, value string, size int) string {
	return fmt.Sprintf(`<input type=text name="%s" value="%s" size=%d>`, name, markup.EscapeAttr(value), size)
}

func submitButton(text string) string { return `<input type=submit value="` + text + `">` }

func textarea(name string, rows, cols int, text string) string {
	// Browsers drop one newline at the start of a textarea.
	if strings.HasPrefix(text, "\n") {
		text = "\n" + text
	}
	return fmt.Sprintf(`<textarea name="%s" rows=%d cols=%d>%s</textarea>`, name, rows, cols, text)
}

func menu(name string, choices []string, selected string) string {
	b := `<select name="` + name + `">`
	for _, c := range choices {
		if c == selected {
			b += "<option selected>" + c + "</option>"
		} else {
			b += "<option>" + c + "</option>"
		}
	}
	return b + "</select>"
}

func row(cells ...string) string {
	return "<tr><td>" + strings.Join(cells, "</td><td>") + "</td></tr>"
}

func spaceRow(height int) string { return fmt.Sprintf(`<tr style="height:%dpx"></tr>`, height) }

const spacedTable = `<table style="border-spacing: 7px 0px;">`

func right(text string) string { return "<td align=right>" + text + "</td>" }

func urlEncode(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c < 128 && alphaDigit(rune(c)) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02x", c)
		}
	}
	return b.String()
}

// Forms that edit a set of fields.

type fieldType int

const (
	textField   fieldType = iota
	titleField            // text that can't be blank
	urlField              // a URL or nothing
	intField              // an integer
	posField              // an integer above 0
	numField              // any number
	mdField               // markdown
	mdPlain               // markdown without links
	yesNoField            // "yes" or ""
	choiceField           // one of choices
	colorField            // rrggbb or nothing
	symsField             // symbols
	wordsField            // words, in a large box
	htmlField             // shown as it is, never editable
)

type field struct {
	kind       fieldType
	name       string
	value      string
	view, edit bool
	choices    []string
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func validColor(c string) bool {
	_, err := strconv.ParseUint(c, 16, 32)
	return len(c) == 6 && err == nil
}

// input returns the form control for a field.
func (f field) input() string {
	text := func(size int) string {
		value := ""
		if f.value != "" || f.kind != textField {
			value = ` value="` + markup.EscapeAttr(f.value) + `"`
		}
		return fmt.Sprintf(`<input type=text name="%s"%s size=%d>`, f.name, value, size)
	}
	area := func(s string) string {
		rows := 4 + max(1+strings.Count(s, "\n"), int(math.Floor(float64(utf8.RuneCountInString(s))/55+.5)))
		return fmt.Sprintf("<textarea cols=60 rows=%d wrap=virtual name=\"%s\">\n%s</textarea>", rows, f.name, s)
	}
	switch f.kind {
	case intField, posField, numField:
		return text(16)
	case mdField, mdPlain:
		return area(markup.Unmarkdown(f.value))
	case wordsField:
		return area(markup.EscapeTags(f.value))
	case yesNoField:
		return menu(f.name, []string{"yes", "no"}, f.value)
	case choiceField:
		return menu(f.name, f.choices, f.value)
	}
	return text(60)
}

// parse checks a submitted value and converts it to the form that is stored.
func (f field) parse(v string) (string, bool) {
	number := func() (float64, bool) {
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return n, err == nil && math.Abs(n) < 1e15
	}
	switch f.kind {
	case textField:
		return markup.StripTags(v), len(v) <= lineLimit*4
	case titleField:
		return markup.StripTags(v), !blank(v)
	case urlField:
		if blank(v) {
			return "", true
		}
		return v, markup.ValidURL(v) && len(v) <= urlLimit
	case intField, posField:
		n, ok := number()
		n = math.RoundToEven(n)
		return strconv.FormatFloat(n, 'f', 0, 64), ok && (f.kind == intField || n > 0)
	case numField:
		n, ok := number()
		return strconv.FormatFloat(n, 'g', -1, 64), ok
	case mdField, mdPlain:
		return markup.FromForm(v, f.kind == mdField), !tooLong(v)
	case yesNoField:
		return v, v == "yes" || v == "no"
	case choiceField:
		for _, c := range f.choices {
			if v == c {
				return v, true
			}
		}
	case colorField:
		v = strings.TrimPrefix(strings.TrimSpace(v), "#")
		return v, v == "" || validColor(v)
	case symsField:
		_, err := sexp.ReadAll(v)
		return v, err == nil
	case wordsField:
		return v, true
	}
	return "", false
}

// fieldForm writes a form for a set of fields. hidden is added to the form.
func (r *request) fieldForm(action string, fields []field, hidden ...string) {
	editable := false
	r.w(`<form method=post action="`, action, `">`, strings.Join(hidden, ""), r.authField(), "<table border=0>")
	for _, f := range fields {
		if !f.view {
			continue
		}
		value := f.value
		if f.edit {
			value = f.input()
			editable = true
		}
		r.w("<tr><td valign=top>", f.name, ":</td><td>", value, "</td></tr>\n")
	}
	r.w("</table>")
	if editable {
		r.w("<br>", submitButton("update"))
	}
	r.w("</form>")
}

// readFields calls set for every field that was submitted with a valid value.
func (r *request) readFields(fields []field, set func(name, value string)) {
	for _, f := range fields {
		if f.edit && r.args.Has(f.name) {
			if v, ok := f.parse(r.arg(f.name)); ok {
				set(f.name, v)
			}
		}
	}
}

func (r *request) authField() string {
	if t := r.token(); t != "" {
		return hidden("token", t)
	}
	return ""
}
