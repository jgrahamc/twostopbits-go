package site

import (
	"fmt"
	"math"
	"strings"

	"github.com/jgrahamc/twostopbits-go/internal/markup"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

func itemURL(i *store.Item) string { return "item?id=" + itoa(i.ID) }

func ago(minutes float64) string {
	m := int(minutes)
	switch {
	case m >= 1440:
		return markup.Plural(m/1440, "day") + " ago"
	case m >= 60:
		return markup.Plural(m/60, "hour") + " ago"
	}
	return markup.Plural(m, "minute") + " ago"
}

// item1 shows one item. whence is the page it is shown on, numbered is set in
// numbered lists, and inList in all lists.
func (r *request) item1(i *store.Item, whence string, numbered, inList bool) {
	switch i.Type {
	case store.Comment:
		r.voteLinks(i, whence, true)
		r.commentBody(i, whence, commentStyle{parent: true, on: inList})
	case store.PollOpt:
		r.pollOption(i, whence)
	default:
		r.story(i, whence, numbered)
	}
}

func (r *request) story(i *store.Item, whence string, numbered bool) {
	if !r.canSee(r.user, i) && len(i.Kids) == 0 {
		return
	}
	r.w(`<div class="itemhead">`)
	r.voteLinks(i, whence, false)
	r.titleLine(i)
	r.w(`</div><div class="subtext">`)
	r.itemLine(i)
	if r.canSee(r.user, i) {
		comments := "discuss"
		if n := r.visibleFamily(r.user, i) - 1; n > 0 {
			comments = markup.Plural(n, "comment")
		}
		r.w(bar, link(comments, itemURL(i)))
	}
	r.editLink(i)
	if i.Type == store.Poll && (r.admin(r.user) || r.author(r.user, i)) {
		r.w(bar, link("add choice", "addopt?id="+itoa(i.ID)))
	}
	if !numbered {
		r.flagLink(i, whence)
	}
	if r.admin(r.user) {
		r.actionLink("lock", un(i.HasKey("locked"))+"lock", i, whence)
	}
	r.killLinks(i, whence)
	if r.admin(r.user) && i.URL != "" {
		r.actionLink("nuke", unDash(r.ignored(i.By))+"nuke", i, whence)
	}
	r.deleteLink(i, whence)
	r.w("</div>")
}

func (r *request) titleLine(i *store.Item) {
	r.w(`<span class="comtitle">`)
	if r.canSee(r.user, i) {
		r.deadMark(i)
		r.titleLink(i)
		if i.Year != "" {
			r.w(siteBit(" (" + link(i.Year, "/year?q="+i.Year) + ")"))
		}
		if i.Tags != "" {
			var l []string
			for _, t := range strings.Fields(i.Tags) {
				l = append(l, tagLink(t))
			}
			r.w(siteBit(" (" + strings.Join(l, " ") + ")"))
		}
		if site := siteOf(i); site != "" {
			archive := ""
			if i.ArchiveURL != "" {
				archive = bar + link("ia", i.ArchiveURL)
			}
			r.w(siteBit(" (" + link(site, "from?site="+site) + archive + ")"))
		}
	} else {
		r.w(deadText(i))
	}
	r.w("</span>")
}

func siteBit(s string) string { return `<span class="comhead sitebit">` + s + "</span>" }

func tagLink(t string) string { return link(t, "/tag?q="+t) }

func (r *request) titleLink(i *store.Item) {
	href, rel := "", ""
	if i.URL == "" {
		href = ` href="` + itemURL(i) + `"`
	} else {
		if i.Live() || r.author(r.user, i) || r.editor(r.user) {
			href = ` href="` + i.URL + `"`
		}
		if i.RealScore() <= followKarma {
			rel = ` rel="nofollow"`
		}
	}
	r.w("<a", href, rel, ">", i.Title, "</a>")
}

// deadText stands in for an item that the user can't see.
func deadText(i *store.Item) string {
	if i.Deleted {
		return "[deleted]"
	}
	return "[dead]"
}

func (r *request) deadMark(i *store.Item) {
	if i.Dead && r.seesDead(r.user) {
		r.w(" [dead] ")
	}
	if i.Deleted && r.admin(r.user) {
		r.w(" [deleted] ")
	}
}

func (r *request) voteLinks(i *store.Item, whence string, down bool) {
	arrow := func(dir, class, rotate string) {
		who := ""
		if r.user != "" {
			who = "&by=" + r.user + "&token=" + r.token()
		}
		r.w(fmt.Sprintf(`<a class="votelink %s" data-id="%d" data-dir="%s" alt="%svote" href="vote?for=%d&dir=%s%s&whence=%s"><div class="votearrow%s"></div></a>`,
			class, i.ID, dir, dir, i.ID, dir, who, urlEncode(whence), rotate))
	}
	const space = `<img src="s.gif" width=14></img>`
	r.w(`<span class="votelinks">`)
	switch {
	case r.canSee(r.user, i) && (r.user == "" || !r.voted(r.user, i)):
		arrow("up", "uplink", "")
		if down && (r.admin(r.user) || r.age(i) < downvoteTime) && r.canVote(r.user, i, "down") {
			arrow("down", "downlink", " rotate180")
		}
	case r.author(r.user, i):
		r.w("<font color=#ff6600>*</font><br>", space)
	default:
		r.w(space)
	}
	r.w("</span>")
}

// itemLine shows the score, author and age of an item.
func (r *request) itemLine(i *store.Item) {
	if !r.canSee(r.user, i) {
		return
	}
	if i.IsStory() || r.author(r.user, i) {
		r.w(itemScore(i))
	}
	r.w(r.userLink(i.By), " ", link(ago(r.age(i)), itemURL(i)))
}

func itemScore(i *store.Item) string {
	score, by := i.Score, " by "
	if i.Type == store.PollOpt {
		score, by = i.RealScore(), ""
	}
	return fmt.Sprintf(`<span class="itemscore" data-score="%d" id="score_%d">%s</span>%s`,
		i.Score, i.ID, markup.Plural(score, "point"), by)
}

func (r *request) userLink(u string) string {
	name := u
	if r.editor(r.user) {
		if r.ignored(u) {
			name = `<span class="editor">` + u + "</span>"
		} else if r.userAge(u) < noobTime {
			name = `<span class="noob">` + u + "</span>"
		}
	}
	return link(name, "user?id="+u)
}

// Links to actions on an item

func un(on bool) string {
	if on {
		return "un"
	}
	return ""
}

func unDash(on bool) string {
	if on {
		return "un-"
	}
	return ""
}

func (r *request) actionLink(op, text string, i *store.Item, whence string) {
	r.w(bar, r.action(text, op, "id", itoa(i.ID), "whence", whence))
}

// action is a link that changes something.
func (r *request) action(text, op string, query ...string) string {
	return link(text, address(op, append(query, "token", r.token())...))
}

func (r *request) editLink(i *store.Item) {
	if r.canEdit(r.user, i) {
		r.w(bar, link("edit", "edit?id="+itoa(i.ID)))
	}
}

func (r *request) flagLink(i *store.Item, whence string) {
	if !r.canFlag(r.user, i) {
		return
	}
	flagged := false
	for _, u := range i.Flags {
		flagged = flagged || u == r.user
	}
	r.actionLink("flag", un(flagged)+"flag", i, whence)
	if r.admin(r.user) && len(i.Flags) > manyFlags {
		text := "noted"
		if i.HasKey("nokill") {
			text = "un-notice"
		}
		r.w(bar, markup.Plural(len(i.Flags), "flag"), " ", r.action(text, "note", "id", itoa(i.ID), "whence", whence))
	}
}

func (r *request) killLinks(i *store.Item, whence string) {
	if r.admin(r.user) {
		r.actionLink("kill", un(i.Dead)+"kill", i, whence)
		r.actionLink("blast", unDash(r.ignored(i.By))+"blast", i, whence)
	}
}

func (r *request) deleteLink(i *store.Item, whence string) {
	if r.canDelete(r.user, i) {
		r.w(bar, link(un(i.Deleted)+"delete", address("delete", "id", itoa(i.ID), "whence", whence)))
	}
}

// Comments

type commentStyle struct {
	tree   bool // part of a thread, so it can be replied to
	depth  int
	parent bool // link to the parent
	on     bool // link to the story
}

// tree shows a comment and what's below it.
func (r *request) tree(i *store.Item, whence string, depth int, top bool) {
	if !r.canSeeBelow(r.user, i) {
		return
	}
	r.w("<li>")
	r.voteLinks(i, whence, true)
	r.commentBody(i, whence, commentStyle{tree: true, depth: depth, parent: top, on: top})
	r.subtrees(i, whence, depth+1)
	r.w("</li>")
}

func (r *request) subtrees(i *store.Item, whence string, depth int) {
	kids := r.kids(i)
	if len(kids) == 0 {
		return
	}
	r.w(`<ul class="comments-list">`)
	for _, k := range best(len(kids), kids, r.rank) {
		r.tree(k, whence, depth, false)
	}
	r.w("</ul>")
}

func (r *request) commentBody(i *store.Item, whence string, st commentStyle) {
	visible := r.canSee(r.user, i)
	r.w(`<div class="comhead">`)
	if r.author(r.user, i) {
		r.w(`<span class="opcomment topcol">`)
		r.itemLine(i)
		r.w("</span>")
	} else {
		r.itemLine(i)
	}
	if parent := r.items[i.Parent]; st.parent && parent != nil {
		if visible {
			r.w(bar)
		}
		r.w(link("parent", itemURL(parent)))
	}
	r.editLink(i)
	r.killLinks(i, whence)
	r.deleteLink(i, whence)
	if !st.tree && !strings.HasPrefix(whence, "newcomments") {
		r.flagLink(i, whence)
	}
	r.deadMark(i)
	if st.on {
		root := r.root(i)
		r.w(" | on: ", link(markup.Ellipsize(root.Title, 50), itemURL(root)))
	}
	r.w("</div>")

	class := "comment"
	if i.Score <= 0 { // the style sheet fades these
		class = fmt.Sprintf("comment comment-%d", -i.Score)
	}
	text := i.Text
	if !visible {
		text = deadText(i)
	} else if !i.Live() && !r.author(r.user, i) {
		text = `<span class="dead">` + text + "</span>"
	}
	r.w(fmt.Sprintf(`<div class="%s" data-score="%d">%s</div>`, class, i.Score, text))

	if st.tree && visible && i.Live() {
		r.w(`<div class="comfoot">`)
		if !i.HasKey("neutered") && r.replyable(i, st.depth) && r.commentsOpen(i) {
			r.w(link("reply", address("reply", "id", itoa(i.ID), "whence", whence)))
		}
		r.w("</div>")
	}
}

// replyable delays replies to deeply nested comments, to calm down arguments.
func (r *request) replyable(i *store.Item, depth int) bool {
	return depth < 2 || r.age(i) > math.Pow(float64(depth-1), 1.8)
}

// Polls

func (r *request) pollOption(i *store.Item, whence string) {
	r.w("<tr><td valign=top>")
	r.voteLinks(i, whence, false)
	r.w(`</td><td class="comment"><div class="pollopt">`)
	text := i.Text
	if !blank(i.Title) {
		text = i.Title
	}
	switch {
	case !r.canSee(r.user, i):
		r.w(deadText(i))
	case !i.Live():
		r.w(`<span class="dead">`, text, "</span>")
	case !blank(i.Title) && i.URL != "":
		r.w(link(i.Title, i.URL))
	default:
		r.w(i.Text)
	}
	r.w(`</div></td></tr><tr><td></td><td class="default"><span class="comhead">`, itemScore(i))
	r.editLink(i)
	if r.admin(r.user) {
		r.actionLink("kill", un(i.Dead)+"kill", i, whence)
	}
	r.deleteLink(i, whence)
	r.deadMark(i)
	r.w("</span></td></tr>")
}
