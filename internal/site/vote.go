package site

import (
	"cmp"
	"slices"

	"github.com/jgrahamc/twostopbits-go/internal/store"
)

const (
	downvoteKarma      = 200
	downvoteTime       = 24 * 60 // minutes
	lowestScore        = -4
	downvoteRatioLimit = .65
	votesInProfile     = 100
)

// canVote decides whether to offer a vote. vote applies further tests.
func (s *Site) canVote(user string, i *store.Item, dir string) bool {
	if user == "" || !i.Live() || s.voted(user, i) {
		return false
	}
	if dir == "up" {
		return true
	}
	parent := s.items[i.Parent]
	return i.Score > lowestScore && i.Type == store.Comment &&
		s.profile(user).Karma > downvoteKarma && !(parent != nil && s.author(user, parent))
}

// vote records a vote. Votes that look abusive are recorded without changing
// the score.
func (s *Site) vote(user, ip string, i *store.Item, dir string) {
	if s.voted(user, i) || !i.Live() && user != i.By {
		return
	}
	v := store.Vote{Time: s.now(), IP: ip, User: user, Dir: dir, Score: i.Score}
	if s.voteCounts(user, ip, i, dir) {
		n := 1
		if dir == "down" {
			n = -1
		}
		i.Score += n
		if dir == "up" && s.possibleSockpuppet(user) {
			i.SockVotes++
		}
		if i.IsStory() {
			s.rerank()
		}
		if !(s.author(user, i) || ip == oldIP(i.IP) && !s.editor(user) || i.Type == store.PollOpt) {
			s.updateProfile(i.By, func(p *store.Profile) { p.Karma += n })
		}
	}
	if s.admin(user) {
		i.AddKey("nokill")
	}
	i.Votes = append([]store.Vote{v}, i.Votes...)
	s.store.SaveItem(i)

	s.votesOf(user)[i.ID] = v
	s.store.SaveVotes(user, s.votesOf(user))
	s.updateProfile(user, func(p *store.Profile) {
		cast := store.CastVote{Time: v.Time, ID: i.ID, By: i.By, Site: siteOf(i), Dir: dir}
		p.Votes = firstN(append([]store.CastVote{cast}, p.Votes...), votesInProfile)
	})

	last := i
	if dir != "down" {
		last = nil
	}
	s.recentVotes[user] = firstN(append([]*store.Item{last}, s.recentVotes[user]...), 3)
}

func (s *Site) voteCounts(user, ip string, i *store.Item, dir string) bool {
	own := user == i.By
	if (s.ignored(user) || s.hasKey(user, "novote")) && !own {
		return false
	}
	if dir == "down" && !s.editor(user) &&
		(s.hasKey(user, "nodowns") || s.downvoteRatio(user) > downvoteRatioLimit || s.justDownvoted(user, i.By)) {
		return false
	}
	legit := s.editor(user) || s.profile(user).Karma > 0
	sameIP := slices.ContainsFunc(i.Votes, func(v store.Vote) bool { return oldIP(v.IP) == ip })
	return legit || own || !sameIP
}

func (s *Site) possibleSockpuppet(user string) bool {
	return s.ignored(user) || s.profile(user).Weight < .5
}

// downvoteRatio is the share of downvotes among a user's last 20 votes.
func (s *Site) downvoteRatio(user string) float64 {
	type vote struct {
		id int
		store.Vote
	}
	var l []vote
	for id, v := range s.votesOf(user) {
		l = append(l, vote{id, v})
	}
	slices.SortFunc(l, func(a, b vote) int { return cmp.Or(cmp.Compare(b.Time, a.Time), b.id-a.id) })
	downs, n := 0, 0
	for _, v := range firstN(l, 20) {
		if i := s.items[v.id]; i != nil && i.By != user && !s.ignored(i.By) {
			n++
			if v.Dir == "down" {
				downs++
			}
		}
	}
	if n == 0 {
		return 0
	}
	return float64(downs) / float64(n)
}

// justDownvoted reports whether a user's last three votes were all downvotes
// of the same victim, which looks like a grudge.
func (s *Site) justDownvoted(user, victim string) bool {
	l := s.recentVotes[user]
	return len(l) == 3 && !slices.ContainsFunc(l, func(i *store.Item) bool { return i == nil || i.By != victim })
}
