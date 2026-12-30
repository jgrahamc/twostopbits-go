package site

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/jgrahamc/twostopbits-go/internal/store"
)

// best returns the n items with the highest score. Equal items keep their
// order.
func best(n int, l []*store.Item, score func(*store.Item) float64) []*store.Item {
	type scored struct {
		i *store.Item
		s float64
	}
	all := make([]scored, len(l))
	for n, i := range l {
		all[n] = scored{i, score(i)}
	}
	slices.SortStableFunc(all, func(a, b scored) int { return cmp.Compare(b.s, a.s) })
	out := make([]*store.Item, 0, min(n, len(all)))
	for _, x := range firstN(all, n) {
		out = append(out, x.i)
	}
	return out
}

// Ranking: votes divided by a power of the age in hours, with penalties for
// questions, lightweight posts and controversial threads.
const (
	gravity           = 1.8
	timeBase          = 120
	otherFactor       = .5 // comments
	noURLFactor       = .4
	lightweightFactor = .3
	rankedStories     = 1000 // only this many of the newest stories are ranked
)

func (s *Site) rank(i *store.Item) float64 {
	base := float64(i.RealScore() - 1)
	if base > 0 {
		base = math.Pow(base, .8)
	}
	factor := s.controversy(i)
	switch {
	case !i.IsStory():
		factor = otherFactor
	case strings.TrimSpace(i.URL) == "":
		factor = noURLFactor
	case s.lightweight(i):
		factor = min(lightweightFactor, factor)
	}
	return base / math.Pow((s.age(i)+timeBase)/60, gravity) * factor
}

// controversy lowers items that have more comments than votes.
func (s *Site) controversy(i *store.Item) float64 {
	n := s.visibleFamily("", i)
	if n <= 20 {
		return 1
	}
	return min(1, math.Pow(float64(i.RealScore())/float64(n), 2))
}

func (s *Site) lightweight(i *store.Item) bool {
	if i.Dead || i.HasKey("rally") || i.HasKey("image") || s.lightweights[siteOf(i)] {
		return true
	}
	switch strings.ToLower(i.URL[strings.LastIndex(i.URL, ".")+1:]) {
	case "png", "jpg", "jpeg", "svg":
		return true
	}
	return false
}

// rerank orders the front page again. It is called when something changes and
// periodically, since ranks fall as stories age.
func (s *Site) rerank() { s.ranked = best(maxListed, firstN(s.stories, rankedStories), s.rank) }

func (s *Site) topStories(user string) []*store.Item {
	return keep(s.ranked, func(i *store.Item) bool { return i.RealScore() >= 1 && s.canSee(user, i) })
}

func realScore(i *store.Item) float64 { return float64(i.RealScore()) }

// activity ranks stories by the number and freshness of their comments.
func (s *Site) activity(i *store.Item) float64 {
	sum := 0.0
	for _, c := range s.family(i)[1:] {
		sum += max(0, 1500-s.age(c))
	}
	return sum
}

// averageScore is the average score of a user's comments, leaving out the
// newest five and the best one. It is nil if there are too few.
func (s *Site) averageScore(user string) *float64 {
	c := s.commentsBy(user, 50)
	if len(c) <= 15 {
		return nil
	}
	var scores []int
	for _, i := range c[5:] {
		if !i.Deleted {
			scores = append(scores, i.Score)
		}
	}
	if len(scores) < 2 {
		return nil
	}
	slices.Sort(scores)
	sum := 0
	for _, n := range scores[:len(scores)-1] {
		sum += n
	}
	avg := float64(sum) / float64(len(scores)-1)
	return &avg
}

func (s *Site) submissions(user string) (out []*store.Item) {
	for _, id := range s.profile(user).Submitted {
		if i := s.items[id]; i != nil {
			out = append(out, i)
		}
	}
	return
}

func (s *Site) commentsBy(user string, limit int) []*store.Item {
	return firstN(keep(s.submissions(user), func(i *store.Item) bool { return i.Type == store.Comment }), limit)
}
