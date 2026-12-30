// Package site implements Two Stop Bits: its rules, pages and HTTP server.
//
// The whole site is kept in memory and every change is written to the data
// directory as it is made. A single mutex guards all of it: each request runs
// under the lock while its page is built into a buffer, and the response is
// sent after the lock is released.
package site

import (
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jgrahamc/twostopbits-go/internal/markup"
	"github.com/jgrahamc/twostopbits-go/internal/sexp"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

// Settings of the site. Times are in minutes unless noted.
const (
	siteName  = "Two Stop Bits"
	siteURL   = "https://twostopbits.com/"
	siteDesc  = "A retrocomputing news website."
	sourceURL = "https://github.com/jgrahamc/twostopbits-go"
	siteColor = "b4b4b4" // see topColor

	perPage        = 30  // stories on a page
	threadsPerPage = 10  // threads on a page
	maxListed      = 210 // items on all pages of a list

	titleLimit = 80    // characters
	tagsLimit  = 8     // tags on a story
	tagLimit   = 16    // characters in a tag
	textLimit  = 20000 // characters in a comment, or the text of a story or profile
	lineLimit  = 200   // characters in other fields
	urlLimit   = 2000

	userEditTime      = 14 * 24 * 60 // how long users can edit what they post
	editorEditTime    = 24 * 60
	commentableTime   = 45 * 24 * 60 // how long items stay open for comments
	maxCommentDelay   = 10
	noobTime          = 1337
	leaderCount       = 20
	tagCount          = 50
	graphTagCount     = 120 // most tags in the graph
	suggestedTagUses  = 4   // tags used more than this are suggested
	topColorKarma     = 250
	followKarma       = 5 // links in stories above this score aren't nofollow
	flagKarma         = 30
	flagsToKill       = 7
	manyFlags         = 1
	commentBanKarma   = -20 // comments of users below this start out dead
	deadStoriesForBan = 3   // more dead stories than this can ban an address
)

var themes = []string{"default", "dark"}

var badges = []struct {
	karma int
	name  string
}{
	{80, "Z80"}, {186, "186"}, {286, "286"}, {386, "386"}, {486, "486"}, {586, "586"}, {1024, "1K"},
	{2048, "2K"}, {4096, "4K"}, {6502, "6502"}, {6809, "6809"}, {8080, "8080"},
	{8086, "8086"}, {8192, "8K"}, {16384, "16K"}, {32768, "32K"}, {68000, "68000"},
}

// Options change how the site runs.
type Options struct {
	// EnforceOversubmit limits how fast new users can post.
	EnforceOversubmit bool
	// Archive looks for copies of stories in the Internet Archive.
	Archive bool
}

// Site is a running site.
type Site struct {
	opt   Options
	store *store.Store
	now   func() int64 // current time in seconds

	mu           sync.Mutex
	items        map[int]*store.Item
	maxID        int
	stories      []*store.Item // stories and polls, newest first
	comments     []*store.Item // newest first
	ranked       []*store.Item // the front page
	savedRanking []*store.Item
	profiles     map[string]*store.Profile
	votes        map[string]map[int]store.Vote // loaded on demand
	pages        map[int]*store.Page
	byURL        map[string]*store.Item

	admins    map[string]bool
	passwords map[string]string // user to hash
	emails    map[string]string
	cookies   map[string]string // cookie to user
	cookieOf  map[string]string // user to cookie
	resets    map[string]reset  // password reset links
	limits    limits

	bannedIPs     map[string]sexp.List // to (admin time info)
	bannedSites   map[string]sexp.List // to (kill-or-ignore admin time info)
	bigSpamSites  map[string]bool
	lightweights  map[string]bool // sites that rank lower
	commentKill   []string        // comments containing these start out dead
	commentIgnore []string        // users posting comments with these are banned
	scrubRules    [][2]string     // replacements made in titles
	ignoreLog     sexp.List

	recentVotes    map[string][]*store.Item // authors' items a user last downvoted
	visitors       visitors
	stats          stats
	credentials    string // user:password for a private site
	http           *http.Client
	archiveChecked map[int]int64 // when stories without a copy were last looked up
	archivePause   time.Duration // between requests
	sendMail       func(to, subject, body string) error
}

// New loads the site from its data directory.
func New(st *store.Store, opt Options) (*Site, error) {
	s := &Site{
		opt: opt, store: st, now: func() int64 { return time.Now().Unix() },
		votes: map[string]map[int]store.Vote{}, byURL: map[string]*store.Item{},
		admins: map[string]bool{}, cookieOf: map[string]string{},
		resets: map[string]reset{}, limits: newLimits(), recentVotes: map[string][]*store.Item{},
		http:           &http.Client{Timeout: 15 * time.Second},
		archiveChecked: map[int]int64{}, archivePause: time.Second,
	}
	s.sendMail = s.smtpMail
	s.visitors.init()
	s.stats.ops = map[string]*opStats{}

	var err error
	load := func(f func() error) {
		if err == nil {
			err = f()
		}
	}
	load(func() (e error) { s.items, s.maxID, e = st.LoadItems(); return })
	load(func() (e error) { s.profiles, e = st.LoadProfiles(s.now()); return })
	load(func() (e error) { s.pages, e = st.LoadPages(); return })
	load(func() (e error) { s.passwords, e = st.LoadMap("hpw"); return })
	load(func() (e error) { s.emails, e = st.LoadMap("emails"); return })
	load(func() (e error) { s.cookies, e = st.LoadMap("cooks"); return })
	load(func() (e error) { s.bannedIPs, e = s.loadBans("banned-ips"); return })
	load(func() (e error) { s.bannedSites, e = s.loadBans("banned-sites"); return })
	load(func() (e error) { s.bigSpamSites, e = s.loadSet("big-spamsites"); return })
	load(func() (e error) { s.lightweights, e = s.loadSet("lightweights"); return })
	load(s.loadArchiveChecked)
	load(func() (e error) { s.ignoreLog, e = st.LoadList("ignore-log"); return })
	load(func() error {
		l, e := st.LoadList("comment-kill")
		s.commentKill = store.Strings(l)
		return e
	})
	load(func() error {
		l, e := st.LoadList("comment-ignore")
		s.commentIgnore = store.Strings(l)
		return e
	})
	load(func() error {
		l, e := st.LoadList("scrubrules")
		for _, x := range l {
			if p := store.Strings(asList(x)); len(p) == 2 {
				s.scrubRules = append(s.scrubRules, [2]string{p[0], p[1]})
			}
		}
		return e
	})
	load(func() error {
		l, e := st.LoadWords("admins")
		for _, a := range l {
			s.admins[a] = true
		}
		return e
	})
	load(func() error {
		l, e := st.LoadWords("private-credentials")
		if len(l) > 0 {
			s.credentials = l[0]
		}
		return e
	})
	if err != nil {
		return nil, err
	}
	for c, u := range s.cookies {
		s.cookieOf[u] = c
	}
	for ip, ban := range s.bannedIPs {
		if x := oldIP(ip); x != ip {
			delete(s.bannedIPs, ip)
			s.bannedIPs[x] = ban
		}
	}
	for a := range s.admins {
		if s.passwords[a] == "" {
			log.Printf("WARNING: the admin %s has no account", a)
		}
	}
	s.index()
	s.rerank()
	log.Printf("loaded %d stories, %d comments and %d users", len(s.stories), len(s.comments), len(s.profiles))
	return s, nil
}

func asList(v any) sexp.List { l, _ := v.(sexp.List); return l }

func (s *Site) loadBans(name string) (map[string]sexp.List, error) {
	l, err := s.store.LoadList(name)
	out := map[string]sexp.List{}
	for _, x := range l {
		if p := asList(x); len(p) == 2 && p[1] != nil {
			out[store.Strings(p[:1])[0]] = asList(p[1])
		}
	}
	return out, err
}

func (s *Site) saveBans(name string, m map[string]sexp.List) {
	var l sexp.List
	for k, v := range m {
		l = append(l, sexp.List{k, v})
	}
	s.store.SaveList(name, l)
}

func (s *Site) loadSet(name string) (map[string]bool, error) {
	l, err := s.store.LoadList(name)
	out := map[string]bool{}
	for _, x := range l {
		if p := asList(x); len(p) == 2 && p[1] != nil {
			out[store.Strings(p[:1])[0]] = true
		}
	}
	return out, err
}

var yearInTitle = regexp.MustCompile(`^(.*\S)\s\((\d{4})\)$`)

// index builds the lists and tables derived from the items.
func (s *Site) index() {
	ids := make([]int, 0, len(s.items))
	for id := range s.items {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	slices.Reverse(ids)
	for _, id := range ids {
		i := s.items[id]
		switch i.Type {
		case store.Story, store.Poll:
			s.stories = append(s.stories, i)
		case store.Comment:
			s.comments = append(s.comments, i)
		}
		if i.Type != store.Story || !i.Live() {
			continue
		}
		if i.URL != "" {
			s.byURL[i.URL] = i
		}
		// People still write the year in the title.
		if m := yearInTitle.FindStringSubmatch(i.Title); i.Year == "" && m != nil && validYear(m[2]) {
			i.Title, i.Year = m[1], m[2]
			s.store.SaveItem(i)
		}
	}
}

// tagCounts returns the number of live stories with each tag.
func (s *Site) tagCounts() map[string]int {
	n := map[string]int{}
	for _, i := range s.stories {
		if i.Live() {
			for _, t := range strings.Fields(i.Tags) {
				n[t]++
			}
		}
	}
	return n
}

func dedup(l []string) (out []string) {
	for _, x := range l {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return
}

func keep(l []*store.Item, f func(*store.Item) bool) (out []*store.Item) {
	for _, i := range l {
		if f(i) {
			out = append(out, i)
		}
	}
	return
}

func firstN[T any](l []T, n int) []T { return l[:min(n, len(l))] }

// Items

// item returns an item by an id that came from a request, or nil.
func (s *Site) item(id string) *store.Item {
	n, err := strconv.Atoi(strings.TrimSpace(id))
	if err != nil {
		return nil
	}
	return s.items[n]
}

func (s *Site) kids(i *store.Item) (out []*store.Item) {
	for _, id := range i.Kids {
		if k := s.items[id]; k != nil {
			out = append(out, k)
		}
	}
	return
}

// family returns an item with everything below it.
func (s *Site) family(i *store.Item) []*store.Item {
	out := []*store.Item{i}
	for _, k := range s.kids(i) {
		out = append(out, s.family(k)...)
	}
	return out
}

// root returns the story that a comment belongs to.
func (s *Site) root(i *store.Item) *store.Item {
	for s.items[i.Parent] != nil {
		i = s.items[i.Parent]
	}
	return i
}

// age is how long ago an item was posted, in minutes.
func (s *Site) age(i *store.Item) float64 { return s.minutesSince(i.Time) }

func (s *Site) minutesSince(t int64) float64 { return float64(s.now()-t) / 60 }

func (s *Site) newItem(i *store.Item) *store.Item {
	s.maxID++
	i.ID = s.maxID
	i.Time = s.now()
	s.items[i.ID] = i
	s.store.SaveItem(i)
	return i
}

func canComment(i *store.Item) bool { return i.IsStory() || i.Type == store.Comment }

// commentsOpen reports whether an item still accepts comments.
func (s *Site) commentsOpen(i *store.Item) bool {
	return i.Live() && canComment(i) && s.root(i).Live() &&
		(s.age(i) < commentableTime || i.HasKey("commentable"))
}

// Users

var noProfile = store.NewProfile("", 0)

// profile returns a user's profile. For names without one it returns the
// default settings, which must not be changed.
func (s *Site) profile(user string) *store.Profile {
	if p := s.profiles[user]; p != nil {
		return p
	}
	return noProfile
}

func (s *Site) userExists(user string) bool { return s.profiles[user] != nil }

// updateProfile changes and saves a profile, if the user has one.
func (s *Site) updateProfile(user string, change func(*store.Profile)) {
	if p := s.profiles[user]; p != nil {
		change(p)
		s.store.SaveProfile(p)
	}
}

// ensureProfile creates the profile of a user that only has an account.
func (s *Site) ensureProfile(user string) {
	if !s.userExists(user) {
		s.profiles[user] = store.NewProfile(user, s.now())
		s.store.SaveProfile(s.profiles[user])
		s.store.SaveVotes(user, s.votesOf(user))
	}
}

func (s *Site) votesOf(user string) map[int]store.Vote {
	v, ok := s.votes[user]
	if !ok {
		if !goodName(user) {
			return nil
		}
		v = s.store.LoadVotes(user)
		s.votes[user] = v
	}
	return v
}

func (s *Site) voted(user string, i *store.Item) bool {
	_, ok := s.votesOf(user)[i.ID]
	return ok
}

func goodName(u string) bool {
	return u != "" && u[0] != '-' && !strings.ContainsFunc(u, func(c rune) bool {
		return !alphaDigit(c) && c != '-' && c != '_'
	})
}

func alphaDigit(c rune) bool { return unicode.IsLetter(c) || unicode.IsNumber(c) }

func (s *Site) admin(user string) bool { return user != "" && s.admins[user] }

func (s *Site) editor(user string) bool {
	return user != "" && (s.admin(user) || s.profile(user).Auth > 0)
}

func (s *Site) member(user string) bool {
	return user != "" && (s.admin(user) || s.profile(user).Member)
}

func (s *Site) ignored(user string) bool { return s.profile(user).Ignore }

func (s *Site) hasKey(user, key string) bool { return slices.Contains(s.profile(user).Keys, key) }

// userAge is how long ago an account was made, in minutes.
func (s *Site) userAge(user string) float64 { return s.minutesSince(s.profile(user).Created) }

// badUser reports whether what a user posts should start out dead.
func (s *Site) badUser(user string) bool {
	return s.ignored(user) || s.profile(user).Karma < commentBanKarma
}

// users returns the names of the users that satisfy f, in order.
func (s *Site) users(f func(string, *store.Profile) bool) (out []string) {
	for u, p := range s.profiles {
		if f(u, p) {
			out = append(out, u)
		}
	}
	slices.Sort(out)
	return
}

// Permissions

func (s *Site) author(user string, i *store.Item) bool { return user != "" && user == i.By }

func (s *Site) canSee(user string, i *store.Item) bool {
	switch {
	case i.Deleted:
		return s.admin(user)
	case i.Dead:
		return s.author(user, i) || s.seesDead(user)
	case i.Type == store.Comment && s.age(i) < float64(min(maxCommentDelay, s.profile(i.By).Delay)):
		return s.author(user, i)
	}
	return true
}

func (s *Site) seesDead(user string) bool {
	return user != "" && s.profile(user).ShowDead && !s.ignored(user) || s.editor(user)
}

func (s *Site) visible(user string, l []*store.Item) []*store.Item {
	return keep(l, func(i *store.Item) bool { return s.canSee(user, i) })
}

// canSeeBelow reports whether a user can see an item or anything below it.
func (s *Site) canSeeBelow(user string, i *store.Item) bool {
	return s.canSee(user, i) ||
		slices.ContainsFunc(s.kids(i), func(k *store.Item) bool { return s.canSeeBelow(user, k) })
}

// visibleFamily counts an item and what's below it, as far as user can see it.
func (s *Site) visibleFamily(user string, i *store.Item) int {
	n := 0
	if s.canSee(user, i) {
		n = 1
	}
	for _, k := range s.kids(i) {
		n += s.visibleFamily(user, k)
	}
	return n
}

func (s *Site) ownChangeable(user string, i *store.Item) bool {
	return s.author(user, i) && !i.HasKey("locked") && !i.Deleted && s.age(i) < userEditTime
}

func (s *Site) canEdit(user string, i *store.Item) bool {
	return s.admin(user) || s.editor(user) && s.age(i) < editorEditTime || s.ownChangeable(user, i)
}

func (s *Site) canDelete(user string, i *store.Item) bool {
	return s.admin(user) || s.ownChangeable(user, i)
}

func (s *Site) canFlag(user string, i *store.Item) bool {
	return user != "" && user != i.By && (s.admin(user) || s.profile(user).Karma > flagKarma)
}

// event writes a line to the day's event log.
func (s *Site) event(ip, user, what string, args ...any) {
	line := fmt.Sprintln(append([]any{s.now(), ip, user, what}, args...)...)
	line = strings.Join(strings.Fields(line), " ")
	s.store.Append("news-"+time.Unix(s.now(), 0).UTC().Format(time.DateOnly), line)
}

func randomString(n int) string {
	const chars = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	b := make([]byte, n)
	for i := range b {
		b[i] = chars[secureIntN(len(chars))]
	}
	return string(b)
}

func randomItem(l []*store.Item) *store.Item { return l[rand.IntN(len(l))] }

func siteOf(i *store.Item) string { return markup.SiteName(i.URL) }
