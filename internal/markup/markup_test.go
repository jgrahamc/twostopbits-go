package markup

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jgrahamc/twostopbits-go/internal/sexp"
)

// The files in testdata hold inputs with the results of the original Arc code.
// ARC_MARKDOWN and ARC_URLS can name larger files of the same form.

func golden(t *testing.T, env, file string, check func(in string, want []string)) {
	if f := os.Getenv(env); f != "" {
		file = f
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	cases, err := sexp.ReadAll(string(b))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		var s []string
		for _, x := range c.(sexp.List) {
			v, _ := x.(string)
			s = append(s, v)
		}
		check(s[0], s[1:])
	}
	t.Logf("%d cases", len(cases))
}

func TestMarkdownLikeArc(t *testing.T) {
	golden(t, "ARC_MARKDOWN", "testdata/markdown", func(in string, want []string) {
		got := []string{FromForm(in, true), FromForm(in, false), Unmarkdown(FromForm(in, true))}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("result %d for %q\n got %q\nwant %q", i, in, got[i], want[i])
			}
		}
	})
}

func TestURLsLikeArc(t *testing.T) {
	golden(t, "ARC_URLS", "testdata/urls", func(in string, want []string) {
		valid := ""
		if ValidURL(in) {
			valid = "t"
		}
		got := SiteName(in)
		if last := got[strings.LastIndex(got, ".")+1:]; got != "" && strings.Trim(last, "0123456789") == "" {
			// Arc shows the parts of an IP address in reverse.
			parts := strings.Split(got, ".")
			slices.Reverse(parts)
			got = strings.Join(parts, ".")
		}
		if got != want[0] {
			t.Errorf("SiteName(%q) = %q, want %q", in, got, want[0])
		}
		if valid != want[1] {
			t.Errorf("ValidURL(%q) = %q, want %q", in, valid, want[1])
		}
		if got := Ellipsize(in, 10); got != want[3] {
			t.Errorf("Ellipsize(%q) = %q, want %q", in, got, want[3])
		}
	})
}

func TestStoredTextIsSafe(t *testing.T) {
	for in, want := range map[string]string{
		`<script>alert(1)</script>`:           `&#60;script&#62;alert(1)&#60;/script&#62;`,
		`http://a.com/"onmouseover="alert(1)`: `<a href="http://a.com/onmouseover=alert(1)" rel="nofollow">http://a.com/onmouseover=alert(1)</a>`,
		`javascript:alert(1)`:                 `javascript:alert(1)`,
	} {
		if got := FromForm(in, true); got != want {
			t.Errorf("FromForm(%q) = %q, want %q", in, got, want)
		}
	}
}
