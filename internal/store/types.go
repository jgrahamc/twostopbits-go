package store

import (
	"math"
	"slices"

	"github.com/jgrahamc/twostopbits-go/internal/sexp"
)

// Item types.
const (
	Story   = "story"
	Comment = "comment"
	Poll    = "poll"
	PollOpt = "pollopt"
)

// Vote is one vote as stored with an item, and in the voter's vote file.
type Vote struct {
	Time  int64
	IP    string
	User  string
	Dir   string // "up" or "down"
	Score int    // the item's score before the vote
}

// Item is a story, comment, poll or poll option.
type Item struct {
	ID         int
	Type       string
	By         string
	IP         string
	Time       int64
	URL        string
	ArchiveURL string // Internet Archive copy of URL
	Title      string
	Text       string // HTML
	Votes      []Vote // most recent first
	Score      int
	SockVotes  int // votes that count for the score but not for ranking
	Flags      []string
	Dead       bool
	Deleted    bool
	Parts      []int // options of a poll
	Parent     int
	Kids       []int // most recent first
	Keys       []string
	Tags       string // space separated
	Year       string

	extra sexp.List // fields this version doesn't know, kept as they are
}

// Live reports whether the item is neither dead nor deleted.
func (i *Item) Live() bool { return !i.Dead && !i.Deleted }

// IsStory reports whether the item belongs in story lists.
func (i *Item) IsStory() bool { return i.Type == Story || i.Type == Poll }

// HasKey reports whether an admin or the system has marked the item with key.
func (i *Item) HasKey(key string) bool { return slices.Contains(i.Keys, key) }

// AddKey marks the item with key.
func (i *Item) AddKey(key string) { i.Keys = add(i.Keys, key) }

// RemoveKey removes the mark key.
func (i *Item) RemoveKey(key string) { i.Keys = remove(i.Keys, key) }

// RealScore is the score without suspected sockpuppet votes.
func (i *Item) RealScore() int { return i.Score - i.SockVotes }

func add(l []string, s string) []string {
	if slices.Contains(l, s) {
		return l
	}
	return append([]string{s}, l...)
}

func remove(l []string, s string) []string {
	return slices.DeleteFunc(slices.Clone(l), func(x string) bool { return x == s })
}

// Toggle adds s to l, or removes it if it is already there.
func Toggle(l []string, s string) []string {
	if slices.Contains(l, s) {
		return remove(l, s)
	}
	return add(l, s)
}

// CastVote is an entry in a profile's list of recent votes.
type CastVote struct {
	Time int64
	ID   int
	By   string
	Site string
	Dir  string
}

// Profile is a user's public and private settings.
type Profile struct {
	ID         string
	Name       string
	Created    int64
	Auth       int // above 0 makes the user an editor
	Member     bool
	Submitted  []int // most recent first
	Votes      []CastVote
	Karma      int
	Avg        *float64 // average comment score
	Weight     float64
	Ignore     bool // the user is banned
	Email      string
	About      string // HTML
	ShowDead   bool
	NoProcrast bool
	FirstView  int64
	LastView   int64
	MaxVisit   int
	MinAway    int
	FontSize   int
	Theme      string
	TopColor   string
	Keys       []string
	SearchPref string
	Delay      int

	extra sexp.List
}

// NewProfile returns a profile with the default settings.
func NewProfile(id string, now int64) *Profile {
	return &Profile{
		ID: id, Created: now, Karma: 1, Weight: .5, MaxVisit: 20, MinAway: 180,
		FontSize: 12, SearchPref: "https://searx.neocities.org?q=",
	}
}

// Page is a static page that admins can edit on the site.
type Page struct {
	ID               int
	URL, Title, Text string
}

// The functions below convert between these types and association lists of
// (field value) pairs.

func str(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case sexp.Sym:
		return string(v)
	}
	return sexp.Write(v)
}

func integer(v any) int64 {
	switch v := v.(type) {
	case int64:
		return v
	case float64:
		return int64(math.Round(v))
	}
	return 0
}

func list(v any) sexp.List {
	l, _ := v.(sexp.List)
	return l
}

func at(l sexp.List, i int) any {
	if i < len(l) {
		return l[i]
	}
	return nil
}

func ints(v any) (out []int) {
	for _, x := range list(v) {
		out = append(out, int(integer(x)))
	}
	return
}

func strs(v any) (out []string) {
	for _, x := range list(v) {
		out = append(out, str(x))
	}
	return
}

func parseVote(v any) Vote {
	l := list(v)
	return Vote{integer(at(l, 0)), str(at(l, 1)), str(at(l, 2)), str(at(l, 3)), int(integer(at(l, 4)))}
}

func (v Vote) sexp() sexp.List {
	return sexp.List{v.Time, optional(v.IP), v.User, sexp.Sym(v.Dir), v.Score}
}

func optional(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func truth(b bool) any {
	if b {
		return sexp.Sym("t")
	}
	return nil
}

func intList(l []int) (out sexp.List) {
	for _, x := range l {
		out = append(out, x)
	}
	return
}

func strList(l []string) (out sexp.List) {
	for _, x := range l {
		out = append(out, x)
	}
	return
}

func symList(l []string) (out sexp.List) {
	for _, x := range l {
		out = append(out, sexp.Sym(x))
	}
	return
}

// fields builds an association list, leaving out empty values.
type fields struct{ l sexp.List }

func (f *fields) add(name string, v any) {
	if l, ok := v.(sexp.List); v == nil || ok && len(l) == 0 {
		return
	}
	f.l = append(f.l, sexp.List{sexp.Sym(name), v})
}

func parseItem(v any) *Item {
	i := &Item{}
	for _, f := range list(v) {
		pair := list(f)
		v := at(pair, 1)
		switch str(at(pair, 0)) {
		case "id":
			i.ID = int(integer(v))
		case "type":
			i.Type = str(v)
		case "by":
			i.By = str(v)
		case "ip":
			i.IP = str(v)
		case "time":
			i.Time = integer(v)
		case "url":
			i.URL = str(v)
		case "archiveurl":
			i.ArchiveURL = str(v)
		case "title":
			i.Title = str(v)
		case "text":
			i.Text = str(v)
		case "votes":
			for _, x := range list(v) {
				i.Votes = append(i.Votes, parseVote(x))
			}
		case "score":
			i.Score = int(integer(v))
		case "sockvotes":
			i.SockVotes = int(integer(v))
		case "flags":
			i.Flags = strs(v)
		case "dead":
			i.Dead = v != nil
		case "deleted":
			i.Deleted = v != nil
		case "parts":
			i.Parts = ints(v)
		case "parent":
			i.Parent = int(integer(v))
		case "kids":
			i.Kids = ints(v)
		case "keys":
			i.Keys = strs(v)
		case "tags":
			i.Tags = str(v)
		case "year":
			i.Year = str(v)
		default:
			if v != nil {
				i.extra = append(i.extra, pair)
			}
		}
	}
	return i
}

// Sexp returns the item as an association list.
func (i *Item) Sexp() sexp.List {
	var f fields
	f.add("id", i.ID)
	f.add("type", sexp.Sym(i.Type))
	f.add("by", optional(i.By))
	f.add("ip", optional(i.IP))
	f.add("time", i.Time)
	f.add("url", optional(i.URL))
	f.add("archiveurl", optional(i.ArchiveURL))
	f.add("title", optional(i.Title))
	f.add("text", optional(i.Text))
	var votes sexp.List
	for _, v := range i.Votes {
		votes = append(votes, v.sexp())
	}
	f.add("votes", votes)
	f.add("score", i.Score)
	f.add("sockvotes", i.SockVotes)
	f.add("flags", strList(i.Flags))
	f.add("dead", truth(i.Dead))
	f.add("deleted", truth(i.Deleted))
	f.add("parts", intList(i.Parts))
	if i.Parent != 0 {
		f.add("parent", i.Parent)
	}
	f.add("kids", intList(i.Kids))
	f.add("keys", symList(i.Keys))
	f.add("tags", optional(i.Tags))
	f.add("year", optional(i.Year))
	return append(f.l, i.extra...)
}

func parseProfile(id string, v any, now int64) *Profile {
	p := NewProfile(id, now)
	for _, f := range list(v) {
		pair := list(f)
		v := at(pair, 1)
		switch str(at(pair, 0)) {
		case "id": // the file name is authoritative
		case "name":
			p.Name = str(v)
		case "created":
			p.Created = integer(v)
		case "auth":
			p.Auth = int(integer(v))
		case "member":
			p.Member = v != nil
		case "submitted":
			p.Submitted = ints(v)
		case "votes":
			for _, x := range list(v) {
				l := list(x)
				p.Votes = append(p.Votes, CastVote{integer(at(l, 0)), int(integer(at(l, 1))),
					str(at(l, 2)), str(at(l, 3)), str(at(l, 4))})
			}
		case "karma":
			p.Karma = int(integer(v))
		case "avg":
			switch v := v.(type) {
			case float64:
				p.Avg = &v
			case int64:
				f := float64(v)
				p.Avg = &f
			}
		case "weight":
			switch v := v.(type) {
			case float64:
				p.Weight = v
			case int64:
				p.Weight = float64(v)
			}
		case "ignore":
			p.Ignore = v != nil
		case "email":
			p.Email = str(v)
		case "about":
			p.About = str(v)
		case "showdead":
			p.ShowDead = v != nil
		case "noprocrast":
			p.NoProcrast = v != nil
		case "firstview":
			p.FirstView = integer(v)
		case "lastview":
			p.LastView = integer(v)
		case "maxvisit":
			p.MaxVisit = int(integer(v))
		case "minaway":
			p.MinAway = int(integer(v))
		case "font-size":
			p.FontSize = int(integer(v))
		case "theme":
			if _, unset := v.(int64); !unset {
				p.Theme = str(v)
			}
		case "topcolor":
			p.TopColor = str(v)
		case "keys":
			p.Keys = strs(v)
		case "search-pref":
			p.SearchPref = str(v)
		case "delay":
			p.Delay = int(integer(v))
		default:
			if v != nil {
				p.extra = append(p.extra, pair)
			}
		}
	}
	return p
}

// Sexp returns the profile as an association list.
func (p *Profile) Sexp() sexp.List {
	var f fields
	f.add("id", p.ID)
	f.add("name", optional(p.Name))
	f.add("created", p.Created)
	f.add("auth", p.Auth)
	f.add("member", truth(p.Member))
	f.add("submitted", intList(p.Submitted))
	var votes sexp.List
	for _, v := range p.Votes {
		votes = append(votes, sexp.List{v.Time, v.ID, v.By, optional(v.Site), sexp.Sym(v.Dir)})
	}
	f.add("votes", votes)
	f.add("karma", p.Karma)
	if p.Avg != nil {
		f.add("avg", *p.Avg)
	}
	f.add("weight", p.Weight)
	f.add("ignore", truth(p.Ignore))
	f.add("email", optional(p.Email))
	f.add("about", optional(p.About))
	f.add("showdead", truth(p.ShowDead))
	f.add("noprocrast", truth(p.NoProcrast))
	if p.FirstView != 0 {
		f.add("firstview", p.FirstView)
	}
	if p.LastView != 0 {
		f.add("lastview", p.LastView)
	}
	f.add("maxvisit", p.MaxVisit)
	f.add("minaway", p.MinAway)
	f.add("font-size", p.FontSize)
	if p.Theme != "" {
		f.add("theme", p.Theme)
	} else {
		f.add("theme", 0)
	}
	f.add("topcolor", optional(p.TopColor))
	f.add("keys", symList(p.Keys))
	f.add("search-pref", p.SearchPref)
	f.add("delay", p.Delay)
	return append(f.l, p.extra...)
}
