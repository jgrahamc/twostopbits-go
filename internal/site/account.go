package site

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jgrahamc/twostopbits-go/internal/markup"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

const (
	minPassword = 8 // of new passwords
	maxPassword = 200
)

var msgBadPassword = fmt.Sprintf("Passwords should be between %d and %d characters long. Please choose another.", minPassword, maxPassword)

func goodPassword(pw string) bool {
	return utf8.RuneCountInString(pw) >= minPassword && len(pw) <= maxPassword
}

// goodEmail also refuses anything that could add headers to an email.
func goodEmail(e string) bool {
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && len(e) <= 254
}

// emailOf is where mail for a user goes: the address in their profile, or the
// one they signed up with.
func (s *Site) emailOf(user string) string {
	if e := s.profile(user).Email; goodEmail(e) {
		return e
	}
	return s.emails[user]
}

func (s *Site) setEmail(user, email string) {
	s.emails[user] = email
	s.store.SaveMap("emails", s.emails)
	s.updateProfile(user, func(p *store.Profile) { p.Email = email })
}

// loginPage shows the forms for logging in and creating an account. next says
// how to continue: with a page (goto), a vote (for, dir) or a comment (parent,
// text).
func (r *request) loginPage(msg string, next url.Values) {
	var fields string
	for _, k := range []string{"goto", "for", "dir", "parent", "text"} {
		if next.Get(k) != "" {
			fields += hidden(k, next.Get(k))
		}
	}
	const user = `<table border=0><tr><td>username:</td><td><input type=text name="u" size=20></td></tr><tr><td>password:</td><td><input type=password name="p" size=20></td></tr>`
	r.layout("Login", "Login", localURL(next.Get("goto")), func() {
		if msg != "" {
			r.w(msg, "\n<br><br>")
		}
		r.w(`<b>Login</b><br><br><form method=post action="login">`, fields, user, "</table><br>", submitButton("login"),
			`<br><br><div><a href="/forgotpw">Forgot your password?</a></div></form><br><br>`,
			`<b>Create Account</b><br><br><form method=post action="signup">`, fields, user,
			`<tr><td>email:</td><td><input type=text name="e" size=20></td></tr></table><br>`, submitButton("signup"), "</form>")
	})
}

func loginOp(r *request) { r.loginPage("", goTo(r.arg("goto"))) }

func loginPost(r *request) {
	user := r.arg("u")
	rec := loginRecord{r.now(), r.ip, markup.Ellipsize(user, 30)}
	add := func(l *[]loginRecord) {
		*l = append(*l, rec)
		*l = (*l)[max(0, len(*l)-1000):]
	}
	if msg := r.tryPassword(user, r.arg("p"), "Bad login."); msg != "" {
		add(&r.stats.badLogins)
		r.loginPage(msg, r.args)
		return
	}
	add(&r.stats.goodLogins)
	r.loggedIn(user)
}

func signupPost(r *request) {
	user, pw, email := r.arg("u"), r.arg("p"), r.arg("e")
	if msg := r.badAccount(user, pw, email); msg != "" {
		r.loginPage(msg, r.args)
		return
	}
	if !r.limits.signupIP.use(network(r.ip), r.now()) {
		r.loginPage("Too many new accounts. Please try again later.", r.args)
		return
	}
	var hash string
	r.unlocked(func() { hash = hashPassword(pw) })
	if msg := r.badAccount(user, pw, email); msg != "" { // taken in the meantime
		r.loginPage(msg, r.args)
		return
	}
	r.passwords[user] = hash
	r.store.SaveMap("hpw", r.passwords)
	r.ensureProfile(user)
	r.setEmail(user, email)
	r.loggedIn(user)
}

// badAccount returns why an account can't be created, or "".
func (s *Site) badAccount(user, pw, email string) string {
	n := utf8.RuneCountInString(user)
	if !goodName(user) || n < 2 || n > 15 {
		return "Usernames can only contain letters, digits, dashes and underscores, and should be between 2 and 15 characters long. Please choose another."
	}
	// Names of admins without an account and of users without a password are
	// taken too, or anybody could get their rights by signing up.
	same := func(u string) bool { return strings.EqualFold(u, user) }
	if hasKey(s.passwords, same) || hasKey(s.profiles, same) || hasKey(s.admins, same) {
		return "That username is taken. Please choose another."
	}
	if !goodPassword(pw) {
		return msgBadPassword
	}
	if !goodEmail(email) {
		return "Please provide an email, in case you need your password emailed to you."
	}
	return ""
}

func hasKey[V any](m map[string]V, f func(string) bool) bool {
	for k := range m {
		if f(k) {
			return true
		}
	}
	return false
}

// endSessions logs a user out everywhere.
func (r *request) endSessions(user string) {
	delete(r.cookies, r.cookieOf[user])
	delete(r.cookieOf, user)
	r.store.SaveMap("cooks", r.cookies)
}

const cookieLength = 20

// startSession logs the visitor in.
func (r *request) startSession(user string) {
	c := r.cookieOf[user]
	if len(c) < cookieLength { // none, or a short one from the Arc version
		delete(r.cookies, c)
		c = randomString(cookieLength)
		r.cookies[c], r.cookieOf[user] = user, c
		r.store.SaveMap("cooks", r.cookies)
	}
	r.cookie = &http.Cookie{
		Name: "user", Value: c, Path: "/", Expires: time.Date(2038, 1, 17, 19, 14, 7, 0, time.UTC),
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.http.TLS != nil || r.http.Header.Get("X-Forwarded-Proto") == "https",
	}
	r.user = user
}

// loggedIn starts a session and continues with what the user was doing.
func (r *request) loggedIn(user string) {
	r.startSession(user)
	r.ensureProfile(user)
	r.event(r.ip, user, "login")

	if i, dir := r.item(r.arg("for")), r.arg("dir"); i != nil && (dir == "up" || dir == "down") && r.canVote(user, i, dir) {
		r.vote(user, r.ip, i, dir)
		r.event(r.ip, user, "vote", i.ID, dir)
	}
	if i := r.item(r.arg("parent")); i != nil && r.commentsOpen(i) {
		r.addCommentPage(i, localURL(r.arg("goto")), r.arg("text"), "")
		return
	}
	r.redirect(localURL(r.arg("goto")))
}

// logoutOp logs the user out everywhere.
func logoutOp(r *request) {
	if r.user == "" {
		r.w("You were not logged in.")
		return
	}
	if !r.checkAuth() {
		return
	}
	r.endSessions(r.user)
	r.cookie = &http.Cookie{Name: "user", Path: "/", MaxAge: -1}
	r.redirect("news")
}

func whoamiOp(r *request) {
	if r.user == "" {
		r.w("You are not logged in. ", link("Log in", "login"), ".")
	} else {
		r.w(r.user, " at ", strings.NewReplacer("<", "", ">", "", "&", "").Replace(r.ip))
	}
}

// Changing the password while logged in

func (r *request) resetPage(msg string) {
	r.layout("Reset Password", "Reset Password", "resetpw", func() {
		if msg != "" {
			r.w(msg)
		} else if blank(r.emailOf(r.user)) {
			r.w("Before you do this, please add your email address to your ", underlink("profile", "user?id="+r.user),
				". Otherwise you could lose your account if you mistype your new password.")
		}
		r.w(`<br><br><form method=post action="resetpw">`, r.authField(),
			`Current password: <input type=password name="old" size=20><br><br>`, passwordInput, submitButton("reset"), "</form>")
	})
}

const passwordInput = `New password: <input type=password name="p" size=20> `

func resetPost(r *request) {
	if !r.checkAuth() {
		return
	}
	if !goodPassword(r.arg("p")) {
		r.resetPage(msgBadPassword)
		return
	}
	if msg := r.tryPassword(r.user, r.arg("old"), "Your current password is wrong."); msg != "" {
		r.resetPage(msg + ` If you forgot it, ` + link("get a link by email", "forgotpw") + ".")
		return
	}
	r.setPassword(r.user, r.arg("p"))
	r.startSession(r.user)
	r.redirect("news")
}

// Resetting a forgotten password by email

type reset struct {
	user    string
	expires int64
}

func forgotOp(r *request) {
	r.layout("", "Forgot Password", "forgotpw", func() {
		r.w(`<b>What's your username?</b><form method=post action="forgotpw">`, textInput("u", "", 20), submitButton("Send reset email"), "</form>")
	})
}

func forgotPost(r *request) {
	user := r.arg("u")
	if !r.limits.resetIP.use(network(r.ip), r.now()) {
		r.message(msgManyLogins)
		return
	}
	email := r.emailOf(user)
	if email == "" || r.passwords[user] == "" {
		r.message("You didn't provide a valid email. Please create a fresh account.")
		return
	}
	if !r.limits.resetUser.use(user, r.now()) {
		r.message("We've already emailed you several links. Please check your spam folder, or try again in an hour.")
		return
	}
	key := randomString(32)
	r.resets[key] = reset{user, r.now() + 60*60}
	send := r.sendMail
	go func() { // mail servers can be slow, and the site is locked here
		body := strings.TrimSuffix(siteURL, "/") + "/newpw?key=" + key
		if err := send(email, "Reset your password", body); err != nil {
			log.Printf("ERROR: password reset email to %s: %v", user, err)
		}
	}()
	r.message("We've emailed you a link. Please click on it within the next hour to reset your password.<br><br>If you don't see it, check your spam folder.")
}

func (r *request) resetKey() (reset, bool) {
	x, ok := r.resets[r.arg("key")]
	if !ok || r.now() > x.expires {
		r.message("Unknown or expired link.")
		return x, false
	}
	return x, true
}

func (r *request) newPasswordPage(msg string) {
	r.layout("", "Reset Password", "news", func() {
		r.w(msg, `<form method=post action="newpw">`, hidden("key", r.arg("key")), passwordInput, submitButton("update"), "</form>")
	})
}

func newPasswordOp(r *request) {
	if _, ok := r.resetKey(); ok {
		r.newPasswordPage("")
	}
}

func newPasswordPost(r *request) {
	x, ok := r.resetKey()
	if !ok {
		return
	}
	if !goodPassword(r.arg("p")) {
		r.newPasswordPage(msgBadPassword)
		return
	}
	delete(r.resets, r.arg("key")) // first, so that it can't be used twice
	r.setPassword(x.user, r.arg("p"))
	r.message("Password changed. " + link("Try logging in now.", "login"))
}

// smtpMail sends mail through the server in the file app-email, which holds
// the sender's address, the server, and the user name and password for it.
func (s *Site) smtpMail(to, subject, body string) error {
	c, err := s.store.LoadWords("app-email")
	if err != nil {
		return err
	}
	if len(c) < 4 {
		return errors.New("app-email is missing or incomplete")
	}
	// Parsing the address also makes sure it can't add headers.
	addr, err := mail.ParseAddress(to)
	if err != nil {
		return err
	}
	server := c[1]
	if !strings.Contains(server, ":") {
		server += ":25"
	}
	host, _, err := net.SplitHostPort(server)
	if err != nil {
		return err
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nDate: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
		c[0], addr.Address, time.Now().Format(time.RFC1123Z), subject, body)
	return smtp.SendMail(server, smtp.PlainAuth("", c[2], c[3], host), c[0], []string{addr.Address}, []byte(msg))
}
