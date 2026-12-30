package site

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jgrahamc/twostopbits-go/internal/markup"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

func newsOp(r *request) { r.listPage(r.topStories(r.user), "", "", "news", true) }

func activeOp(r *request) {
	l := best(maxListed, firstN(r.stories, 2000), r.activity)
	r.listPage(r.visible(r.user, l), "active", "Active Threads", "active", true)
}

// noobsPage lists what was posted within two days of creating an account.
func (r *request) noobsPage(l []*store.Item) {
	r.listPage(keep(l, func(i *store.Item) bool {
		return r.canSee(r.user, i) && r.userAge(i.By)-r.age(i) < 2*24*60
	}), "noobs", "New Accounts", r.op, true)
}

// storyList shows the visible stories that satisfy f.
func (r *request) storyList(label, title, here string, f func(*store.Item) bool) {
	r.listPage(keep(r.stories, func(i *store.Item) bool { return r.canSee(r.user, i) && f(i) }), label, title, here, true)
}

func askOp(r *request) {
	r.storyList("ask", "Ask", "ask", func(i *store.Item) bool { return i.URL == "" })
}

func fromOp(r *request) {
	site := r.arg("site")
	r.storyList("from", "Submissions from "+markup.Escape(site), address("from", "site", site),
		func(i *store.Item) bool { return site != "" && siteOf(i) == site })
}

func tagOp(r *request) {
	tag := r.arg("q")
	r.storyList("tag", `Stories tagged "`+markup.Escape(tag)+`"`, address("tag", "q", tag),
		func(i *store.Item) bool { return slices.Contains(strings.Fields(i.Tags), tag) })
}

func noTagsOp(r *request) {
	r.storyList("notags", "Stories with no tags", "notags", func(i *store.Item) bool { return blank(i.Tags) })
}

func yearOp(r *request) {
	year := r.arg("q")
	r.storyList("year", `Stories with year "`+markup.Escape(year)+`"`, address("year", "q", year),
		func(i *store.Item) bool { return i.Year == year && year != "" })
}

// searchOp finds the items that contain every word. It doesn't take regular
// expressions, because a slow one would hold up all other visitors.
func searchOp(r *request) {
	q := r.arg("q")
	if rs := []rune(q); len(rs) > lineLimit {
		q = string(rs[:lineLimit])
	}
	words := firstN(strings.Fields(strings.ToLower(q)), 10)
	found := keep(slices.Concat(r.stories, r.comments), func(i *store.Item) bool {
		if !r.canSee(r.user, i) {
			return false
		}
		text := strings.ToLower(i.Title + "\n" + i.URL + "\n" + i.By + "\n" + i.Text)
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
	})
	r.listPage(found, "search", `Search results for "`+markup.Escape(q)+`"`, address("search", "q", q), true)
}

// tagsByCount returns all tags, the most used ones first, and their counts.
func (s *Site) tagsByCount() ([]string, map[string]int) {
	counts := s.tagCounts()
	var tags []string
	for t := range counts {
		tags = append(tags, t)
	}
	slices.SortFunc(tags, func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
	})
	return tags, counts
}

func tagsOp(r *request) {
	tags, counts := r.tagsByCount()
	r.layout("tags", "Tags", "tags", func() {
		r.w("<p>", underlink("graph of the tags", "taggraph"), "</p>")
		r.w(spacedTable)
		for n, t := range firstN(tags, tagCount) {
			r.w("<tr>", right(tagLink(t)+" "+itoa(counts[t])), "</tr>")
			if n%10 == 9 {
				r.w(spaceRow(30))
			}
		}
		r.w("</table>")
	})
}

// tagGraph is what the script in taggraph.html draws.
type tagGraph struct {
	Tags  [][2]any `json:"tags"`  // name and number of stories
	Links [][3]int `json:"links"` // two positions in Tags, and the number of stories with both
}

// tagGraph returns the n most used tags, and how often they are used together.
func (s *Site) tagGraph(n int) tagGraph {
	g := tagGraph{[][2]any{}, [][3]int{}}
	tags, counts := s.tagsByCount()
	position := map[string]int{}
	for p, t := range firstN(tags, n) {
		position[t] = p
		g.Tags = append(g.Tags, [2]any{t, counts[t]})
	}
	pairs := map[[2]int]int{}
	for _, i := range s.stories {
		if !i.Live() {
			continue
		}
		var l []int
		for _, t := range dedup(strings.Fields(i.Tags)) {
			if p, ok := position[t]; ok {
				l = append(l, p)
			}
		}
		slices.Sort(l)
		for x, b := range l {
			for _, a := range l[:x] {
				pairs[[2]int{a, b}]++
			}
		}
	}
	for p, count := range pairs {
		g.Links = append(g.Links, [3]int{p[0], p[1], count})
	}
	slices.SortFunc(g.Links, func(a, b [3]int) int { return slices.Compare(a[:], b[:]) })
	return g
}

//go:embed taggraph.html
var tagGraphPage string

func tagGraphOp(r *request) {
	b, _ := json.Marshal(r.tagGraph(graphTagCount)) // also escapes <, > and &
	r.layout("tags", "Tag Graph", "taggraph", func() {
		r.w(strings.Replace(tagGraphPage, "DATA", string(b), 1))
	})
}
