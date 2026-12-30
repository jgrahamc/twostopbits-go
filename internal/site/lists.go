package site

import (
	"cmp"
	"regexp"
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

// searchOp finds the items that contain every word. Words can be regular
// expressions.
func searchOp(r *request) {
	q := r.arg("q")
	var words []func(string) bool
	for _, w := range firstN(strings.Fields(q), 10) {
		words = append(words, matcher(w))
	}
	found := keep(slices.Concat(r.stories, r.comments), func(i *store.Item) bool {
		return r.canSee(r.user, i) && !slices.ContainsFunc(words, func(match func(string) bool) bool {
			return !match(i.Title) && !match(i.URL) && !match(i.By) && !match(i.Text)
		})
	})
	r.listPage(found, "search", `Search results for "`+markup.Escape(q)+`"`, address("search", "q", q), true)
}

// matcher returns a case-insensitive test for a word or regular expression.
func matcher(w string) func(string) bool {
	if regexp.QuoteMeta(w) != w {
		if re, err := regexp.Compile("(?i:" + w + ")"); err == nil {
			return re.MatchString
		}
	}
	w = strings.ToLower(w) // much faster than a regular expression
	return func(s string) bool { return strings.Contains(strings.ToLower(s), w) }
}

func tagsOp(r *request) {
	counts := r.tagCounts()
	var tags []string
	for t := range counts {
		tags = append(tags, t)
	}
	slices.SortFunc(tags, func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
	})
	r.layout("tags", "Tags", "tags", func() {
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
