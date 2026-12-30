package site

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jgrahamc/twostopbits-go/internal/markup"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

const (
	msgRetry     = "Please try again."
	msgBothBlank = "The url and text fields can't both be blank.  Please either supply a url, or if you're asking a question, put it in the text field."
	msgBadTags   = "Tags can only contain letters (a-z) and numbers (0-9)."
	msgBadYear   = "Year must be between 1000 and 9999"
	msgTooFast   = "You're submitting too fast.  Please slow down.  Thanks."
	msgSpam      = "Stop spamming us.  You're wasting your time."
	msgConfirm   = "Please confirm that this is yours by submitting it one more time. This is a security measure. It usually happens when you log in after the original page was loaded."
)

var (
	msgTooLong  = fmt.Sprintf("Please make title < %d characters.", titleLimit)
	msgTooMany  = fmt.Sprintf("Too many tags. Maximum is %d tags.", tagsLimit)
	msgLongText = fmt.Sprintf("That text is too long. Please keep it below %d characters.", textLimit)
	msgLongTags = fmt.Sprintf("Tags can't be more than %d characters each.", tagLimit)
)

// storyForm is what a user entered in the submit form.
type storyForm struct {
	url, title, year, tags, text string
	urlOnly                      bool // from the bookmarklet, without a text field
}

func validYear(y string) bool {
	y = strings.TrimSpace(y)
	n, err := strconv.Atoi(y)
	return y == "" || err == nil && n > 999 && n < 10000
}

func parseTags(s string) []string { return dedup(strings.Fields(strings.ToLower(s))) }

// checkTags returns what is wrong with a list of tags, or "".
func checkTags(tags []string) string {
	if len(tags) > tagsLimit {
		return msgTooMany
	}
	for _, t := range tags {
		if strings.ContainsFunc(t, func(c rune) bool { return !alphaDigit(c) }) {
			return msgBadTags
		}
	}
	if slices.ContainsFunc(tags, func(t string) bool { return utf8.RuneCountInString(t) > tagLimit }) {
		return msgLongTags
	}
	return ""
}

func tooLong(text string) bool { return utf8.RuneCountInString(text) > textLimit }

func blank(s string) bool { return strings.TrimSpace(s) == "" }

// checkStory returns what is wrong with a submission, or "".
func checkStory(f storyForm) string {
	switch {
	case !blank(f.url) && !markup.ValidURL(f.url) || blank(f.title):
		return msgRetry
	case utf8.RuneCountInString(f.title) > titleLimit:
		return msgTooLong
	case len(f.url) > urlLimit:
		return "That url is too long."
	case tooLong(f.text):
		return msgLongText
	case blank(f.url) && blank(f.text):
		return msgBothBlank
	case checkTags(parseTags(f.tags)) != "":
		return checkTags(parseTags(f.tags))
	case !validYear(f.year):
		return msgBadYear
	}
	return ""
}

// liveStory returns the live story with a URL, if there is one.
func (s *Site) liveStory(url string) *store.Item {
	if i := s.byURL[url]; !blank(url) && i != nil && i.Live() {
		return i
	}
	return nil
}

func (s *Site) createStory(user, ip string, f storyForm) {
	i := s.newItem(&store.Item{
		Type: store.Story, URL: f.url, Title: s.cleanTitle(f.title), Text: markup.FromForm(f.text, false),
		Year: strings.TrimSpace(f.year), Tags: strings.Join(parseTags(f.tags), " "), By: user, IP: ip,
	})
	if !blank(f.url) {
		s.byURL[f.url] = i
	}
	s.stories = append([]*store.Item{i}, s.stories...)
	s.event(ip, user, "create", f.url, i.Title)

	if ban := s.bannedSites[siteOf(i)]; ban != nil {
		if banKind(ban) == "ignore" {
			s.ignore("", user, "site-ban")
		}
		s.kill(i, "site-ban")
	}
	if s.bannedIPs[ip] != nil {
		s.kill(i, "banned-ip")
	}
	if s.ignored(user) {
		s.kill(i, "ignored")
	}
	s.submitted(user, ip, i)
	s.maybeBanIP(i)
}

// cleanTitle applies the scrub rules and capitalizes the first letter.
func (s *Site) cleanTitle(t string) string {
	var b strings.Builder
	for len(t) > 0 {
		n := slices.IndexFunc(s.scrubRules, func(r [2]string) bool { return r[0] != "" && strings.HasPrefix(t, r[0]) })
		if n >= 0 {
			b.WriteString(s.scrubRules[n][1])
			t = t[len(s.scrubRules[n][0]):]
			continue
		}
		_, size := utf8.DecodeRuneInString(t)
		b.WriteString(t[:size])
		t = t[size:]
	}
	t = b.String()
	r, size := utf8.DecodeRuneInString(t)
	if size == 0 {
		return t
	}
	return string(unicode.ToUpper(r)) + t[size:]
}

func (s *Site) createComment(user, ip string, parent *store.Item, text string) {
	i := s.newItem(&store.Item{
		Type: store.Comment, Text: markup.FromForm(text, true), Parent: parent.ID, By: user, IP: ip,
	})
	parent.Kids = append([]int{i.ID}, parent.Kids...)
	s.store.SaveItem(parent)
	s.comments = append([]*store.Item{i}, s.comments...)
	s.event(ip, user, "comment", parent.ID)

	contains := func(l []string) bool {
		return slices.ContainsFunc(l, func(x string) bool { return strings.Contains(text, x) })
	}
	if contains(s.commentIgnore) {
		s.ignore("", user, "comment-ban")
	}
	if s.bannedIPs[ip] != nil || contains(s.commentKill) {
		s.kill(i, "comment-ban")
	}
	if s.badUser(user) {
		s.kill(i, "ignored/karma")
	}
	s.submitted(user, ip, i)
}

// addPollOption adds a choice to a poll. Creating polls is not offered, as in
// the original, but existing ones work.
func (s *Site) addPollOption(user, ip string, poll *store.Item, text string) {
	if blank(text) {
		return
	}
	o := s.newItem(&store.Item{Type: store.PollOpt, Text: text, Parent: poll.ID, By: user, IP: ip})
	poll.Parts = append(poll.Parts, o.ID)
	s.store.SaveItem(poll)
}

// submitted adds a new item to its author's profile and casts their vote.
func (s *Site) submitted(user, ip string, i *store.Item) {
	s.updateProfile(user, func(p *store.Profile) { p.Submitted = append([]int{i.ID}, p.Submitted...) })
	s.vote(user, ip, i, "up")
}

// recentItems counts items of the last few minutes that satisfy f.
func (s *Site) recentItems(minutes float64, f func(*store.Item) bool) int {
	n := 0
	for id := s.maxID; id > 0; id-- {
		i := s.items[id]
		if i == nil {
			continue
		}
		if s.age(i) > minutes {
			break
		}
		if f(i) {
			n++
		}
	}
	return n
}

// spam reports whether a URL should be refused outright: it is on a known
// spam site, or on a banned site that is submitted over and over.
func (s *Site) spam(url string) bool {
	site := markup.SiteName(url)
	return s.bigSpamSites[site] || banKind(s.bannedSites[site]) == "ignore" &&
		s.recentItems(720, func(i *store.Item) bool { return siteOf(i) == site }) > 0
}

// tooFast limits how much untrusted users can post in three hours.
func (s *Site) tooFast(user, ip, kind string) bool {
	if !s.opt.EnforceOversubmit ||
		!(s.hasKey(user, "toofast") || s.ignored(user) || s.profile(user).Karma < 2) {
		return false
	}
	limit := map[bool]map[string]int{
		false: {store.Story: 1, store.Comment: 10},
		true:  {store.Story: 0, store.Comment: 1},
	}[s.badUser(user)][kind]
	return s.recentItems(180, func(i *store.Item) bool { return s.author(user, i) || oldIP(i.IP) == ip }) > limit
}
