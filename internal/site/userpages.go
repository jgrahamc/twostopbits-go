package site

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jgrahamc/twostopbits-go/internal/sexp"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

func userOp(r *request) {
	if u := r.arg("id"); r.userExists(u) {
		r.userPage(u, "")
	} else {
		r.status = 404
		r.message("No such user.")
	}
}

func (r *request) userPage(subject, msg string) {
	r.layout("", "Profile: "+subject, "user?id="+subject, func() {
		if msg != "" {
			r.w("<b>", msg, "</b><br><br>")
		}
		r.fieldForm("user", r.userFields(subject), hidden("id", subject))
		posts := r.submissions(subject)
		if slices.ContainsFunc(posts, func(i *store.Item) bool { return i.Type == store.Story }) {
			r.w(underlink("submissions", "submitted?id="+subject))
		}
		if slices.ContainsFunc(posts, func(i *store.Item) bool { return i.Type == store.Comment }) {
			r.w(" ", underlink("comments", "threads?id="+subject))
		}
		r.w(" ", underlink("rss", "follow?subject="+subject), "<p></p>")
		r.trophies(r.profile(subject).Karma)
	})
}

//go:embed trophies.css
var trophyStyle string

// trophies shows the badges for an amount of karma in a trophy case, and the
// next one to win in grey.
func (r *request) trophies(karma int) {
	r.w("<style>", trophyStyle, `</style><div class="trophies"><h2>Trophy Case</h2><ul>`)
	for _, b := range badges {
		if karma < b.karma {
			r.w(fmt.Sprintf(`<li class="next"><img title="Next trophy: %d karma" alt="%s (not won yet)" src="/%s.png"><span>Next: %d karma</span></li>`, b.karma, b.name, b.name, b.karma))
			break
		}
		r.w(fmt.Sprintf(`<li><img title="Karma above %d" alt="%s" src="/%s.png"><span>%d karma</span></li>`, b.karma, b.name, b.name, b.karma))
	}
	r.w("</ul></div>")
}

func (r *request) userFields(subject string) []field {
	p := r.profile(subject)
	admin, editor, own := r.admin(r.user), r.editor(r.user), r.user == subject
	private := admin || own
	named := admin || own && r.member(r.user)
	colored := own && p.Karma > topColorKarma

	saved := ""
	if private {
		if n := len(r.votesOf(subject)); n > 500 {
			saved = underlink("many", "saved?id="+subject)
		} else if n := len(r.votedStories(subject)); n > 0 {
			saved = underlink(itoa(n), "saved?id="+subject)
		}
	}
	avg := ""
	if p.Avg != nil {
		avg = strconv.FormatFloat(*p.Avg, 'f', 2, 64)
	}
	when := func(t int64) string {
		if t == 0 {
			return ""
		}
		return strconv.FormatInt(t, 10)
	}
	confirm := ""
	if own {
		confirm = `<input type=password name="pw" size=20> (only to change your email)`
	}
	return []field{
		{kind: htmlField, name: "user", value: subject, view: true},
		{kind: textField, name: "name", value: p.Name, view: named, edit: named},
		{kind: htmlField, name: "created", value: ago(r.userAge(subject)), view: true},
		{kind: htmlField, name: "password", value: underlink("reset password", "resetpw"), view: own},
		{kind: htmlField, name: "data", value: underlink("download personal data", "personal-data"), view: own},
		{kind: htmlField, name: "saved", value: saved, view: private},
		{kind: intField, name: "auth", value: itoa(p.Auth), view: editor, edit: admin},
		{kind: yesNoField, name: "member", value: yesNo(p.Member), view: admin, edit: admin},
		{kind: posField, name: "karma", value: itoa(p.Karma), view: true, edit: admin},
		{kind: numField, name: "avg", value: avg, view: admin},
		{kind: yesNoField, name: "ignore", value: yesNo(p.Ignore), view: editor, edit: editor},
		{kind: numField, name: "weight", value: strconv.FormatFloat(p.Weight, 'g', -1, 64), view: admin, edit: admin},
		{kind: mdPlain, name: "about", value: p.About, view: true, edit: private},
		{kind: textField, name: "email", value: r.emailOf(subject), view: private, edit: private},
		{kind: htmlField, name: "current password", value: confirm, view: own},
		{kind: yesNoField, name: "showdead", value: yesNo(p.ShowDead), view: private, edit: private},
		{kind: yesNoField, name: "noprocrast", value: yesNo(p.NoProcrast), view: private, edit: private},
		{kind: htmlField, name: "firstview", value: when(p.FirstView), view: admin},
		{kind: htmlField, name: "lastview", value: when(p.LastView), view: admin},
		{kind: posField, name: "maxvisit", value: itoa(p.MaxVisit), view: private, edit: private},
		{kind: posField, name: "minaway", value: itoa(p.MinAway), view: private, edit: private},
		{kind: symsField, name: "keys", value: strings.Join(p.Keys, " "), view: admin, edit: admin},
		{kind: colorField, name: "topcolor", value: topColor(p.TopColor), view: colored, edit: colored},
		{kind: choiceField, name: "theme", value: cmp.Or(p.Theme, themes[0]), choices: themes, view: private, edit: private},
		{kind: intField, name: "font-size", value: itoa(p.FontSize), view: private, edit: private},
		{kind: textField, name: "search-pref", value: p.SearchPref, view: private, edit: private},
		{kind: intField, name: "delay", value: itoa(p.Delay), view: private, edit: private},
	}
}

func userPost(r *request) {
	subject := r.arg("id")
	p := r.profiles[subject]
	if p == nil {
		userOp(r)
		return
	}
	if !r.checkAuth() {
		return
	}
	msg := ""
	if tooLong(r.arg("about")) {
		msg = msgLongText + " Your change to it was not saved."
	}
	changed := false
	r.readFields(r.userFields(subject), func(name, v string) {
		changed = true
		n, _ := strconv.Atoi(v)
		yes := v == "yes"
		switch name {
		case "name":
			p.Name = v
		case "auth":
			p.Auth = n
		case "member":
			p.Member = yes
		case "karma":
			p.Karma = n
		case "ignore":
			if yes && !p.Ignore {
				r.logIgnore(r.user, subject, "profile")
			}
			p.Ignore = yes
		case "weight":
			p.Weight, _ = strconv.ParseFloat(v, 64)
		case "about":
			p.About = v
		case "email":
			if m := r.changeEmail(subject, strings.TrimSpace(v)); m != "" {
				msg = m + " Your email was not changed."
			}
		case "showdead":
			p.ShowDead = yes
		case "noprocrast":
			p.NoProcrast = yes
		case "maxvisit":
			p.MaxVisit = n
		case "minaway":
			p.MinAway = n
		case "keys":
			l, _ := sexp.ReadAll(v)
			p.Keys = store.Strings(l)
		case "topcolor":
			p.TopColor = v
		case "theme":
			p.Theme = v
		case "font-size":
			p.FontSize = n
		case "search-pref":
			p.SearchPref = v
		case "delay":
			p.Delay = n
		}
	})
	if changed {
		r.store.SaveProfile(p)
	}
	r.userPage(subject, msg)
}

// changeEmail changes where a user's password reset links go. Users have to
// give their password for it, since otherwise a stolen session would be enough
// to take over an account. It returns what is wrong, or "".
func (r *request) changeEmail(subject, email string) string {
	if email == r.emailOf(subject) {
		return ""
	}
	if !goodEmail(email) {
		return "That is not a valid email address."
	}
	if subject == r.user {
		if msg := r.tryPassword(subject, r.arg("pw"), "Please enter your current password."); msg != "" {
			return msg
		}
	}
	r.setEmail(subject, email)
	return ""
}

func submittedOp(r *request) {
	u := r.arg("id")
	if !r.userExists(u) {
		r.notFound("No such user.")
		return
	}
	title, here := u+"'s submissions", "submitted?id="+u
	r.layout(title, title, pageAddress(here, r.pageNumber()), func() {
		if r.ignored(u) && r.user != u && !r.seesDead(r.user) {
			return
		}
		l := keep(r.submissions(u), func(i *store.Item) bool { return i.IsStory() && r.canSee(r.user, i) })
		if len(l) > 0 {
			r.list(l, here, true)
		}
	})
}

func threadsOp(r *request) {
	u := r.arg("id")
	if !r.userExists(u) {
		r.notFound("No such user.")
		return
	}
	title, here := u+"'s comments", "threads?id="+u
	label := title
	if u == r.user {
		label = "threads"
	}
	// Comments below another one of the same user are part of its thread.
	below := func(i *store.Item) bool {
		for p := r.items[i.Parent]; p != nil; p = r.items[p.Parent] {
			if p.Type == store.Comment && p.By == u && !p.Deleted {
				return true
			}
		}
		return false
	}
	whence := pageAddress(here, r.pageNumber())
	r.layout(label, title, whence, func() {
		l := keep(r.commentsBy(u, maxListed), func(i *store.Item) bool { return r.canSee(r.user, i) && !below(i) })
		if len(l) == 0 {
			return
		}
		r.w(`<ul class="threads-list">`)
		for _, i := range r.part(l, threadsPerPage) {
			r.tree(i, whence, 0, true)
		}
		r.w(r.more(here, "", threadsPerPage, len(l)), "</ul>")
	})
}

// votedStories returns the visible stories a user voted for, newest first.
func (r *request) votedStories(u string) []*store.Item {
	votes := r.votesOf(u)
	return keep(r.stories, func(i *store.Item) bool {
		_, ok := votes[i.ID]
		return ok && i.Type == store.Story && r.canSee(r.user, i)
	})
}

func savedOp(r *request) {
	u := r.arg("id")
	switch {
	case !r.userExists(u):
		r.notFound("No such user.")
	case u != r.user && !r.admin(r.user):
		r.w("Can't display that.")
	default:
		r.listPage(r.votedStories(u), "saved", "Saved Links", "saved?id="+u, true)
	}
}

func leadersOp(r *request) {
	l := r.users(func(u string, p *store.Profile) bool { return p.Karma > 1 && !r.admin(u) })
	slices.SortStableFunc(l, func(a, b string) int { return r.profile(b).Karma - r.profile(a).Karma })
	r.layout("leaders", "Leaders", "leaders", func() {
		r.w(spacedTable)
		for n, u := range firstN(l, leaderCount) {
			p := r.profile(u)
			r.w("<tr>", right(itoa(n+1)+"."), "<td>", r.userLink(u), "</td>", right(itoa(p.Karma)))
			if r.admin(r.user) {
				avg := ""
				if p.Avg != nil {
					avg = strconv.FormatFloat(*p.Avg, 'f', 2, 64)
				}
				r.w(right(avg))
			}
			r.w("</tr>")
			if n == 9 {
				r.w(spaceRow(30))
			}
		}
		r.w("</table>")
	})
}

func welcomeOp(r *request) {
	if r.user == "" {
		r.message("Welcome to " + siteName + "!")
	} else {
		r.message("Welcome to " + siteName + ", " + r.user + "!")
	}
}

// personalDataOp exports what the site stores about a user, as the GDPR
// requires. It must not include others, such as who voted on or flagged a
// story, or tell users that moderators acted on them.
func personalDataOp(r *request) {
	votes := map[int][]any{}
	for id, v := range r.votesOf(r.user) {
		votes[id] = []any{v.Time, v.IP, v.User, v.Dir, v.Score}
	}
	mine := func(l []*store.Item) []any {
		out := []any{}
		for _, i := range l {
			if r.author(r.user, i) {
				out = append(out, jsonRecord(i.Sexp(), "id", "type", "by", "ip", "time", "url", "archiveurl", "title", "text",
					"score", "deleted", "parent", "kids", "tags", "year"))
			}
		}
		return out
	}
	b, err := json.Marshal(map[string]any{
		"profile": jsonRecord(r.profile(r.user).Sexp(), "id", "name", "created", "submitted", "votes", "karma", "email", "about",
			"showdead", "noprocrast", "firstview", "lastview", "maxvisit", "minaway", "font-size", "theme", "topcolor", "search-pref", "delay"),
		"account_email": r.emails[r.user], "votes": votes, "comments": mine(r.comments), "stories": mine(r.stories),
	})
	if err != nil {
		panic(err)
	}
	r.ctype = "application/json"
	r.out.Write(b)
}

// jsonRecord returns the named fields of a record. New fields aren't exported
// until they are added to the list.
func jsonRecord(l sexp.List, names ...string) map[string]any {
	out := map[string]any{}
	for _, f := range l {
		if p := asList(f); len(p) == 2 {
			if name := store.Strings(p[:1])[0]; slices.Contains(names, name) {
				out[name] = p[1]
			}
		}
	}
	return out
}
