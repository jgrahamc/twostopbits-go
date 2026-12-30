// Package sexp reads and writes the s-expression files that the original Arc
// version of the site used for storage. Only the subset of Racket's datum
// syntax that appears in those files is supported.
//
// Values are represented as:
//
//	nil           the Arc value nil, also the empty list
//	Sym           a symbol
//	string        a string
//	int64         an exact integer
//	float64       any other number (rationals such as 13/9 become floats)
//	List          a non-empty list
package sexp

import (
	"errors"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

// Sym is an Arc symbol.
type Sym string

// List is a non-empty Arc list.
type List []any

type reader struct {
	src []rune
	pos int
}

var errSyntax = errors.New("sexp: syntax error")

// Read parses the first expression in src. It returns io.EOF if there is none.
func Read(src string) (any, error) {
	r := reader{src: []rune(src)}
	return r.read()
}

// ReadAll parses every expression in src.
func ReadAll(src string) (List, error) {
	r := reader{src: []rune(src)}
	var out List
	for {
		v, err := r.read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
}

func (r *reader) skipSpace() {
	for r.pos < len(r.src) {
		c := r.src[r.pos]
		if c == ';' {
			for r.pos < len(r.src) && r.src[r.pos] != '\n' {
				r.pos++
			}
		} else if unicode.IsSpace(c) {
			r.pos++
		} else {
			return
		}
	}
}

func (r *reader) read() (any, error) {
	r.skipSpace()
	if r.pos >= len(r.src) {
		return nil, io.EOF
	}
	switch c := r.src[r.pos]; c {
	case '(':
		r.pos++
		return r.readList()
	case ')', '\'', '`', ',', '[', ']', '{', '}', '#':
		return nil, fmt.Errorf("%w: unexpected %q at %d", errSyntax, c, r.pos)
	case '"':
		r.pos++
		return r.readString()
	}
	return r.readAtom()
}

func (r *reader) readList() (any, error) {
	var out List
	for {
		r.skipSpace()
		if r.pos >= len(r.src) {
			return nil, fmt.Errorf("%w: unterminated list", errSyntax)
		}
		if r.src[r.pos] == ')' {
			r.pos++
			if out == nil {
				return nil, nil
			}
			return out, nil
		}
		v, err := r.read()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
}

func (r *reader) digits(base, max int) (rune, bool) {
	start := r.pos
	for r.pos < len(r.src) && r.pos-start < max {
		if _, err := strconv.ParseUint(string(r.src[r.pos]), base, 8); err != nil {
			break
		}
		r.pos++
	}
	n, err := strconv.ParseUint(string(r.src[start:r.pos]), base, 32)
	return rune(n), err == nil
}

func (r *reader) readString() (any, error) {
	var b strings.Builder
	for r.pos < len(r.src) {
		c := r.src[r.pos]
		r.pos++
		if c == '"' {
			return b.String(), nil
		}
		if c != '\\' {
			b.WriteRune(c)
			continue
		}
		if r.pos >= len(r.src) {
			break
		}
		c = r.src[r.pos]
		r.pos++
		switch c {
		case 'a':
			b.WriteByte(7)
		case 'b':
			b.WriteByte(8)
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'v':
			b.WriteByte(11)
		case 'f':
			b.WriteByte(12)
		case 'r':
			b.WriteByte('\r')
		case 'e':
			b.WriteByte(27)
		case '"', '\'', '\\':
			b.WriteRune(c)
		case '\n': // escaped line break is elided
		case 'x', 'u', 'U':
			n, ok := r.digits(16, map[rune]int{'x': 2, 'u': 4, 'U': 8}[c])
			if !ok {
				return nil, fmt.Errorf("%w: bad \\%c escape", errSyntax, c)
			}
			b.WriteRune(n)
		case '0', '1', '2', '3', '4', '5', '6', '7':
			r.pos--
			n, _ := r.digits(8, 3)
			b.WriteRune(n)
		default:
			return nil, fmt.Errorf("%w: unknown escape \\%c", errSyntax, c)
		}
	}
	return nil, fmt.Errorf("%w: unterminated string", errSyntax)
}

func isDelimiter(c rune) bool {
	return unicode.IsSpace(c) || strings.ContainsRune("()[]{}\"',`;", c)
}

func (r *reader) readAtom() (any, error) {
	var b strings.Builder
	quoted := false
	for r.pos < len(r.src) {
		c := r.src[r.pos]
		if c == '|' {
			quoted = true
			r.pos++
			for r.pos < len(r.src) && r.src[r.pos] != '|' {
				b.WriteRune(r.src[r.pos])
				r.pos++
			}
			if r.pos >= len(r.src) {
				return nil, fmt.Errorf("%w: unterminated |", errSyntax)
			}
			r.pos++
			continue
		}
		if c == '\\' && r.pos+1 < len(r.src) {
			quoted = true
			b.WriteRune(r.src[r.pos+1])
			r.pos += 2
			continue
		}
		if isDelimiter(c) {
			break
		}
		b.WriteRune(c)
		r.pos++
	}
	s := b.String()
	if quoted {
		return Sym(s), nil
	}
	if s == "nil" {
		return nil, nil
	}
	if n, ok := number(s); ok {
		return n, nil
	}
	return Sym(s), nil
}

func number(s string) (any, bool) {
	if s == "" || strings.Trim(s, "0123456789+-./eE") != "" || !strings.ContainsAny(s, "0123456789") {
		return nil, false
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, true
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f, true
	}
	if strings.Contains(s, "/") && !strings.ContainsAny(s, ".eE") {
		if q, ok := new(big.Rat).SetString(s); ok {
			f, _ := q.Float64()
			return f, true
		}
	}
	return nil, false
}

// Write formats v so that both this package and Arc can read it back.
func Write(v any) string {
	var b strings.Builder
	write(&b, v)
	return b.String()
}

func write(b *strings.Builder, v any) {
	switch v := v.(type) {
	case nil:
		b.WriteString("nil")
	case Sym:
		writeSym(b, string(v))
	case string:
		writeString(b, v)
	case int:
		b.WriteString(strconv.Itoa(v))
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
	case float64:
		s := strconv.FormatFloat(v, 'g', -1, 64)
		if !strings.ContainsAny(s, ".e") {
			s += ".0"
		}
		b.WriteString(s)
	case List:
		if len(v) == 0 {
			b.WriteString("nil")
			return
		}
		b.WriteByte('(')
		for i, x := range v {
			if i > 0 {
				b.WriteByte(' ')
			}
			write(b, x)
		}
		b.WriteByte(')')
	default:
		panic(fmt.Sprintf("sexp: cannot write %T", v))
	}
}

// Symbols that don't start with a letter are always quoted, because a random
// id such as 12345678 or 1e234567 would otherwise be read back as a number.
func writeSym(b *strings.Builder, s string) {
	plain := s != ""
	for i, c := range s {
		letter := c < 128 && unicode.IsLetter(c)
		if !(letter || i > 0 && (c < 128 && unicode.IsDigit(c) || c == '-' || c == '_' || c == '/')) {
			plain = false
			break
		}
	}
	if plain {
		b.WriteString(s)
		return
	}
	b.WriteByte('|')
	b.WriteString(strings.ReplaceAll(s, "|", `|\||`))
	b.WriteByte('|')
}

func writeString(b *strings.Builder, s string) {
	const named = "\a\b\t\n\v\f\r\x1b\"\\"
	b.WriteByte('"')
	for _, c := range s {
		if i := strings.IndexRune(named, c); i >= 0 {
			b.WriteByte('\\')
			b.WriteByte(`abtnvfre"\`[i])
		} else if c < 32 || c == 127 {
			fmt.Fprintf(b, `\u%04X`, c)
		} else {
			b.WriteRune(c)
		}
	}
	b.WriteByte('"')
}
