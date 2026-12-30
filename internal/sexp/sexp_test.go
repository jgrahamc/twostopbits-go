package sexp

import (
	"io"
	"reflect"
	"testing"
)

func TestRead(t *testing.T) {
	for in, want := range map[string]any{
		`nil`: nil, `()`: nil, `12`: int64(12), `-3`: int64(-3), `0.5`: .5, `.5`: .5, `1e3`: 1000.0, `13/4`: 3.25,
		`up`: Sym("up"), `|12|`: Sym("12"), `a|b c|d`: Sym("ab cd"), `ignored/karma`: Sym("ignored/karma"), `-`: Sym("-"),
		`"a\n\t\"\\é\u00E9\x41\101"`:     "a\n\t\"\\éé" + "AA",
		"; comment\n((a \"x\") (b nil))": List{List{Sym("a"), "x"}, List{Sym("b"), nil}},
	} {
		got, err := Read(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Read(%s) = %#v, %v; want %#v", in, got, err, want)
		}
	}
	for _, in := range []string{`(a`, `"a`, `)`, `|a`, `"\q"`} {
		if v, err := Read(in); err == nil || err == io.EOF {
			t.Errorf("Read(%s) = %#v, %v; want an error", in, v, err)
		}
	}
	if _, err := Read(" \n"); err != io.EOF {
		t.Errorf("empty input: %v", err)
	}
}

func TestRoundTrip(t *testing.T) {
	v := List{Sym("abc"), Sym("12345678"), Sym("1e234567"), Sym("a|b"), Sym(""), Sym("x y"), Sym("nil2"),
		"tab\t nl\n cr\r nul\x00 esc\x1b del\x7f \"q\" \\ é日本", int64(-5), .5, 1e21, 3.0, nil, List{nil, List{"x"}}}
	got, err := Read(Write(v))
	if err != nil || !reflect.DeepEqual(got, v) {
		t.Errorf("got  %#v\nwant %#v\n%v\n%s", got, v, err, Write(v))
	}
}

func FuzzRead(f *testing.F) {
	f.Add(`((id 1) (text "a\nb") (type |x y|))`)
	f.Fuzz(func(t *testing.T, s string) {
		v, err := Read(s)
		if err != nil {
			return
		}
		if again, err := Read(Write(v)); err != nil || !reflect.DeepEqual(v, again) {
			t.Errorf("%q: %#v became %#v (%v)", s, v, again, err)
		}
	})
}
