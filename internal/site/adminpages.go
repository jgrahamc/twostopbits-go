package site

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jgrahamc/twostopbits-go/internal/markup"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

// Static pages

func pageOp(r *request) {
	id, _ := strconv.Atoi(r.arg("id"))
	p := r.pages[id]
	if p == nil {
		r.notFound("No such page.")
		return
	}
	r.layout("", p.Title, "/page?id="+itoa(id), func() {
		text := strings.TrimSpace(strings.ReplaceAll(p.Text, "\r", ""))
		r.w("<h4>", p.Title, "</h4><div>", markup.Markdown(text, 80, true), "</div>")
		if r.admin(r.user) {
			r.w(link("edit", "/editpage?id="+itoa(id)), bar, r.action("delete", "/deletepage", "id", itoa(id)))
		}
	})
}

func (r *request) pageForm(op string, p store.Page) {
	r.layout("", "Page", op, func() {
		r.w(`<form method=post action="`, op, `">`, r.authField(), "<table>")
		if p.ID == 0 {
			r.w(row("create a page"), row("url:", textInput("url", "", 10)))
		} else {
			r.w(row("edit a page" + hidden("id", itoa(p.ID))))
		}
		r.w(row("title:", textInput("title", p.Title, 40)), row("text:", textarea("text", 20, 80, markup.EscapeTags(p.Text))),
			row(submitButton("save")), "</table></form>")
	})
}

func newPageOp(r *request) { r.pageForm("newpage", store.Page{}) }

func newPagePost(r *request) {
	if !r.checkAuth() {
		return
	}
	id := 1
	for n := range r.pages {
		id = max(id, n+1)
	}
	r.pages[id] = &store.Page{ID: id, URL: r.arg("url")}
	r.savePage(r.pages[id])
}

func (r *request) savePage(p *store.Page) {
	p.Title, p.Text = r.arg("title"), r.arg("text")
	r.store.SavePage(p)
	r.redirect("/page?id=" + itoa(p.ID))
}

func (r *request) pageArg() *store.Page {
	id, _ := strconv.Atoi(r.arg("id"))
	if r.pages[id] == nil {
		r.notFound("No such page.")
	}
	return r.pages[id]
}

func editPageOp(r *request) {
	if p := r.pageArg(); p != nil {
		r.pageForm("editpage", *p)
	}
}

func editPagePost(r *request) {
	if p := r.pageArg(); p != nil && r.checkAuth() {
		r.savePage(p)
	}
}

func deletePageOp(r *request) {
	if p := r.pageArg(); p != nil && r.checkAuth() {
		delete(r.pages, p.ID)
		r.store.DeletePage(p.ID)
		r.redirect("/")
	}
}

// Settings

func (s *Site) settings() []field {
	words := func(name string, l []string) field {
		return field{kind: wordsField, name: name, value: strings.Join(l, " "), view: true, edit: true}
	}
	var light []string
	for x := range s.lightweights {
		light = append(light, x)
	}
	slices.Sort(light)
	return []field{words("comment-kill", s.commentKill), words("comment-ignore", s.commentIgnore), words("lightweights", light)}
}

func newsAdminOp(r *request) {
	single := func(op, name, button string, extra ...string) {
		r.w(`<br><br><form method=post action="`, op, `">`, strings.Join(extra, ""), r.authField(),
			`<input type=text name="`, name, `" size=20> `, submitButton(button), "</form>")
	}
	r.layout("", "newsadmin", "newsadmin", func() {
		r.fieldForm("newsadmin", r.settings())
		single("killall", "id", "kill all by")
		single("banip", "ip", "ban ip", hidden("ban", "yes"))
	})
}

func newsAdminPost(r *request) {
	if !r.checkAuth() {
		return
	}
	r.readFields(r.settings(), func(name, v string) {
		words := strings.Fields(v)
		switch name {
		case "comment-kill":
			r.commentKill = words
			r.store.SaveList(name, store.FromStrings(words))
		case "comment-ignore":
			r.commentIgnore = words
			r.store.SaveList(name, store.FromStrings(words))
		case "lightweights":
			clear(r.lightweights)
			for _, w := range words {
				r.lightweights[w] = true
			}
			r.saveSet(name, r.lightweights)
		}
	})
	newsAdminOp(r)
}

func killAllPost(r *request) {
	if !r.checkAuth() {
		return
	}
	u := r.arg("id")
	if !r.userExists(u) {
		r.redirect("newsadmin")
		return
	}
	for _, i := range r.submissions(u) {
		r.kill(i, "all")
	}
	r.redirect("submitted?id=" + u)
}

func banIPOp(r *request) {
	if r.checkAuth() {
		if ip := oldIP(r.arg("ip")); ip != "" {
			r.banIP(r.user, ip, r.arg("ban") == "yes")
		}
		r.redirect("badips")
	}
}

func banSiteOp(r *request) {
	if r.checkAuth() {
		if kind := r.arg("kind"); r.arg("site") != "" && (kind == "" || kind == "kill" || kind == "ignore") {
			r.banSite(r.user, r.arg("site"), kind)
		}
		r.redirect("badsites")
	}
}

// Scrub rules

func (r *request) scrubPage(msg string) {
	var from, to []string
	for _, x := range r.scrubRules {
		from, to = append(from, x[0]), append(to, x[1])
	}
	area := func(name string, l []string) string {
		cols := 20
		for _, x := range l {
			cols = max(cols, len(x))
		}
		return textarea(name, len(l)+3, cols, markup.EscapeTags("\n" + strings.Join(l, "\n"))[1:])
	}
	r.layout("Scrubrules", "Scrubrules", "scrubrules", func() {
		if msg != "" {
			r.w(msg, "<br><br>")
		}
		r.w(`<form method=post action="scrubrules">`, r.authField(), "From: ", area("from", from), " To: ", area("to", to),
			"<br><br>", submitButton("update"), "</form>")
	})
}

func scrubPost(r *request) {
	if !r.checkAuth() {
		return
	}
	lines := func(name string) []string {
		return strings.Split(strings.TrimRight(strings.ReplaceAll(r.arg(name), "\r", ""), "\n"), "\n")
	}
	from, to := lines("from"), lines("to")
	// Rules that delete text have an empty line in "to", which may be last.
	for len(to) < len(from) {
		to = append(to, "")
	}
	if len(from) != len(to) {
		r.scrubPage("To and from should be same length.")
		return
	}
	r.scrubRules = nil
	for n := range from {
		if from[n] != "" {
			r.scrubRules = append(r.scrubRules, [2]string{from[n], to[n]})
		}
	}
	r.saveScrubRules()
	r.scrubPage("Changes saved.")
}

// Lists for moderators

func flaggedOp(r *request) {
	r.selected(func(i *store.Item) bool { return i.Live() && !i.HasKey("nokill") && len(i.Flags) > manyFlags })
}

func killedOp(r *request) { r.selected(func(i *store.Item) bool { return i.Dead }) }

func (r *request) selected(f func(*store.Item) bool) {
	const space = `<img src="s.gif" height=35 width=0>`
	r.layout(r.op, r.op, pageAddress(r.op, r.pageNumber()), func() {
		r.list(keep(r.stories, f), r.op, false)
		r.w(space, space)
		r.list(keep(r.comments, f), r.op, false)
	})
}

func (s *Site) days(t int64) string { return itoa(int(math.RoundToEven(s.minutesSince(t) / 1440))) }

func (r *request) userLinks(l ...[]*store.Item) string {
	var names []string
	for _, i := range slices.Concat(l...) {
		names = append(names, i.By)
	}
	out := ""
	for _, u := range dedup(names) {
		out += r.userLink(u) + " "
	}
	return out
}

// badSitesOp shows the sites with several dead stories and all banned ones.
func badSitesOp(r *request) {
	dead := map[string][]*store.Item{}
	for _, i := range r.stories {
		if x := siteOf(i); i.Dead && x != "" {
			dead[x] = append(dead[x], i)
		}
	}
	if x := r.arg("site"); x != "" {
		r.listPage(dead[x], "", "killed at "+markup.Escape(x), address("badsites", "site", x), true)
		return
	}
	var sites []string
	for x, l := range dead {
		if len(l) > 2 || r.bannedSites[x] != nil {
			sites = append(sites, x)
		}
	}
	for x := range r.bannedSites {
		if dead[x] == nil {
			sites = append(sites, x)
		}
	}
	slices.SortFunc(sites, func(a, b string) int { return cmp.Or(len(dead[b])-len(dead[a]), cmp.Compare(a, b)) })
	r.table("badsites", []string{"Dead", "Days", "Site", "O", "K", "I", "Users"}, func() {
		for _, x := range sites {
			count, days, ban := "", "", banKind(r.bannedSites[x])
			if l := dead[x]; l != nil {
				count, days = link(itoa(len(l)), address("badsites", "site", x)), r.days(l[0].Time)
			}
			set := func(kind, class string) string {
				mark := "x"
				if ban != "" && (kind == ban || kind == "") {
					mark = `<span class="` + class + `">x</span>`
				}
				return "<td>" + r.action(mark, "bansite", "site", x, "kind", kind) + "</td>"
			}
			r.w("<tr>", right(count), right(days), "<td>", markup.Escape(x), "</td>", set("", "banned"), set("kill", "killed"), set("ignore", "ignored"),
				"<td>", r.userLinks(dead[x]), "</td></tr>")
		}
	})
}

// badIPsOp shows the addresses with several dead items and all banned ones,
// worst first.
func badIPsOp(r *request) {
	dead, live := map[string][]*store.Item{}, map[string][]*store.Item{}
	for id := r.maxID; id > 0; id-- {
		if i := r.items[id]; i == nil {
			continue
		} else if i.Dead && canComment(i) {
			dead[oldIP(i.IP)] = append(dead[oldIP(i.IP)], i)
		} else {
			live[oldIP(i.IP)] = append(live[oldIP(i.IP)], i)
		}
	}
	if ip := r.arg("ip"); ip != "" {
		l, what := live[ip], "live"
		if r.arg("dead") != "" {
			l, what = dead[ip], "dead"
		}
		r.listPage(l, "", what+" from "+markup.Escape(ip), address("badips", "ip", ip, "dead", r.arg("dead")), true)
		return
	}
	var ips []string
	for ip, l := range dead {
		if len(l) > 1 || r.bannedIPs[ip] != nil {
			ips = append(ips, ip)
		}
	}
	for ip := range r.bannedIPs {
		if dead[ip] == nil {
			ips = append(ips, ip)
		}
	}
	latest := func(l []*store.Item) int64 {
		if len(l) == 0 {
			return 0
		}
		return l[0].Time
	}
	badness := func(ip string) float64 {
		b := float64(len(dead[ip])) / max(.9, float64(len(live[ip])*len(live[ip]))) /
			math.Pow(r.minutesSince(latest(dead[ip]))/1440+1, 2)
		for _, i := range slices.Concat(dead[ip], live[ip]) {
			if i.By != slices.Concat(dead[ip], live[ip])[0].By {
				return b * 20
			}
		}
		return b
	}
	slices.SortFunc(ips, func(a, b string) int { return cmp.Or(cmp.Compare(badness(b), badness(a)), cmp.Compare(a, b)) })
	r.table("badips", []string{"IP", "Days", "Dead", "Live", "Users"}, func() {
		for _, ip := range ips {
			name, ban, days := markup.Escape(ip), "yes", ""
			if r.bannedIPs[ip] != nil {
				name, ban = `<span class="banned">`+name+"</span>", ""
			}
			if t := max(latest(dead[ip]), latest(live[ip])); t > 0 {
				days = r.days(t)
			}
			r.w("<tr><td>", r.action(name, "banip", "ip", ip, "ban", ban), "</td>", right(days),
				right(link(itoa(len(dead[ip])), address("badips", "ip", ip, "dead", "1"))),
				right(link(itoa(len(live[ip])), address("badips", "ip", ip))),
				"<td>", r.userLinks(dead[ip], live[ip]), "</td></tr>")
		}
	})
}

func badGuysOp(r *request) {
	l := r.users(func(_ string, p *store.Profile) bool { return p.Ignore })
	slices.SortStableFunc(l, func(a, b string) int { return cmp.Compare(r.profile(b).Created, r.profile(a).Created) })
	r.userTable(l)
}

func editorsOp(r *request) {
	r.userTable(r.users(func(_ string, p *store.Profile) bool { return p.Auth > 0 }))
}

func (r *request) userTable(l []string) {
	r.table(r.op, nil, func() {
		for _, u := range l {
			r.w(row(r.userLink(u)))
		}
	})
}

// table shows a page with a table and a row of headings.
func (r *request) table(op string, headings []string, body func()) {
	r.layout(op, op, op, func() {
		r.w(spacedTable)
		if headings != nil {
			r.w(row(headings...))
		}
		body()
		r.w("</table>")
	})
}

// Statistics

func (r *request) loginsPage(l []loginRecord) {
	r.table(r.op, nil, func() {
		for n := len(l) - 1; n >= max(0, len(l)-100); n-- {
			r.w(row(time.Unix(l[n].time, 0).UTC().Format(time.DateTime), markup.Escape(l[n].ip), markup.Escape(l[n].user)))
		}
	})
}

func opTimesOp(r *request) {
	var names []string
	for n := range r.stats.ops {
		names = append(names, n)
	}
	slices.Sort(names)
	r.table("optimes", nil, func() {
		r.w("<tr><td>op</td>", right("avg ms"), right("med ms"), right("req"), right("total s"), "</tr>", spaceRow(10))
		for _, n := range names {
			o := r.stats.ops[n]
			r.w("<tr><td>", n, "</td>", right(fmt.Sprintf("%.1f", o.average())), right(fmt.Sprint(o.median())), right(itoa(o.count)),
				right(fmt.Sprintf("%.0f", o.average()*float64(o.count)/1000)), "</tr>")
		}
	})
}

func (r *request) visitorTable(count func(*visitor) int, min int) {
	var ips []string
	for ip, v := range r.visitors.byIP {
		if count(v) > min {
			ips = append(ips, ip)
		}
	}
	slices.SortFunc(ips, func(a, b string) int { return count(r.visitors.byIP[b]) - count(r.visitors.byIP[a]) })
	r.table(r.op, nil, func() {
		for _, ip := range ips {
			n := count(r.visitors.byIP[ip])
			r.w(row(markup.Escape(ip), itoa(n), fmt.Sprintf("%.1f%%", 100*float64(n)/float64(r.visitors.total))))
		}
	})
}

func topIPsOp(r *request) { r.visitorTable(func(v *visitor) int { return v.requests }, 100) }

func spurnedOp(r *request) { r.visitorTable(func(v *visitor) int { return v.refused }, 0) }
