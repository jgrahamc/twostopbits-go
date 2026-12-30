package site

import (
	"strings"
	"time"

	"github.com/jgrahamc/twostopbits-go/internal/markup"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

func rssOp(r *request) {
	r.feed(firstN(keep(r.ranked, (*store.Item).Live), perPage), siteName, siteURL, siteDesc)
}

// followOp is a feed of one user's stories.
func followOp(r *request) {
	u := r.arg("subject")
	if !r.userExists(u) {
		r.notFound("No such user.")
		return
	}
	l := firstN(keep(r.stories, func(i *store.Item) bool { return i.By == u && i.Live() }), perPage)
	r.feed(l, u, siteURL+"user?id="+u, markup.Escape(markup.Unmarkdown(r.profile(u).About)))
}

func (r *request) feed(l []*store.Item, title, to, desc string) {
	r.ctype = "text/xml; charset=utf-8"
	tag := func(name, value string) { r.w("<", name, ">", value, "</", name, ">") }
	r.w(`<rss version="2.0" xmlns:slash="http://purl.org/rss/1.0/modules/slash/"><channel>`)
	tag("title", title)
	tag("link", to)
	tag("description", desc)
	for _, i := range l {
		comments := siteURL + itemURL(i)
		to, site := comments, ""
		if !blank(i.URL) {
			to = markup.Escape(i.URL)
		}
		if s := siteOf(i); s != "" {
			site = " (" + s + ")"
		}
		r.w("<item>")
		tag("title", markup.Escape(xmlText(i.Title))+site)
		tag("link", xmlText(to))
		tag("pubDate", time.Unix(i.Time, 0).UTC().Format(time.RFC1123Z))
		tag("comments", comments)
		tag("commentCount", itoa(len(r.family(i))-1))
		tag("slash:score", itoa(i.Score))
		tag("description", "<![CDATA["+link("Comments", comments)+"]]>")
		r.w("</item>")
	}
	r.w("</channel></rss>")
}

// xmlText removes characters that aren't allowed in XML.
func xmlText(s string) string {
	return strings.Map(func(c rune) rune {
		if c < 32 && c != '\t' && c != '\n' && c != '\r' || c == 0xFFFE || c == 0xFFFF {
			return -1
		}
		return c
	}, s)
}
