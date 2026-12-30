package site

import (
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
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
)

const minPassword = 4

var msgShortPassword = fmt.Sprintf("Passwords should be at least %d characters long. Please choose another.", minPassword)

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

func hashPassword(pw string) string {
	h := sha512.Sum512([]byte(pw))
	return "(stdin)= " + hex.EncodeToString(h[:]) // the prefix is from openssl
}

func (s *Site) passwordOK(user, pw string) bool {
	h := s.passwords[user]
	return h != "" && subtle.ConstantTimeCompare([]byte(h), []byte(hashPassword(pw))) == 1
}

func (s *Site) setPassword(user, pw string) {
	s.passwords[user] = hashPassword(pw)
	s.store.SaveMap("hpw", s.passwords)
}

func loginPost(r *request) {
	user := r.arg("u")
	rec := loginRecord{r.now(), r.ip, user}
	add := func(l *[]loginRecord) {
		*l = append(*l, rec)
		*l = (*l)[max(0, len(*l)-1000):]
	}
	if !goodName(user) || !r.passwordOK(user, r.arg("p")) {
		add(&r.stats.badLogins)
		r.loginPage("Bad login.", r.args)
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
	r.setPassword(user, pw)
	r.emails[user] = email
	r.store.SaveMap("emails", r.emails)
	r.loggedIn(user)
}

// badAccount returns why an account can't be created, or "".
func (s *Site) badAccount(user, pw, email string) string {
	n := utf8.RuneCountInString(user)
	if !goodName(user) || n < 2 || n > 15 {
		return "Usernames can only contain letters, digits, dashes and underscores, and should be between 2 and 15 characters long. Please choose another."
	}
	for u := range s.passwords {
		if strings.EqualFold(u, user) {
			return "That username is taken. Please choose another."
		}
	}
	if utf8.RuneCountInString(pw) < minPassword {
		return msgShortPassword
	}
	if utf8.RuneCountInString(email) < 6 {
		return "Please provide an email, in case you need your password emailed to you."
	}
	return ""
}

// loggedIn sets the login cookie and continues with what the user was doing.
func (r *request) loggedIn(user string) {
	c := r.cookieOf[user]
	if c == "" {
		c = randomString(20)
		r.cookies[c], r.cookieOf[user] = user, c
		r.store.SaveMap("cooks", r.cookies)
	}
	r.cookie = &http.Cookie{
		Name: "user", Value: c, Path: "/", Expires: time.Date(2038, 1, 17, 19, 14, 7, 0, time.UTC),
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.http.TLS != nil || r.http.Header.Get("X-Forwarded-Proto") == "https",
	}
	r.user = user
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
	delete(r.cookies, r.cookieOf[r.user])
	delete(r.cookieOf, r.user)
	r.store.SaveMap("cooks", r.cookies)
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
		} else if blank(r.profile(r.user).Email) {
			r.w("Before you do this, please add your email address to your ", underlink("profile", "user?id="+r.user),
				". Otherwise you could lose your account if you mistype your new password.")
		}
		r.w(`<br><br><form method=post action="resetpw">`, r.authField(), passwordInput, submitButton("reset"), "</form>")
	})
}

const passwordInput = `New password: <input type=password name="p" size=20> `

func resetPost(r *request) {
	if !r.checkAuth() {
		return
	}
	if utf8.RuneCountInString(r.arg("p")) < minPassword {
		r.resetPage(msgShortPassword)
		return
	}
	r.setPassword(r.user, r.arg("p"))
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
	email := r.emails[user]
	if email == "" {
		r.message("You didn't provide a valid email. Please create a fresh account.")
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
	if utf8.RuneCountInString(r.arg("p")) < minPassword {
		r.newPasswordPage(msgShortPassword)
		return
	}
	r.setPassword(x.user, r.arg("p"))
	delete(r.resets, r.arg("key"))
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
