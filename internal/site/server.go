package site

import (
	"bytes"
	"crypto/hmac"
	crand "crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"net/netip"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed static
var static embed.FS

const maxBody = 256 << 10 // bytes in a form

var staticTypes = map[string]string{
	"gif": "image/gif", "png": "image/png", "svg": "image/svg+xml", "ico": "image/x-icon",
	"css": "text/css; charset=utf-8", "js": "text/javascript; charset=utf-8", "txt": "text/plain; charset=utf-8",
}

// request is one request while it is being handled. Pages are written to out.
type request struct {
	*Site
	http     *http.Request
	op       string // the path without its leading slash
	args     url.Values
	user     string // empty when not logged in
	ip       string
	out      bytes.Buffer
	status   int
	ctype    string
	location string // set to redirect
	cookie   *http.Cookie
}

func (r *request) arg(name string) string { return r.args.Get(name) }

func (r *request) redirect(to string) { r.location = to }

// w writes text to the page.
func (r *request) w(text ...string) {
	for _, t := range text {
		r.out.WriteString(t)
	}
}

// ServeHTTP handles all requests.
func (s *Site) ServeHTTP(w http.ResponseWriter, hr *http.Request) {
	start := time.Now()
	if s.credentials != "" {
		u, p, _ := hr.BasicAuth()
		if subtle.ConstantTimeCompare([]byte(u+":"+p), []byte(s.credentials)) != 1 {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf("Basic realm=%q", siteURL))
			http.Error(w, "Not authorized", http.StatusUnauthorized)
			return
		}
	}
	r := &request{Site: s, http: hr, op: strings.TrimPrefix(hr.URL.Path, "/"), ip: clientIP(hr),
		status: http.StatusOK, ctype: "text/html;charset=utf-8"}

	s.mu.Lock()
	allowed := s.visitors.allow(network(r.ip), s.now())
	s.mu.Unlock()
	if !allowed {
		http.Error(w, "Too many requests.", http.StatusTooManyRequests)
		return
	}
	if serveStatic(w, hr, r.op) {
		return
	}
	r.args = hr.URL.Query()
	if hr.Method == http.MethodPost {
		hr.Body = http.MaxBytesReader(w, hr.Body, maxBody)
		if err := hr.ParseForm(); err != nil {
			http.Error(w, "Bad request.", http.StatusBadRequest)
			return
		}
		for k, v := range hr.PostForm {
			r.args[k] = append(r.args[k], v...)
		}
	}
	r.handle()
	s.finish(r, start)

	h := w.Header()
	if r.cookie != nil {
		http.SetCookie(w, r.cookie)
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	if r.location != "" {
		// The Location is relative, so it works behind any proxy.
		h.Set("Location", r.location)
		w.WriteHeader(http.StatusFound)
		return
	}
	h.Set("Content-Type", r.ctype)
	h.Set("Cache-Control", "private, no-cache")
	w.WriteHeader(r.status)
	w.Write(r.out.Bytes())
}

// handle runs the handler for the request while holding the lock.
func (r *request) handle() {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer func() {
		if e := recover(); e != nil {
			log.Printf("ERROR: /%s: %v\n%s", r.op, e, debug.Stack())
			r.out.Reset()
			r.location, r.status = "", http.StatusInternalServerError
			r.w("Sorry, something went wrong.")
		}
	}()
	if c, err := r.http.Cookie("user"); err == nil {
		if u := r.cookies[c.Value]; u != "" && goodName(u) {
			r.user = u
			r.ensureProfile(u)
		}
	}
	o, ok := ops[r.op]
	switch {
	case !ok:
		r.notFound("Unknown.")
	case r.http.Method != http.MethodGet && r.http.Method != http.MethodHead && r.http.Method != http.MethodPost:
		r.status = http.StatusMethodNotAllowed
		r.w("Method not allowed.")
	case o.access == users && r.user == "":
		r.loginPage("Please log in.", url.Values{"goto": {r.here()}})
	case o.access == editors && !r.editor(r.user):
		r.loginPage("Please log in as an editor.", url.Values{"goto": {r.here()}})
	case o.access == admins && !r.admin(r.user):
		r.loginPage("Please log in as an administrator.", url.Values{"goto": {r.here()}})
	case r.http.Method == http.MethodPost && o.post != nil:
		o.post(r)
	case o.get != nil:
		o.get(r)
	default:
		r.notFound("Unknown.")
	}
}

// finish logs a request and counts it.
func (s *Site) finish(r *request, start time.Time) {
	ms := time.Since(start).Milliseconds()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := ops[r.op]; ok {
		s.stats.add(r.op, ms)
	}
	who := r.user
	if who == "" {
		who = "-"
	}
	s.store.Append("srv-"+time.Unix(s.now(), 0).UTC().Format(time.DateOnly),
		fmt.Sprintf("%d %s %dms %s /%s %d %s", s.now(), strings.ReplaceAll(r.ip, " ", ""), ms, r.http.Method, url.PathEscape(r.op[:min(len(r.op), 100)]), r.status, who))
}

func (r *request) notFound(msg string) {
	r.status = http.StatusNotFound
	r.w(msg)
}

// here is the current page, for returning to it after logging in.
func (r *request) here() string {
	if r.http.Method == http.MethodPost {
		return r.op
	}
	return r.http.URL.RequestURI()
}

func serveStatic(w http.ResponseWriter, hr *http.Request, name string) bool {
	ctype := staticTypes[strings.ToLower(name[strings.LastIndex(name, ".")+1:])]
	if ctype == "" || strings.Contains(name, "/") {
		return false
	}
	b, err := static.ReadFile("static/" + name)
	if err != nil {
		return false
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "max-age=7200")
	http.ServeContent(w, hr, "", time.Time{}, bytes.NewReader(b))
	return true
}

func staticExists(name string) bool {
	_, err := static.ReadFile("static/" + name)
	return err == nil
}

// clientIP returns the address of the visitor. The site runs behind a
// Cloudflare Tunnel, which connects from this machine or its network and says
// who the visitor is. Others who connect can't be believed.
func clientIP(r *http.Request) string {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	ip := peer.Addr().Unmap()
	if ip.IsLoopback() || ip.IsPrivate() {
		// Cloudflare replaces this header if a visitor sends it. Visitors can
		// put anything at the start of X-Forwarded-For, so without Cloudflare
		// only its last address, added by the nearest proxy, counts.
		forwarded := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		for _, h := range []string{r.Header.Get("CF-Connecting-IP"), forwarded[len(forwarded)-1]} {
			if a, err := netip.ParseAddr(strings.TrimSpace(h)); err == nil {
				return a.Unmap().WithZone("").String()
			}
		}
	}
	return ip.WithZone("").String()
}

// oldIP converts an address in the data. The Arc version saved the whole
// X-Forwarded-For header, which could hold several addresses.
func oldIP(ip string) string {
	first, _, _ := strings.Cut(ip, ",")
	return strings.TrimSpace(first)
}

// network returns what limits apply to: an IPv4 address, or the IPv6 network
// of a customer, who has any number of addresses in it.
func network(ip string) string {
	if a, err := netip.ParseAddr(ip); err == nil && a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return ip
}

// Protection against forged requests: every link or form that changes
// something carries a token derived from the login cookie.

func (s *Site) token(user string) string {
	cookie := s.cookieOf[user]
	if user == "" || cookie == "" {
		return ""
	}
	m := hmac.New(sha256.New, []byte(cookie))
	m.Write([]byte("auth"))
	return hex.EncodeToString(m.Sum(nil))[:20]
}

func (r *request) token() string { return r.Site.token(r.user) }

// authentic reports whether the request came from a page made for this user.
func (r *request) authentic() bool {
	return subtle.ConstantTimeCompare([]byte(r.arg("token")), []byte(r.token())) == 1
}

// checkAuth is authentic, but also tells the user when it fails.
func (r *request) checkAuth() bool {
	if r.authentic() {
		return true
	}
	r.status = http.StatusForbidden
	r.w("Dead link: users don't match.")
	return false
}

// localURL returns u if it leads to a page of this site, and "news" otherwise.
// It stops links to this site from redirecting to another one.
func localURL(u string) string {
	p, err := url.Parse(u)
	if u == "" || err != nil || p.Scheme != "" || p.Host != "" || strings.HasPrefix(u, "//") ||
		strings.ContainsFunc(u, func(c rune) bool { return c <= ' ' || c == '\\' || c == '"' || c == '<' || c == '>' || c == 127 }) {
		return "news"
	}
	return u
}

// whence is the page to go back to after an action.
func (r *request) whence() string { return localURL(r.arg("whence")) }

func secureIntN(n int) int {
	i, err := crand.Int(crand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err)
	}
	return int(i.Int64())
}

// Visitors who make too many requests.

const (
	freeRequests = 250 // requests before any limit applies
	windowSize   = 30  // requests allowed in windowTime
	windowTime   = 10  // seconds
	attackTime   = 2   // using up the window this fast blocks the address
)

type visitor struct {
	requests, refused, badItems int
	recent                      []int64 // times of the last requests
	throttled, blocked          bool
}

type visitors struct {
	byIP  map[string]*visitor
	total int
}

func (v *visitors) init() { v.byIP = map[string]*visitor{} }

func (v *visitors) allow(ip string, now int64) bool {
	x := v.byIP[ip]
	if x == nil {
		x = &visitor{}
		v.byIP[ip] = x
	}
	v.total++
	x.requests++
	ok := !x.blocked
	if ok && x.requests > freeRequests {
		limit := windowSize
		if x.throttled {
			limit = 1
		}
		if len(x.recent) >= limit {
			age := now - x.recent[0]
			x.recent = x.recent[1:]
			ok = age >= windowTime
			if age < attackTime && !x.throttled {
				x.blocked = true
			}
		}
	}
	x.recent = append(x.recent, now)
	if len(x.recent) > windowSize {
		x.recent = x.recent[1:]
	}
	if !ok {
		if x.refused == 0 {
			log.Printf("throttling abusive ip %s", ip)
		}
		x.refused++
	}
	return ok
}

// badItem notes a request for an item that doesn't exist or was deleted.
// Visitors who keep doing that are probably crawlers.
func (r *request) badItem() {
	if v := r.visitors.byIP[network(r.ip)]; v != nil && !r.admin(r.user) {
		v.badItems++
		if v.requests > 500 && v.badItems*100 > v.requests {
			v.throttled = true
		}
	}
}

// forgetVisitors drops the counts of visitors who haven't been back for a day.
func (s *Site) forgetVisitors() {
	for ip, v := range s.visitors.byIP {
		if n := len(v.recent); n == 0 || s.now()-v.recent[n-1] > 24*60*60 {
			delete(s.visitors.byIP, ip)
		}
	}
	s.limits.prune(s.now())
	for k, r := range s.resets {
		if s.now() > r.expires {
			delete(s.resets, k)
		}
	}
}

// Statistics for the admin pages.

type opStats struct {
	count int
	times []int64 // milliseconds, of the last 1000 requests
}

type loginRecord struct {
	time     int64
	ip, user string
}

type stats struct {
	ops                   map[string]*opStats
	goodLogins, badLogins []loginRecord
}

func (s *stats) add(op string, ms int64) {
	o := s.ops[op]
	if o == nil {
		o = &opStats{}
		s.ops[op] = o
	}
	o.count++
	if o.times = append(o.times, ms); len(o.times) > 1000 {
		o.times = o.times[1:]
	}
}

func (o *opStats) average() float64 {
	sum := int64(0)
	for _, t := range o.times {
		sum += t
	}
	return float64(sum) / float64(len(o.times))
}

func (o *opStats) median() int64 {
	t := slices.Clone(o.times)
	slices.Sort(t)
	return t[len(t)/2]
}

func itoa(n int) string { return strconv.Itoa(n) }
