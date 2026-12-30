package site

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"runtime"
	"strconv"
	"strings"
)

// Passwords are stored as "pbkdf2-sha512$rounds$salt$key". The Arc version
// stored an unsalted SHA-512 hash, which is replaced when its user logs in.

const legacyPrefix = "(stdin)= " // the output of openssl

// passwordRounds makes guessing slow: 210,000 is what OWASP recommends. It can
// be raised at any time, since each hash includes its own number.
var passwordRounds = 210_000

// hashing limits how many passwords are hashed at once, so that logging in
// can't use up all processors.
var hashing = make(chan struct{}, max(1, runtime.NumCPU()-1))

func pbkdf2Key(pw string, salt []byte, rounds int) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	key, err := pbkdf2.Key(sha512.New, pw, salt, rounds, 32)
	if err != nil {
		panic(err)
	}
	return key
}

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt) // never fails
	b64 := base64.RawURLEncoding.EncodeToString
	return fmt.Sprintf("pbkdf2-sha512$%d$%s$%s", passwordRounds, b64(salt), b64(pbkdf2Key(pw, salt, passwordRounds)))
}

func checkPassword(hash, pw string) bool {
	if strings.HasPrefix(hash, legacyPrefix) {
		h := sha512.Sum512([]byte(pw))
		return subtle.ConstantTimeCompare([]byte(hash), []byte(legacyPrefix+hex.EncodeToString(h[:]))) == 1
	}
	p := strings.Split(hash, "$")
	if len(p) != 4 || p[0] != "pbkdf2-sha512" {
		return false
	}
	rounds, err := strconv.Atoi(p[1])
	salt, err2 := base64.RawURLEncoding.DecodeString(p[2])
	key, err3 := base64.RawURLEncoding.DecodeString(p[3])
	return err == nil && err2 == nil && err3 == nil && rounds > 0 && len(key) == 32 &&
		subtle.ConstantTimeCompare(key, pbkdf2Key(pw, salt, rounds)) == 1
}

// unlocked runs something slow without holding up other visitors. Anything
// that was read from the site before can have changed after it.
func (r *request) unlocked(f func()) {
	r.mu.Unlock()
	defer r.mu.Lock()
	f()
}

// passwordOK checks a password and replaces an old hash.
func (r *request) passwordOK(user, pw string) bool {
	old, ok, upgraded := r.passwords[user], false, ""
	if old == "" {
		return false
	}
	r.unlocked(func() {
		if ok = checkPassword(old, pw); ok && strings.HasPrefix(old, legacyPrefix) {
			upgraded = hashPassword(pw)
		}
	})
	if !ok || r.passwords[user] != old {
		return false
	}
	if upgraded != "" {
		r.passwords[user] = upgraded
		r.store.SaveMap("hpw", r.passwords)
	}
	return true
}

// setPassword changes a password and ends everything that depended on the old
// one: all sessions of the user, and links to reset the password.
func (r *request) setPassword(user, pw string) {
	var h string
	r.unlocked(func() { h = hashPassword(pw) })
	r.passwords[user] = h
	r.store.SaveMap("hpw", r.passwords)
	r.endSessions(user)
	for k, x := range r.resets {
		if x.user == user {
			delete(r.resets, k)
		}
	}
	r.limits.loginUser.forget(user)
}

// Limits on guessing passwords, sending mail and creating accounts.

// limiter allows a number of uses per key in a period of time.
type limiter struct {
	max    int
	period int64 // seconds
	used   map[string][]int64
}

func newLimiter(max int, period int64) *limiter {
	return &limiter{max, period, map[string][]int64{}}
}

func (l *limiter) current(key string, now int64) []int64 {
	u := l.used[key]
	for len(u) > 0 && now-u[0] >= l.period {
		u = u[1:]
	}
	return u
}

// use counts one use of a key, unless that is one too many.
func (l *limiter) use(key string, now int64) bool {
	u := l.current(key, now)
	if len(u) >= l.max {
		return false
	}
	l.used[key] = append(u, now)
	return true
}

func (l *limiter) forget(key string) { delete(l.used, key) }

// refund takes back the last use.
func (l *limiter) refund(key string) {
	if u := l.used[key]; len(u) > 0 {
		l.used[key] = u[:len(u)-1]
	}
}

func (l *limiter) prune(now int64) {
	for k := range l.used {
		if len(l.current(k, now)) == 0 {
			delete(l.used, k)
		}
	}
}

type limits struct {
	loginIP, loginUser, signupIP, resetIP, resetUser *limiter
}

func newLimits() limits {
	return limits{
		loginIP:   newLimiter(10, 15*60),
		loginUser: newLimiter(30, 60*60), // an attacker can use many addresses
		signupIP:  newLimiter(10, 60*60),
		resetIP:   newLimiter(10, 60*60),
		resetUser: newLimiter(3, 60*60),
	}
}

func (l limits) prune(now int64) {
	for _, x := range []*limiter{l.loginIP, l.loginUser, l.signupIP, l.resetIP, l.resetUser} {
		x.prune(now)
	}
}

const msgManyLogins = "Too many failed attempts. Please try again later."

// tryPassword is passwordOK with a limit on guesses. It returns what to tell
// the user, or "". Attempts count from the start, so that trying many at the
// same time doesn't help.
func (r *request) tryPassword(user, pw, wrong string) string {
	ip := network(r.ip)
	if !r.limits.loginIP.use(ip, r.now()) {
		return msgManyLogins
	}
	if r.passwords[user] == "" {
		return wrong
	}
	if !r.limits.loginUser.use(user, r.now()) {
		return msgManyLogins
	}
	if !r.passwordOK(user, pw) {
		return wrong
	}
	r.limits.loginIP.refund(ip)
	r.limits.loginUser.refund(user)
	return ""
}
