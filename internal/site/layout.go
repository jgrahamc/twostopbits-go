package site

import (
	"cmp"
	"fmt"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/jgrahamc/twostopbits-go/internal/markup"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

// layout writes a whole page around body. label is the current entry in the
// navigation bar, and whence the address of the page.
func (r *request) layout(label, title, whence string, body func()) {
	p := r.profile(r.user)
	theme := themes[0]
	if slices.Contains(themes, p.Theme) && staticExists(p.Theme+".css") {
		theme = p.Theme
	}
	if title != "" {
		title = bar + title
	}
	r.w("<!DOCTYPE html>\n", `<html><head><meta charset="UTF-8"><style type="text/css">body { font-size:`, itoa(p.FontSize),
		`pt!important; }</style><link rel="stylesheet" type="text/css" href="/`, theme,
		`.css">`, topColorStyle(p.TopColor), `<link rel="icon" href="/favicon.ico"><meta name="viewport" content="width=device-width, initial-scale=1.0">`,
		`<script type="text/javascript" src="/news.js" defer="defer"></script><title>`, siteName, title,
		`</title></head><body><div class="layout">`)
	if r.takeBreak() {
		r.w(`<div class="noprocrast">`)
		r.breakMessage(whence)
		r.w("</div>")
	} else {
		r.header(label, whence)
		r.w(`<div class="page-content">`)
		body()
		r.w("</div>")
		r.footer()
	}
	r.w("</div></body></html>")
}

// topColor returns the color a user chose for the bars at the top and bottom,
// or "" to leave them to the theme. Profile forms used to be filled in with
// siteColor, so that value doesn't mean that the user chose it.
func topColor(saved string) string {
	if c := strings.ToLower(saved); validColor(c) && c != siteColor {
		return c
	}
	return ""
}

// topColorStyle returns a style for the bars, with text that can be read on
// the color. It has to come after the theme, to replace its colors.
func topColorStyle(saved string) string {
	c := topColor(saved)
	if c == "" {
		return ""
	}
	n, _ := strconv.ParseUint(c, 16, 32)
	text := "fff"
	if 299*(n>>16)+587*(n>>8&255)+114*(n&255) > 128*1000 { // perceived brightness
		text = "000"
	}
	return `<style type="text/css">.topcolor { background-color: #` + c + `; } .topcolor, .topcolor a:link, .topcolor a:visited { color: #` + text +
		`; } .topcolor .topsel a { text-decoration: underline; }</style>`
}

func (r *request) header(label, whence string) {
	top := func(name, to string) string {
		if name == label {
			return `<span class="topsel">` + link(name, to) + "</span>"
		}
		return link(name, to)
	}
	r.w(`<div class="topcolor page-header"><span id="navleft"><a id="logo" href="`, siteURL,
		`"><img src="twostopbits.png"></img></a><span id="page-title">`, link(siteName, "news"), `</span></span><span id="navmain">`,
		strings.Join([]string{top("new", "newest"), top("comments", "newcomments"), top("tags", "tags"), top("ask", "ask"),
			link("submit", "submit")}, bar),
		`</span><span id="navright">`)
	if u := r.user; u != "" {
		if r.userAge(u) < 24*60 {
			r.w(top("welcome", "welcome"), " ")
		}
		r.w(`<span id="userlink">`, r.userLink(u), "</span> (", itoa(r.profile(u).Karma), ") |&nbsp;", top("threads", "threads?id="+u))
	} else {
		r.w(link("login", "login?goto="+urlEncode(whence)))
	}
	r.w("</span></div>")
}

func (r *request) footer() {
	r.w(`<div class="page-footer topcolor"><span class="yclinks">`)
	for _, p := range r.sortedPages() {
		r.w(link(p.URL, "/page?id="+itoa(p.ID)), bar)
	}
	if r.admin(r.user) {
		r.w(link("new page", "/newpage"), bar)
	}
	r.w(link("rss", "rss"), bar, link("source", sourceURL))
	if r.user != "" {
		r.w(bar, link("logout", "logout?token="+r.token()))
	}
	r.w(`</span><form action="search">Search: `, textInput("q", "", 18), "</form><span>", siteName,
		" is a discussion web site about retro computing and gaming.</span>")
	if r.admin(r.user) {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		r.w(fmt.Sprintf("<br><br>%d/%d loaded | %d mb | ", len(r.items), r.maxID, m.HeapAlloc/1e6), link("settings", "newsadmin"))
	}
	r.w("</div>")
}

func (s *Site) sortedPages() []*store.Page {
	var l []*store.Page
	for _, p := range s.pages {
		l = append(l, p)
	}
	slices.SortFunc(l, func(a, b *store.Page) int { return cmp.Compare(a.ID, b.ID) })
	return l
}

// message shows a page with just a message.
func (r *request) message(msg string) {
	r.layout("Message", "Message", "news", func() { r.w(`<span class="admin">`, msg, "</span>") })
}

// Lists

// address returns the address of an op with a query.
func address(op string, query ...string) string {
	for i := 0; i < len(query); i += 2 {
		op += map[bool]string{true: "?", false: "&"}[i == 0] + query[i] + "=" + urlEncode(query[i+1])
	}
	return op
}

// pageNumber is the page of a long list that is asked for, starting at 1.
func (r *request) pageNumber() int {
	n, _ := strconv.Atoi(r.arg("p"))
	return min(max(n, 1), 1000)
}

func pageAddress(here string, page int) string {
	if page <= 1 {
		return here
	}
	if strings.Contains(here, "?") {
		return here + "&p=" + itoa(page)
	}
	return here + "?p=" + itoa(page)
}

// more returns the link to the next page of a list with n entries.
func (r *request) more(here, class string, size, n int) string {
	page := r.pageNumber()
	if (page+1)*size > maxListed || page*size >= n {
		return ""
	}
	return "<li" + class + `><a href="` + pageAddress(here, page+1) + `" rel="nofollow">More</a></li>`
}

// part returns the entries of the current page of a list.
func (r *request) part(l []*store.Item, size int) []*store.Item {
	start := min((r.pageNumber()-1)*size, len(l))
	return firstN(l[start:], size)
}

func (r *request) listPage(l []*store.Item, label, title, here string, numbered bool) {
	r.layout(label, title, pageAddress(here, r.pageNumber()), func() { r.list(l, here, numbered) })
}

func (r *request) list(l []*store.Item, here string, numbered bool) {
	r.w(`<ol class="items-list" start="`, itoa((r.pageNumber()-1)*perPage), `">`)
	for _, i := range r.part(l, perPage) {
		r.w(`<li class="items-list-item">`)
		r.item1(i, pageAddress(here, r.pageNumber()), numbered, true)
		r.w("</li>")
	}
	r.w(r.more(here, ` class="no-number"`, perPage, len(l)), "</ol>")
}

// Noprocrast: users can limit how long they spend on the site.

// takeBreak reports whether the user should be kept out for now.
func (r *request) takeBreak() bool {
	p := r.profiles[r.user]
	if p == nil || !p.NoProcrast {
		return false
	}
	switch {
	case p.FirstView == 0, r.minutesSince(p.FirstView) >= float64(p.MaxVisit) && r.minutesSince(p.LastView) > float64(p.MinAway):
		p.FirstView = r.now()
	case r.minutesSince(p.FirstView) >= float64(p.MaxVisit):
		return true
	}
	p.LastView = r.now()
	r.store.SaveProfile(p)
	return false
}

func (r *request) breakMessage(whence string) {
	p := r.profile(r.user)
	left := 1 + int(float64(p.MinAway)-r.minutesSince(p.LastView))
	r.w("<b>Get back to work!</b><p>Sorry, you can't see this page.  Based on the anti-procrastination parameters you set in your profile, you'll be able to use the site again in ",
		markup.Plural(left, "minute"), ".</p><p>(If you got this message after submitting something, don't worry, the submission was processed.)</p>",
		"<p>To change your anti-procrastination settings, go to your profile by clicking on your username.  If <tt>noprocrast</tt> is set to <tt>yes</tt>, you'll be limited to sessions of <tt>maxvisit</tt> minutes, with <tt>minaway</tt> minutes between them.</p><p></p>",
		link("<u>retry</u>", whence), "<br><br>")
}

// goTo is a hidden field with the page to return to after logging in.
func goTo(to string) url.Values { return url.Values{"goto": {to}} }
