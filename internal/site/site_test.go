package site

import (
	"bufio"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jgrahamc/twostopbits-go/internal/store"
)

func init() { passwordRounds = 1000 } // tests don't have to be slow

func legacyHash(pw string) string {
	h := sha512.Sum512([]byte(pw))
	return legacyPrefix + hex.EncodeToString(h[:])
}

type tester struct {
	*testing.T
	dir   string
	site  *Site
	clock int64
}

func newTester(t *testing.T, files map[string]string) *tester {
	x := &tester{T: t, dir: t.TempDir(), clock: 1_800_000_000}
	os.WriteFile(filepath.Join(x.dir, "admins"), []byte("admin\n"), 0o644)
	for name, text := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(x.dir, name)), 0o755)
		os.WriteFile(filepath.Join(x.dir, name), []byte(text), 0o644)
	}
	x.restart()
	return x
}

// restart loads the site again from its files.
func (x *tester) restart() {
	x.Helper()
	st, err := store.Open(x.dir)
	if err != nil {
		x.Fatal(err)
	}
	if x.site, err = New(st, Options{}); err != nil {
		x.Fatal(err)
	}
	x.site.now = func() int64 { return x.clock }
}

// browser is one visitor's browser.
type browser struct {
	x      *tester
	ip     string
	cookie string
}

func (x *tester) visitor() *browser {
	x.clock++
	return &browser{x: x, ip: fmt.Sprintf("10.0.%d.%d", x.clock/250%250, x.clock%250)}
}

func (x *tester) signup(name string) *browser {
	x.Helper()
	v := x.visitor()
	if name == "admin" { // nobody can sign up with the name of an admin
		delete(x.site.admins, name)
		defer func() { x.site.admins[name] = true }()
	}
	if r := v.post("signup", "u", name, "p", "secret123", "e", name+"@example.com"); r.Code != 302 {
		x.Fatalf("signup %s: %d %s", name, r.Code, r.Body)
	}
	return v
}

func (v *browser) do(r *http.Request) *httptest.ResponseRecorder {
	r.RemoteAddr = v.ip + ":1234"
	if v.cookie != "" {
		r.AddCookie(&http.Cookie{Name: "user", Value: v.cookie})
	}
	w := httptest.NewRecorder()
	v.x.site.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		v.cookie = c.Value
	}
	return w
}

func (v *browser) get(path string) string {
	return v.do(httptest.NewRequest("GET", "/"+strings.TrimPrefix(path, "/"), nil)).Body.String()
}

func (v *browser) post(path string, args ...string) *httptest.ResponseRecorder {
	q := url.Values{}
	for i := 0; i < len(args); i += 2 {
		q.Set(args[i], args[i+1])
	}
	r := httptest.NewRequest("POST", "/"+path, strings.NewReader(q.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return v.do(r)
}

func (v *browser) token() string { return v.x.site.token(v.x.site.cookies[v.cookie]) }

// send posts with the token that the site's own forms contain.
func (v *browser) send(path string, args ...string) *httptest.ResponseRecorder {
	return v.post(path, append(args, "token", v.token())...)
}

// click follows the first link with a text.
func (v *browser) click(page, text string) string {
	v.x.Helper()
	m := regexp.MustCompile(`<a [^>]*href="([^"]*)"[^>]*>` + text + `<`).FindStringSubmatch(v.get(page))
	if m == nil {
		v.x.Fatalf("no link %q on %s", text, page)
	}
	return v.get(html.UnescapeString(m[1]))
}

func (v *browser) story(title, u, text, tags string) *store.Item {
	v.x.Helper()
	r := v.send("submit", "t", title, "u", u, "x", text, "tg", tags, "y", "")
	if r.Header().Get("Location") != "newest" {
		v.x.Fatalf("submit %q: %d %s", title, r.Code, r.Body)
	}
	return v.x.site.items[v.x.site.maxID]
}

func (v *browser) comment(parent *store.Item, text string) *store.Item {
	v.x.Helper()
	if r := v.send("comment", "parent", itoa(parent.ID), "text", text, "whence", "news"); r.Code != 302 {
		v.x.Fatalf("comment: %d %s", r.Code, r.Body)
	}
	return v.x.site.items[v.x.site.maxID]
}

func (x *tester) contains(page, want string) {
	x.Helper()
	if !strings.Contains(page, want) {
		x.Errorf("missing %q in %s", want, page)
	}
}

func (x *tester) lacks(page, bad string) {
	x.Helper()
	if strings.Contains(page, bad) {
		x.Errorf("unexpected %q in %s", bad, page)
	}
}

func TestPostingAndRestart(t *testing.T) {
	x := newTester(t, nil)
	alice, bob := x.signup("alice"), x.signup("bob")
	s := alice.story("my <b>first</b> story", "http://example.com/one", "", "C64 demo c64")
	c := bob.comment(s, "nice *one*\r\n\r\n<script>")
	bob.click("item?id=1", `<div class="votearrow">`)

	x.restart()
	page := x.visitor().get("item?id=1")
	x.contains(page, "My first story")
	x.contains(page, "nice <i>one</i><p>&#60;script&#62;")
	x.contains(page, `<a href="/tag?q=c64">c64</a> <a href="/tag?q=demo">demo</a>`)
	x.contains(page, "2 points")
	if c.Parent != 1 || x.site.profile("alice").Karma != 2 {
		t.Errorf("parent %d, karma %d", c.Parent, x.site.profile("alice").Karma)
	}
	x.contains(alice.get("user?id=alice"), "reset password") // the cookie still works
}

func TestSubmitChecks(t *testing.T) {
	x := newTester(t, nil)
	a := x.signup("alice")
	for _, c := range []struct{ title, url, text, year, tags, want string }{
		{"", "http://example.com/1", "", "", "", msgRetry},
		{"T", "example.com", "", "", "", msgRetry},
		{"T", "javascript:alert(document.cookie)", "", "", "", msgRetry},
		{strings.Repeat("é", 81), "http://example.com/1", "", "", "", "Please make title"},
		{"T", "", " ", "", "", "both be blank"},
		{"T", "http://example.com/1", "", "99", "", msgBadYear},
		{"T", "http://example.com/1", "", "", "a b c d e f g h i", msgTooMany},
		{"T", "http://example.com/1", "", "", "a-b", msgBadTags},
		{"T", "http://example.com/1", "", "", "abcdefghijklmnopq", msgLongTags},
	} {
		r := a.send("submit", "t", c.title, "u", c.url, "x", c.text, "y", c.year, "tg", c.tags)
		x.contains(r.Body.String(), c.want)
	}
	if len(x.site.items) != 0 {
		t.Errorf("%d items were created", len(x.site.items))
	}
	// Submitting a known URL votes for it.
	a.story("One", "http://example.com/1", "", "")
	r := x.signup("bob")
	if to := r.send("submit", "t", "Two", "u", "http://example.com/1").Header().Get("Location"); to != "item?id=1" {
		t.Errorf("duplicate went to %q", to)
	}
	if n := x.site.items[1].Score; n != 2 {
		t.Errorf("score %d", n)
	}
}

func TestVoting(t *testing.T) {
	x := newTester(t, nil)
	alice, bob, admin := x.signup("alice"), x.signup("bob"), x.signup("admin")
	s := alice.story("T", "http://example.com/1", "", "")
	c := alice.comment(s, "hm")

	x.lacks(bob.get("item?id=1"), "downvote") // not enough karma
	x.site.profiles["bob"].Karma = 201
	page := bob.get("item?id=1")
	x.contains(page, "vote?for=2&dir=down&")
	bob.get("vote?for=2&dir=down&by=bob&whence=news&token=" + bob.token())
	if c.Score != 0 || x.site.profile("alice").Karma != 0 {
		t.Errorf("after a downvote: score %d, karma %d", c.Score, x.site.profile("alice").Karma)
	}
	x.contains(bob.get("vote?for=2&dir=up&by=bob&token="+bob.token()), "Can't make that vote.")
	x.contains(admin.get("vote?for=2&dir=up&by=admin&token=wrong"), "User mismatch.")
	x.contains(admin.get("vote?for=2&dir=up"), "User mismatch.")
	if c.Score != 0 {
		t.Errorf("score %d", c.Score)
	}

	// Three downvotes of the same user in a row are the last ones to count.
	for range 4 {
		c := alice.comment(s, "again")
		bob.get(fmt.Sprintf("vote?for=%d&dir=down&by=bob&token=%s", c.ID, bob.token()))
	}
	if n := x.site.items[x.site.maxID].Score; n != 1 {
		t.Errorf("a grudge vote counted: score %d", n)
	}
}

func TestLoginContinuesWhatWasStarted(t *testing.T) {
	x := newTester(t, nil)
	s := x.signup("alice").story("T", "http://example.com/1", "", "")
	x.signup("bob")

	v := x.visitor()
	page := v.get("vote?for=1&dir=up&whence=newest")
	x.contains(page, "You have to be logged in to vote.")
	x.contains(page, `name="for" value="1"`)
	r := v.post("login", "u", "bob", "p", "secret123", "for", "1", "dir", "up", "goto", "newest")
	if r.Header().Get("Location") != "newest" || s.Score != 2 {
		t.Errorf("went to %q, score %d", r.Header().Get("Location"), s.Score)
	}

	v = x.visitor()
	page = v.post("comment", "parent", "1", "text", `my "long" </textarea> text`).Body.String()
	x.contains(page, "You have to be logged in to comment.")
	x.contains(page, `value="my &#34;long&#34; &#60;/textarea&#62; text"`)
	page = v.post("login", "u", "bob", "p", "secret123", "parent", "1", "text", "my </textarea> text").Body.String()
	x.contains(page, "my &#60;/textarea&#62; text</textarea>")

	x.contains(v.post("login", "u", "bob", "p", "wrong", "goto", "ask").Body.String(), "Bad login.")
	x.contains(v.post("signup", "u", "BOB", "p", "secret123", "e", "a@example.com").Body.String(), "That username is taken.")
	x.contains(v.post("signup", "u", "../bob", "p", "secret123", "e", "a@example.com").Body.String(), "Usernames can only")
}

func TestForgedRequestsAreRefused(t *testing.T) {
	x := newTester(t, nil)
	alice, admin := x.signup("alice"), x.signup("admin")
	alice.story("T", "", "text", "")
	for _, op := range []string{"kill?id=1", "nuke?id=1", "lock?id=1", "flag?id=1", "note?id=1", "banip?ip=1.2.3.4&ban=yes", "bansite?site=a.com&kind=kill", "logout?"} {
		for _, token := range []string{"", "&token=x", "&token=" + alice.token()} {
			x.contains(admin.get(op+token), "users don't match")
		}
	}
	for _, args := range [][]string{
		{"edit", "id", "1", "title", "X"}, {"user", "id", "alice", "auth", "1"}, {"delete", "id", "1", "b", "Yes"},
		{"resetpw", "p", "hacked"}, {"newsadmin", "comment-kill", "a"}, {"killall", "id", "alice"}, {"scrubrules", "from", "a", "to", "b"},
		{"newpage", "title", "x"},
	} {
		x.contains(admin.post(args[0], args[1:]...).Body.String(), "users don't match")
	}
	admin.post("submit", "t", "Forged", "u", "http://example.com/2")
	admin.post("comment", "parent", "1", "text", "forged")
	i := x.site.items[1]
	if len(x.site.items) != 1 || !i.Live() || i.Title != "T" || len(i.Flags)+len(i.Keys) > 0 || len(x.site.bannedIPs)+len(x.site.bannedSites) > 0 {
		t.Errorf("a forged request changed something: %+v", i)
	}
}

func TestPermissions(t *testing.T) {
	x := newTester(t, nil)
	alice, bob, admin := x.signup("alice"), x.signup("bob"), x.signup("admin")
	s := alice.story("T", "", "text", "")
	for _, op := range []string{"kill", "nuke", "lock", "newsadmin", "killed", "badips", "banip?ip=1", "newpage", "topips"} {
		x.contains(bob.get(op+"?id=1&token="+bob.token()), "Please log in as an")
	}
	bob.send("edit", "id", "1", "title", "Hacked", "score", "99")
	bob.send("delete", "id", "1", "b", "Yes")
	bob.send("user", "id", "alice", "email", "bob@example.com")
	bob.send("user", "id", "bob", "karma", "999", "auth", "1", "about", "hi")
	alice.send("edit", "id", "1", "title", "Mine", "score", "99", "url", "http://x.com/12345", "dead", "yes")
	p := x.site.profile("bob")
	if s.Title != "Mine" || s.Score != 1 || s.URL != "" || s.Dead || s.Deleted || p.Karma != 1 || p.Auth != 0 || p.About != "hi" || x.site.profile("alice").Email != "alice@example.com" {
		t.Errorf("wrong changes: %+v %+v", s, p)
	}
	x.contains(bob.get("saved?id=alice"), "Can't display that.")

	admin.send("user", "id", "bob", "auth", "1", "karma", "50")
	if p.Auth != 1 || p.Karma != 50 {
		t.Errorf("admin could not change %+v", p)
	}
	// An admin's edit locks the item for its author, and so does time.
	admin.send("edit", "id", "1", "title", "By admin")
	x.lacks(alice.get("item?id=1"), ">edit<")
	s.Keys = nil
	x.contains(alice.get("item?id=1"), ">edit<")
	x.clock += 15 * 24 * 60 * 60
	x.lacks(alice.get("item?id=1"), ">edit<")
}

func TestDeadAndDeleted(t *testing.T) {
	x := newTester(t, nil)
	alice, bob, admin := x.signup("alice"), x.signup("bob"), x.signup("admin")
	alice.story("Secret title", "http://bad.com/1", "", "tag1")
	admin.click("item?id=1", "nuke")
	for _, page := range []string{"news", "newest", "item?id=1", "submitted?id=alice", "search?q=secret", "tag?q=tag1", "from?site=bad.com", "rss", "follow?subject=alice", "ask", "best"} {
		x.lacks(bob.get(page), "Secret title")
	}
	x.contains(alice.get("newest"), "Secret title") // its author isn't told
	x.contains(admin.get("killed"), "[dead]")
	if x.site.banned("bad.com") != "ignore" || !x.site.ignored("alice") {
		t.Error("nuke did not ban")
	}
	// A banned user's comments start out dead.
	s := bob.story("Fine", "http://good.com/1", "", "")
	if c := alice.comment(s, "hello"); !c.Dead {
		t.Error("comment of a banned user is live")
	}
	admin.click("item?id=1", "un-nuke")
	x.contains(bob.get("newest"), "Secret title")
	if x.site.banned("bad.com") != "" || x.site.ignored("alice") {
		t.Error("un-nuke did not lift the ban")
	}

	alice.send("delete", "id", "1", "b", "Yes", "whence", "news")
	x.lacks(alice.get("newest"), "Secret title")
	x.contains(admin.get("newest"), "[deleted]")
}

func (s *Site) banned(site string) string { return banKind(s.bannedSites[site]) }

func TestReflectedInputIsEscaped(t *testing.T) {
	x := newTester(t, nil)
	admin := x.signup("admin")
	admin.story("T", "", "text", "")
	const evil = `"><script>alert(1)</script>`
	e := url.QueryEscape(evil)
	for _, v := range []*browser{x.visitor(), admin} {
		for _, page := range []string{"search?q=", "tag?q=", "year?q=", "from?site=", "login?goto=", "submitlink?t=x&u=", "submitlink?u=x&t=", "reply?id=1&whence=",
			"vote?for=1&dir=up&whence=", "user?id=", "threads?id=", "submitted?id=", "item?id=", "follow?subject=", "delete?id=1&whence=", "badsites?site=", "badips?ip=", "newpw?key=", "page?id="} {
			x.lacks(v.get(page+e), "<script>alert")
		}
		x.lacks(v.post("submit", "t", evil, "u", evil, "tg", evil, "y", evil, "x", evil).Body.String(), "<script>alert")
		x.lacks(v.post("login", "u", evil, "p", evil, "goto", evil, "text", evil, "for", evil).Body.String(), "<script>alert")
	}
	x.lacks(admin.get("badlogins"), "<script>alert")
	admin.ip = evil
	x.lacks(admin.get("topips")+admin.get("whoami"), "<script>alert")
}

func TestRedirectsStayOnTheSite(t *testing.T) {
	for in, want := range map[string]string{
		"item?id=1": "item?id=1", "/page?id=2": "/page?id=2", "newest": "newest", "threads?id=a&p=2": "threads?id=a&p=2",
		"": "news", "http://evil.com": "news", "//evil.com": "news", `/\evil.com`: "news", `\\evil.com`: "news",
		"javascript:alert(1)": "news", "a\r\nSet-Cookie: x=1": "news", " //evil.com": "news", `x"y`: "news",
	} {
		if got := localURL(in); got != want {
			t.Errorf("localURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPaging(t *testing.T) {
	x := newTester(t, nil)
	a := x.signup("alice")
	for n := range 65 {
		a.story(fmt.Sprintf("Story %03d.", n), fmt.Sprintf("http://example.com/%d", n), "", "t")
	}
	for _, list := range []string{"newest", "tag?q=t"} {
		page, seen := a.get(list), 0
		for n := 1; ; n++ {
			seen += strings.Count(page, `class="items-list-item"`)
			if !strings.Contains(page, ">More<") {
				if n != 3 {
					t.Errorf("%s has %d pages", list, n)
				}
				break
			}
			m := regexp.MustCompile(`href="([^"]*)" rel="nofollow">More`).FindStringSubmatch(page)
			page = a.get(m[1])
			x.contains(page, fmt.Sprintf(`start="%d"`, n*30))
		}
		if seen != 65 {
			t.Errorf("%s shows %d stories", list, seen)
		}
	}
	a.get("newest?p=99999999999999999999")
	a.get("newest?p=-1")
}

func TestPasswordReset(t *testing.T) {
	x := newTester(t, nil)
	x.signup("alice")
	sent := make(chan string, 1)
	x.site.sendMail = func(to, _, body string) error { sent <- to + " " + body; return nil }
	v := x.visitor()
	v.post("forgotpw", "u", "alice")
	to, link, _ := strings.Cut(<-sent, " ")
	if to != "alice@example.com" {
		t.Errorf("sent to %s", to)
	}
	_, key, _ := strings.Cut(link, "key=")
	x.contains(v.get("newpw?key="+key), "New password")
	x.contains(v.post("newpw", "key", key, "p", "new password").Body.String(), "Password changed.")
	x.contains(v.post("newpw", "key", key, "p", "another").Body.String(), "expired")
	if !checkPassword(x.site.passwords["alice"], "new password") {
		t.Error("the password is unchanged")
	}
	v.post("forgotpw", "u", "alice")
	_, key, _ = strings.Cut(<-sent, "key=")
	x.clock += 3601
	x.contains(v.get("newpw?key="+key), "expired")
	x.contains(v.get("newpw?key="), "expired")
}

func TestMail(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		in, all := bufio.NewScanner(c), ""
		data := false
		fmt.Fprint(c, "220 test\r\n")
		for in.Scan() {
			line := in.Text()
			all += line + "\n"
			switch {
			case data && line != ".":
			case strings.HasPrefix(line, "EHLO"):
				fmt.Fprint(c, "250-test\r\n250 AUTH PLAIN\r\n")
			case strings.HasPrefix(line, "AUTH"):
				fmt.Fprint(c, "235 ok\r\n")
			case line == "DATA":
				data = true
				fmt.Fprint(c, "354 go\r\n")
			case line == "QUIT":
				fmt.Fprint(c, "221 bye\r\n")
				got <- all
				return
			default:
				data = false
				fmt.Fprint(c, "250 ok\r\n")
			}
		}
	}()
	x := newTester(t, map[string]string{"app-email": "from@example.com\n" + `"` + l.Addr().String() + `"` + "\nme\n1234\n"})
	if err := x.site.smtpMail("alice@example.com", "Hello", "the body"); err != nil {
		t.Fatal(err)
	}
	m := <-got
	x.contains(m, "RCPT TO:<alice@example.com>")
	x.contains(m, "Subject: Hello")
	x.contains(m, "the body")
	if x.site.smtpMail("a@example.com\r\nBcc: b@example.com", "x", "y") == nil {
		t.Error("accepted an address with a header in it")
	}
}

func TestAbuseLimits(t *testing.T) {
	v := &visitors{}
	v.init()
	now := int64(1000)
	count := func(n int, every int64) (ok int) {
		for i := range n {
			if v.allow("a", now) {
				ok++
			}
			if every > 0 && i%int(every) == 0 {
				now++
			}
		}
		return
	}
	if n := count(250, 0); n != 250 {
		t.Errorf("%d of the first 250 requests were allowed", n)
	}
	now += 60
	if n := count(100, 2); n != 100 { // 2 per second
		t.Errorf("%d of 100 slow requests were allowed", n)
	}
	now += 60
	if n := count(100, 0); n > 30 {
		t.Errorf("%d of 100 requests at once were allowed", n)
	}
	now += 3600
	if v.allow("a", now) {
		t.Error("an attacker is allowed again")
	}
	if !v.allow("b", now) {
		t.Error("another visitor is refused")
	}
}

func TestNoprocrast(t *testing.T) {
	x := newTester(t, nil)
	a := x.signup("alice")
	a.send("user", "id", "alice", "noprocrast", "yes", "maxvisit", "10", "minaway", "60")
	x.lacks(a.get("news"), "Get back to work!")
	x.clock += 9 * 60
	x.lacks(a.get("news"), "Get back to work!")
	x.clock += 2 * 60
	x.contains(a.get("news"), "use the site again in 59 minutes")
	x.clock += 61 * 60
	x.lacks(a.get("news"), "Get back to work!")
}

func TestCommentDelay(t *testing.T) {
	x := newTester(t, nil)
	a := x.signup("alice")
	s := a.story("T", "", "text", "")
	a.send("user", "id", "alice", "delay", "5")
	a.comment(s, "thinking")
	x.contains(a.get("item?id=1"), "thinking")
	x.lacks(x.visitor().get("item?id=1"), "thinking")
	x.clock += 301
	x.contains(x.visitor().get("item?id=1"), "thinking")
}

func TestTagMerge(t *testing.T) {
	x := newTester(t, nil)
	a := x.signup("alice")
	s := a.story("T", "", "text", "retro games gaming z80")
	x.site.mergeTags()
	if s.Tags != "game retro z80" {
		t.Errorf("tags are %q", s.Tags)
	}
	if n := x.site.tagCounts()["game"]; n != 1 {
		t.Errorf("game is counted %d times", n)
	}
}

func TestPolls(t *testing.T) {
	x := newTester(t, map[string]string{
		"story/1": `((id 1) (type poll) (title "Poll: best CPU") (by "alice") (time 1799999000) (score 1) (parts (2 3)))`,
		"story/2": `((id 2) (type pollopt) (text "Z80") (by "alice") (parent 1) (time 1799999000) (score 1))`,
		"story/3": `((id 3) (type pollopt) (text "6502") (by "alice") (parent 1) (time 1799999000) (score 1))`,
	})
	a, bob := x.signup("alice"), x.signup("bob")
	x.contains(bob.get("item?id=1"), "Z80")
	bob.get("vote?for=3&dir=up&by=bob&token=" + bob.token())
	a.send("addopt", "id", "1", "x", "68000")
	bob.send("addopt", "id", "1", "x", "nope")
	x.contains(bob.get("news"), "best CPU")
	if p := x.site.items[1]; x.site.items[3].Score != 2 || !slices.Equal(p.Parts, []int{2, 3, 4}) || x.site.profile("alice").Karma != 1 {
		t.Errorf("%+v", p)
	}
}

// TestOldData checks that odd things in old files are read and kept.
func TestOldData(t *testing.T) {
	x := newTester(t, map[string]string{
		"story/7":       `((oldfield (1 "x")) (year nil) (id 7) (type story) (title "Demo (1984)") (by "gone") (time 1799999000) (url "http://example.com/x") (votes nil) (score 3) (keys (rally)) (kids (8 9)))`,
		"story/8":       `((id 8) (type comment`,
		"story/9.tmp":   `((`,
		"profile/alice": `((id "alice") (created 1700000000) (karma 7) (avg 13/9) (weight 0.5) (ignore nil) (theme 0) (custom t))`,
		"vote/alice":    `((7 (1799999000 "1.1.1.1" "alice" up 0)))`,
		"hpw":           `(("alice" "` + legacyHash("pw12") + `"))`,
		"cooks":         `((|12345678| "alice"))`,
		"banned-sites":  `(("bad.com" (ignore "admin" 1700000000 nil)))`,
	})
	v := x.visitor()
	v.cookie = "12345678"
	x.contains(v.get("user?id=alice"), "personal data")
	x.contains(v.get("item?id=7"), ">Demo</a>")
	x.contains(v.get("newest"), "1984")
	x.contains(v.get("user?id=gone"), "No such user.")
	b, _ := os.ReadFile(filepath.Join(x.dir, "story/7"))
	x.contains(string(b), `(oldfield (1 "x"))`)
	if b, _ := os.ReadFile(filepath.Join(x.dir, "story/8")); string(b) != `((id 8) (type comment` {
		t.Error("a damaged file was changed")
	}
	if i := x.site.newItem(&store.Item{Type: store.Comment}); i.ID != 9 {
		t.Errorf("the new id is %d", i.ID)
	}
	if x.site.votesOf("alice")[7].Dir != "up" || x.site.banned("bad.com") != "ignore" {
		t.Error("votes or bans are missing")
	}
}

// TestEveryOp opens every page as every kind of visitor.
func TestEveryOp(t *testing.T) {
	x := newTester(t, nil)
	alice, admin := x.signup("alice"), x.signup("admin")
	s := alice.story("T", "http://example.com/1", "", "a")
	alice.comment(s, "c")
	for name := range ops {
		x.site.visitors.init() // don't run into the limits
		for _, v := range []*browser{x.visitor(), alice, admin} {
			for _, q := range []string{"", "?id=1", "?id=2", "?id=x", "?id=alice", "?q=a&site=a&subject=alice"} {
				for _, method := range []string{"GET", "HEAD", "POST", "PUT"} {
					if name == "logout" && v != admin {
						continue
					}
					if r := v.do(httptest.NewRequest(method, "/"+name+q, nil)); r.Code >= 500 || r.Code == 429 {
						t.Errorf("%s /%s%s: %d", method, name, q, r.Code)
					}
				}
			}
		}
	}
	for _, f := range []string{"news.js", "default.css", "dark.css", "Z80.png", "favicon.ico", "robots.txt"} {
		if r := x.visitor().do(httptest.NewRequest("GET", "/"+f, nil)); r.Code != 200 {
			t.Errorf("/%s: %d", f, r.Code)
		}
	}
	for _, f := range []string{"/../main.go", "/static/news.js", "/submit.html"} {
		if r := x.visitor().do(httptest.NewRequest("GET", f, nil)); r.Code != 404 {
			t.Errorf("%s: %d", f, r.Code)
		}
	}
}

func TestSearch(t *testing.T) {
	x := newTester(t, nil)
	a := x.signup("alice")
	a.story("Learning C++ in 1990", "http://example.com/cpp", "", "")
	a.story("Learning BASIC", "http://example.com/basic", "", "")
	for q, want := range map[string]int{"learning": 2, "learning basic": 1, "c++": 1, "19[89]0": 0, "1990": 1, "example.com": 2, "(": 0, "nothing": 0} {
		if n := strings.Count(a.get(address("search", "q", q)), `class="items-list-item"`); n != want {
			t.Errorf("%q finds %d, want %d", q, n, want)
		}
	}
}

// TestStylesheetsAreComplete checks that everything the stylesheets refer to
// exists. The dark theme once imported a file that didn't.
func TestStylesheetsAreComplete(t *testing.T) {
	for _, theme := range themes {
		b, err := static.ReadFile("static/" + theme + ".css")
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`url\("([^"]*)"\)`).FindAllStringSubmatch(string(b), -1) {
			if !staticExists(m[1]) {
				t.Errorf("%s.css refers to %s, which doesn't exist", theme, m[1])
			}
		}
	}
}

func TestTopColor(t *testing.T) {
	x := newTester(t, nil)
	a := x.signup("alice")
	x.lacks(a.get("user?id=alice"), "topcolor:") // not enough karma
	p := x.site.profiles["alice"]
	p.Karma = topColorKarma + 1
	for _, c := range []struct{ in, saved, style string }{
		{"FF8800", "FF8800", "background-color: #ff8800"},
		{"#102030", "102030", "a:visited { color: #fff; }"},
		{"ffffcc", "ffffcc", "a:visited { color: #000; }"},
		{"red", "ffffcc", "#ffffcc"},       // refused
		{"}</style>", "ffffcc", "#ffffcc"}, // refused
		{"", "", ""},                       // back to the theme
		{siteColor, siteColor, ""},         // what old forms were filled in with
	} {
		a.send("user", "id", "alice", "topcolor", c.in)
		page := a.get("news")
		if p.TopColor != c.saved {
			t.Errorf("%q was saved as %q", c.in, p.TopColor)
		}
		if c.style == "" {
			x.lacks(page, ".topcolor {")
		} else if css := strings.Index(page, ".css"); strings.Index(page, c.style) < css {
			t.Errorf("%q: the style is missing or comes before the theme", c.in)
		}
		x.lacks(x.visitor().get("news"), ".topcolor {")
	}
	p.TopColor = "}</style>" // damaged data
	x.lacks(a.get("news"), "}</style></style>")
	x.lacks(a.get("news"), ".topcolor {")
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestInternetArchive(t *testing.T) {
	x := newTester(t, nil)
	a := x.signup("alice")
	for n := range 60 {
		a.story(fmt.Sprintf("Story %d", n+1), fmt.Sprintf("http://example.com/%d?a=b&c", n+1), "", "")
	}
	a.story("No URL", "", "text", "")

	var asked []string
	status := 200
	setup := func() {
		x.site.archivePause = 0
		x.site.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if status == 0 {
				return nil, errors.New("no connection")
			}
			u := r.URL.Query().Get("url")
			asked = append(asked, u)
			w := httptest.NewRecorder()
			w.WriteHeader(status)
			if u == "http://example.com/60?a=b&c" { // the only one with a copy
				fmt.Fprintf(w, `{"url": "x", "archived_snapshots": {"closest": {"status": "200", "available": true, "url": "http://web.archive.org/web/2026/%s", "timestamp": "2026"}}}`, u)
			} else {
				fmt.Fprint(w, `{"url": "x", "archived_snapshots": {}}`)
			}
			return w.Result(), nil
		})
	}
	setup()
	run := func(want int, first string) {
		t.Helper()
		asked = nil
		x.site.findArchived(context.Background())
		if len(asked) != want || want > 0 && asked[0] != "http://example.com/"+first+"?a=b&c" {
			t.Errorf("asked for %d stories, want %d starting with %s: %v", len(asked), want, first, asked)
		}
	}
	run(25, "60") // the newest first
	x.contains(x.visitor().get("item?id=60"), `| <a href="http://web.archive.org/web/2026/http://example.com/60?a=b&c">ia</a>`)
	x.clock += 3600
	x.restart() // it goes on where it was
	setup()
	run(25, "35")
	x.clock += 3600
	run(10, "10")
	run(0, "") // everything was checked today
	x.clock += 24 * 3600
	run(25, "59") // the longest ago, without the one that was found

	// Errors stop a batch, but the next one goes on with other stories.
	status = 429
	run(3, "34")
	status = 0
	run(0, "")
	status = 200
	run(25, "28")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	asked = nil
	x.site.findArchived(ctx)
	if len(asked) > 1 {
		t.Errorf("went on after it was stopped: %v", asked)
	}
}

func TestPersonalDataIsOnlyYourOwn(t *testing.T) {
	x := newTester(t, nil)
	alice, bob := x.signup("alice"), x.signup("bob")
	bob.ip = "77.88.99.11"
	s := alice.story("Mine", "http://example.com/1", "", "")
	alice.comment(s, "my comment")
	bob.get("vote?for=1&dir=up&by=bob&token=" + bob.token())
	s.Flags, s.Dead, x.site.profiles["alice"].Ignore = []string{"bob"}, true, true
	page := alice.get("personal-data")
	if s.Score != 2 || !json.Valid([]byte(page)) {
		t.Errorf("score %d, data %s", s.Score, page)
	}
	x.contains(page, "http://example.com/1")
	x.contains(page, "my comment")
	x.contains(page, "alice@example.com")
	for _, bad := range []string{"bob", "77.88", "ignore", "dead\":\"t", "flags", "weight"} {
		x.lacks(page, bad)
	}
}

func TestClientIP(t *testing.T) {
	for _, c := range []struct{ peer, cloudflare, forwarded, want string }{
		{"127.0.0.1:99", "5.6.7.8", "1.1.1.1, 5.6.7.8", "5.6.7.8"},
		{"[::1]:99", "2001:db8::1", "", "2001:db8::1"},
		{"172.17.0.2:99", "5.6.7.8", "", "5.6.7.8"},         // cloudflared in a container
		{"127.0.0.1:99", "", "1.1.1.1, 5.6.7.8", "5.6.7.8"}, // another proxy
		{"127.0.0.1:99", "<b>", "x", "127.0.0.1"},
		{"127.0.0.1:99", "::ffff:5.6.7.8", "", "5.6.7.8"},
		{"9.9.9.9:99", "5.6.7.8", "5.6.7.8", "9.9.9.9"}, // not through the tunnel
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer
		if c.cloudflare != "" {
			r.Header.Set("CF-Connecting-IP", c.cloudflare)
		}
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := clientIP(r); got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
	if network("2001:db8:1:2:3::4") != network("2001:db8:1:2:9::9") || network("2001:db8:1:2::1") == network("2001:db8:1:3::1") || network("1.2.3.4") != "1.2.3.4" {
		t.Error("wrong networks")
	}
}

func TestOldBansStillWork(t *testing.T) {
	x := newTester(t, map[string]string{"banned-ips": `(("5.5.5.5, 172.70.1.1" ("admin" 1700000000 nil)) ("6.6.6.6" (nil 1700000000 nil)))`})
	a := x.signup("alice")
	for _, ip := range []string{"5.5.5.5", "6.6.6.6", "7.7.7.7"} {
		a.ip = ip
		if s := a.story("From "+ip, "http://example.com/"+ip, "", ""); s.Dead != (ip != "7.7.7.7") {
			t.Errorf("%s: dead is %v", ip, s.Dead)
		}
	}
}

func TestPasswordGuessing(t *testing.T) {
	x := newTester(t, nil)
	x.signup("alice")
	guess := func(v *browser, pw string) string { return v.post("login", "u", "alice", "p", pw).Body.String() }
	v := x.visitor()
	for range 10 {
		x.contains(guess(v, "wrong"), "Bad login.")
	}
	x.contains(guess(v, "secret123"), msgManyLogins)        // even the right one
	x.lacks(guess(x.visitor(), "secret123"), msgManyLogins) // from elsewhere
	for n := range 20 {
		if n%5 == 0 {
			v = x.visitor()
		}
		x.contains(guess(v, "wrong"), "Bad login.")
	}
	x.contains(guess(x.visitor(), "secret123"), msgManyLogins) // many addresses, one account
	x.clock += 3601
	x.lacks(guess(x.visitor(), "secret123"), msgManyLogins)

	// Logging in successfully is not limited.
	v = x.visitor()
	for range 50 {
		if r := v.post("login", "u", "alice", "p", "secret123"); r.Code != 302 {
			t.Fatal(r.Body)
		}
	}
}

func TestGuessingAtTheSameTime(t *testing.T) {
	x := newTester(t, nil)
	x.signup("alice")
	var checked atomic.Int32
	var wg sync.WaitGroup
	v := x.visitor()
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := *v
			if strings.Contains(b.post("login", "u", "alice", "p", "wrong").Body.String(), "Bad login.") {
				checked.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := checked.Load(); n != 10 {
		t.Errorf("%d guesses were checked", n)
	}
}

func TestChangingThePasswordEndsSessions(t *testing.T) {
	x := newTester(t, nil)
	a := x.signup("alice")
	thief := *a
	x.contains(thief.get("news"), "logout")

	x.contains(a.send("resetpw", "old", "wrong", "p", "new password").Body.String(), "Your current password is wrong.")
	x.contains(a.send("resetpw", "p", "new password").Body.String(), "Your current password is wrong.")
	x.contains(a.send("resetpw", "old", "secret123", "p", "short").Body.String(), "Passwords should be")
	if r := a.send("resetpw", "old", "secret123", "p", "new password"); r.Code != 302 {
		t.Fatal(r.Body)
	}
	x.contains(a.get("news"), "logout") // still logged in here
	x.lacks(thief.get("news"), "logout")
	x.restart()
	x.contains(a.get("news"), "logout")
	x.lacks(thief.get("news"), "logout")

	// The same for a link from an email, which also ends other links.
	sent := make(chan string, 2)
	x.site.sendMail = func(_, _, body string) error { _, k, _ := strings.Cut(body, "key="); sent <- k; return nil }
	v := x.visitor()
	v.post("forgotpw", "u", "alice")
	v.post("forgotpw", "u", "alice")
	k1, k2 := <-sent, <-sent
	x.contains(v.post("newpw", "key", k1, "p", "newer password").Body.String(), "Password changed.")
	x.contains(v.post("newpw", "key", k2, "p", "another password").Body.String(), "expired")
	x.lacks(a.get("news"), "logout")
}

func TestOldPasswordsAreUpgraded(t *testing.T) {
	x := newTester(t, map[string]string{"hpw": `(("alice" "` + legacyHash("pw12") + `") ("bob" "` + legacyHash("pw34") + `"))`, "cooks": `((abcd1234 "alice"))`})
	v := x.visitor()
	x.contains(v.post("login", "u", "alice", "p", "pw34").Body.String(), "Bad login.")
	if !strings.HasPrefix(x.site.passwords["alice"], legacyPrefix) {
		t.Error("a wrong password replaced the hash")
	}
	for range 2 { // with the old hash and with the new one
		if r := v.post("login", "u", "alice", "p", "pw12"); r.Code != 302 {
			t.Fatal(r.Body)
		}
		x.restart()
	}
	if h := x.site.passwords["alice"]; !strings.HasPrefix(h, "pbkdf2-sha512$1000$") {
		t.Errorf("the hash is %s", h)
	}
	if !strings.HasPrefix(x.site.passwords["bob"], legacyPrefix) {
		t.Error("bob's password changed")
	}
	if len(v.cookie) != cookieLength || x.site.cookies["abcd1234"] != "" {
		t.Error("the short cookie from Arc is still in use")
	}
	if a, b := hashPassword("x"), hashPassword("x"); a == b || checkPassword(a, "y") || !checkPassword(a, "x") || checkPassword("", "") || checkPassword("pbkdf2-sha512$1$$", "") {
		t.Error("hashing is broken")
	}
	for _, f := range []string{"hpw", "cooks", "profile/alice"} {
		if i, err := os.Stat(filepath.Join(x.dir, f)); err != nil || i.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, i.Mode(), err)
		}
	}
	if i, _ := os.Stat(x.dir); i.Mode().Perm() != 0o700 {
		t.Errorf("the data directory has mode %v", i.Mode())
	}
}

func TestEmailAddress(t *testing.T) {
	x := newTester(t, map[string]string{"admins": ""})
	a, b := x.signup("alice"), x.signup("bob")
	sent := make(chan string, 9)
	x.site.sendMail = func(to, _, _ string) error { sent <- to; return nil }
	x.contains(a.get("user?id=alice"), `value="alice@example.com"`)

	x.contains(a.send("user", "id", "alice", "email", "new@example.com", "about", "hi").Body.String(), "Please enter your current password.")
	x.contains(a.send("user", "id", "alice", "email", "new@example.com", "pw", "wrong").Body.String(), "Your email was not changed.")
	x.contains(a.send("user", "id", "alice", "email", "x@example.com\r\nBcc: y@example.com", "pw", "secret123").Body.String(), "not a valid email")
	b.send("user", "id", "alice", "email", "bob@example.com", "pw", "secret123")
	if x.site.emailOf("alice") != "alice@example.com" || x.site.profile("alice").About != "hi" {
		t.Errorf("%s, %+v", x.site.emailOf("alice"), x.site.profile("alice"))
	}
	x.lacks(a.send("user", "id", "alice", "email", "alice@example.com", "about", "ho").Body.String(), "current password.") // unchanged
	a.send("user", "id", "alice", "email", "new@example.com", "pw", "secret123")
	x.restart()
	x.site.sendMail = func(to, _, _ string) error { sent <- to; return nil }
	v := x.visitor()
	for range 5 {
		v.post("forgotpw", "u", "alice")
	}
	for range 3 {
		if to := <-sent; to != "new@example.com" {
			t.Errorf("sent to %s", to)
		}
	}
	x.contains(v.post("forgotpw", "u", "alice").Body.String(), "already emailed you")
	if len(sent) > 0 {
		t.Error("too many emails were sent")
	}
}

func TestAdminNamesAreReserved(t *testing.T) {
	x := newTester(t, map[string]string{"profile/carol": `((id "carol") (karma 900) (auth 1))`})
	for _, name := range []string{"admin", "Admin", "carol", "CAROL"} {
		x.contains(x.visitor().post("signup", "u", name, "p", "secret123", "e", "a@example.com").Body.String(), "That username is taken.")
	}
}

func TestLargeInput(t *testing.T) {
	x := newTester(t, nil)
	a := x.signup("alice")
	s := a.story("T", "", "text", "")
	big := strings.Repeat("é", textLimit+1)
	x.contains(a.send("comment", "parent", "1", "text", big).Body.String(), "too long")
	x.contains(a.send("submit", "t", "T", "x", big).Body.String(), "too long")
	x.contains(a.send("submit", "t", "T", "u", "http://example.com/"+strings.Repeat("a", 3000)).Body.String(), "too long")
	x.contains(a.send("edit", "id", "1", "text", big).Body.String(), "too long")
	x.contains(a.send("user", "id", "alice", "about", big).Body.String(), "too long")
	if len(x.site.items) != 1 || s.Text != "text" || x.site.profile("alice").About != "" {
		t.Error("something large was saved")
	}
	if c := a.comment(s, strings.Repeat("é", textLimit)); len(c.Text) != 2*textLimit {
		t.Error("a comment of the maximum size was cut")
	}
	if r := a.post("login", "u", strings.Repeat("a", maxBody)); r.Code != 400 {
		t.Errorf("a huge form: %d", r.Code)
	}
	a.post("login", "u", strings.Repeat("a", 100000))
	if n := len(x.site.stats.badLogins[0].user); n > 40 {
		t.Errorf("%d bytes of a user name were kept", n)
	}
}

func TestSignupLimit(t *testing.T) {
	x := newTester(t, nil)
	v := x.visitor()
	made := 0
	for n := range 15 {
		if v.post("signup", "u", fmt.Sprintf("user%d", n), "p", "secret123", "e", "a@example.com").Code == 302 {
			made++
		}
	}
	if made != 10 || len(x.site.passwords) != 10 {
		t.Errorf("%d accounts were made", made)
	}
}

// TestArcLeftovers checks that temporary files of the Arc version, which can
// be empty, cut off or complete, don't get in the way.
func TestArcLeftovers(t *testing.T) {
	x := newTester(t, map[string]string{
		"profile/Anarchy":                         `((id "Anarchy") (karma 7))`,
		"profile/Anarchy.17886099101788609910934": "",
		"profile/Anarchy.17886099101788609910935": `((id "Anar`,
		"profile/Anarchy.17886099101788609910936": `((id "Anarchy") (karma 3))`,
		"story/1":                              `((id 1) (type story) (title "T") (by "Anarchy") (time 1799999000) (score 1))`,
		"story/1.17886099101788609910934":      "",
		"page/1.17886099101788609910934":       "",
		"vote/Anarchy.17886099101788609910934": "",
	})
	if len(x.site.profiles) != 1 || x.site.profile("Anarchy").Karma != 7 || len(x.site.items) != 1 || len(x.site.pages) != 0 {
		t.Errorf("%d profiles, %d items, %d pages", len(x.site.profiles), len(x.site.items), len(x.site.pages))
	}
	if _, err := os.Stat(filepath.Join(x.dir, "profile/Anarchy.17886099101788609910934")); err != nil {
		t.Error(err)
	}
}

func TestTagGraph(t *testing.T) {
	x := newTester(t, nil)
	x.contains(x.visitor().get("tags"), `{"tags":[],"links":[]}`)
	a := x.signup("alice")
	a.story("One", "http://example.com/1", "", "atari games")
	a.story("Two", "http://example.com/2", "", "games atari z80")
	a.story("Three", "http://example.com/3", "", "atari")
	a.story("Dead", "http://example.com/4", "", "atari z80").Dead = true
	x.contains(x.visitor().get("tags"),
		`{"tags":[["atari",3],["games",2],["z80",1]],"links":[[0,1,2],[0,2,1],[1,2,1]]}`)
	if g := x.site.tagGraph(2); len(g.Tags) != 2 || len(g.Links) != 1 {
		t.Errorf("graph of two tags is %v", g)
	}
}

func TestTrophies(t *testing.T) {
	x := newTester(t, nil)
	x.signup("alice")
	page := x.visitor().get("user?id=alice")
	x.contains(page, `Next trophy: 80 karma`)
	x.lacks(page, "/186.png")
	x.site.profiles["alice"].Karma = 286
	page = x.visitor().get("user?id=alice")
	x.contains(page, "Trophy Case")
	x.contains(page, "/Z80.png")
	x.contains(page, `title="Karma above 286"`)
	x.contains(page, "<span>Next: 386 karma</span>")
	x.lacks(page, "/486.png")
	x.site.profiles["alice"].Karma = 68000
	page = x.visitor().get("user?id=alice")
	x.contains(page, `title="Karma above 68000"`)
	x.lacks(page, "Next trophy")
	for _, b := range badges {
		if !staticExists(b.name + ".png") {
			t.Errorf("badge %s has no image", b.name)
		}
	}
}
