package site

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jgrahamc/twostopbits-go/internal/markup"
	"github.com/jgrahamc/twostopbits-go/internal/sexp"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

func itemOp(r *request) {
	i := r.item(r.arg("id"))
	if i == nil {
		r.badItem()
		r.notFound("No such item.")
		return
	}
	if i.Deleted {
		r.badItem()
	}
	title, here := "", itemURL(i)
	if r.canSee(r.user, i) {
		if title = i.Title; title == "" {
			title = markup.Ellipsize(markup.StripTags(i.Text), 80)
		}
	}
	r.layout("", title, here, func() {
		r.w(`<div class="item">`)
		r.item1(i, here, false, false)
		r.itemText(i)
		if i.Type == store.Poll {
			r.w("<table border=0>")
			for _, id := range i.Parts {
				if o := r.items[id]; o != nil && r.canSee(r.user, o) {
					r.pollOption(o, here)
					r.w(spaceRow(7))
				}
			}
			r.w("</table>")
		}
		if r.canSee(r.user, i) && r.commentsOpen(i) {
			r.commentForm(i, here, "")
		}
		r.w("</div>")
		if canComment(i) {
			r.subtrees(i, here, 0)
		}
	})
}

// itemText shows the text of a story that has no URL.
func (r *request) itemText(i *store.Item) {
	if r.canSee(r.user, i) && i.IsStory() && blank(i.URL) && !blank(i.Text) {
		r.w(`<div class="itemtext">`, i.Text, "\n</div>")
	}
}

func voteOp(r *request) {
	i, dir, by := r.item(r.arg("for")), r.arg("dir"), r.arg("by")
	switch {
	case i == nil:
		r.notFound("No such item.")
	case dir != "up" && dir != "down":
		r.w("Can't make that vote.")
	case r.user == "":
		r.loginPage("You have to be logged in to vote.",
			url.Values{"goto": {r.whence()}, "for": {itoa(i.ID)}, "dir": {dir}})
	case by != r.user || !r.authentic():
		r.w("User mismatch.")
	case !r.canVote(r.user, i, dir):
		r.w("Can't make that vote.")
	default:
		r.vote(r.user, r.ip, i, dir)
		r.event(r.ip, r.user, "vote", i.ID, dir)
		// With JavaScript this page isn't seen.
		r.w(`<head><meta http-equiv="refresh" content="1;`, markup.EscapeAttr(r.whence()), `"></head>Thank you for voting.`)
	}
}

// Submitting stories

//go:embed submit.html
var submitScript string

func submitOp(r *request) { r.submitPage(storyForm{}, "") }

func (r *request) submitPage(f storyForm, msg string) {
	if r.user == "" {
		back := address("submit")
		if f.urlOnly {
			back = address("submitlink", "u", f.url, "t", f.title)
		}
		r.loginPage("You have to be logged in to submit.", goTo(back))
		return
	}
	r.layout("Submit", siteName+bar+"Submit", "submit", func() {
		if msg != "" {
			r.w(msg, "\n<br><br>")
		}
		r.w(`<form method=post action="submit">`, r.authField(), "<table border=0>",
			row("title", textInput("t", f.title, 50)),
			row("year (optional)", textInput("y", f.year, 4)),
			row("url", textInput("u", f.url, 50)))
		if !f.urlOnly {
			r.w(row("", "<b>or</b>"), row("text", textarea("x", 4, 50, markup.EscapeTags(f.text))))
		}
		r.w(row("tags", `<input name="tg" id="tag-input" value="`+markup.EscapeAttr(f.tags)+`" size="30" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false"> <div id="tag-suggestions" class="tag-suggestions"></div>`),
			row("", submitButton("submit")), spaceRow(20),
			row("", "Leave URL blank to submit a question for discussion. If there is no URL, the text (if any) will appear at the top of the comments page. If there is a URL, the text will be ignored."),
			spaceRow(20),
			row("", fmt.Sprintf("Tags can contain a-z0-9. Tags must be space-separated. Maximum of %d tags. Currently known tags with more than %d stories are shown below. Feel free to add new ones. Prefer short tags over long ones (e.g. c64 better than commodore64).", tagsLimit, suggestedTagUses)),
			spaceRow(20))

		all, popular := []string{}, []string{}
		counts := r.tagCounts()
		for t, n := range counts {
			all = append(all, t)
			if n > suggestedTagUses {
				popular = append(popular, `<td class="hovertag">`+t+"</td>")
			}
		}
		slices.Sort(all)
		slices.Sort(popular)
		r.w(`<tr><td>popular tags (click to add to story)</td><td><div name="known"><table border=0>`)
		for tags := range slices.Chunk(popular, 10) {
			r.w("<tr>", strings.Join(tags, " "), "</tr>")
		}
		r.w("</table></div></td></tr></table></form>")
		list, _ := json.Marshal(all)
		r.w(strings.Replace(submitScript, "TAGS", string(list), 1))
	})
}

func submitPost(r *request) {
	f := storyForm{
		url: strings.TrimSpace(markup.CleanURL(r.arg("u"))), title: markup.StripTags(r.arg("t")), year: markup.StripTags(r.arg("y")),
		tags: markup.StripTags(r.arg("tg")), text: r.arg("x"), urlOnly: !r.args.Has("x"),
	}
	if r.user == "" {
		r.submitPage(f, "")
		return
	}
	if !r.authentic() {
		r.submitPage(f, msgConfirm)
		return
	}
	if i := r.liveStory(f.url); i != nil {
		r.vote(r.user, r.ip, i, "up")
		r.redirect(itemURL(i))
		return
	}
	if msg := checkStory(f); msg != "" {
		r.submitPage(f, msg)
		return
	}
	if r.spam(f.url) {
		r.message(msgSpam)
		return
	}
	if r.tooFast(r.user, r.ip, store.Story) {
		r.message(msgTooFast)
		return
	}
	r.createStory(r.user, r.ip, f)
	r.redirect("newest")
}

// Comments

func (r *request) commentForm(parent *store.Item, whence, text string) {
	button := "add comment"
	if parent.Type == store.Comment {
		button = "reply"
	}
	r.w(`<form method=post action="comment">`, hidden("parent", itoa(parent.ID)), hidden("whence", whence), r.authField(),
		textarea("text", 6, 60, markup.EscapeTags(text)), "<br><br>", submitButton(button), "</form>")
}

func (r *request) addCommentPage(parent *store.Item, whence, text, msg string) {
	r.layout("Add Comment", "Add Comment", address("reply", "id", itoa(parent.ID), "whence", whence), func() {
		if msg != "" {
			r.w(msg, "\n<br><br>")
		}
		r.w("<table border=0><tr><td></td><td>")
		r.item1(parent, address("reply", "id", itoa(parent.ID), "whence", whence), false, false)
		r.itemText(parent)
		r.w("</td></tr>", spaceRow(10), "<tr><td></td><td>")
		r.commentForm(parent, whence, text)
		r.w("</td></tr></table>")
	})
}

// commentLogin asks the user to log in and then continues their comment.
func (r *request) commentLogin(parent *store.Item, whence, text string) {
	r.loginPage("You have to be logged in to comment.",
		url.Values{"goto": {whence}, "parent": {itoa(parent.ID)}, "text": {text}})
}

func (r *request) commentParent(id string) *store.Item {
	i := r.item(id)
	if i == nil || !r.commentsOpen(i) {
		r.notFound("No such item.")
		return nil
	}
	return i
}

func replyOp(r *request) {
	if i := r.commentParent(r.arg("id")); i == nil {
		return
	} else if r.user == "" {
		r.commentLogin(i, r.whence(), "")
	} else {
		r.addCommentPage(i, r.whence(), "", "")
	}
}

func commentPost(r *request) {
	parent, text, whence := r.commentParent(r.arg("parent")), r.arg("text"), r.whence()
	switch {
	case parent == nil:
	case r.user == "":
		r.commentLogin(parent, whence, text)
	case !r.authentic():
		r.addCommentPage(parent, whence, text, msgConfirm)
	case blank(text):
		r.addCommentPage(parent, whence, text, msgRetry)
	case tooLong(text):
		r.addCommentPage(parent, whence, text, msgLongText)
	case r.tooFast(r.user, r.ip, store.Comment):
		r.message(msgTooFast)
	default:
		r.createComment(r.user, r.ip, parent, text)
		r.redirect(whence)
	}
}

// Editing

func (r *request) itemFields(i *store.Item) []field {
	a, e, x := r.admin(r.user), r.editor(r.user), r.canEdit(r.user, i)
	title := field{kind: titleField, name: "title", value: i.Title, view: true, edit: x}
	link := field{kind: urlField, name: "url", value: i.URL, view: true, edit: x}
	text := field{kind: mdPlain, name: "text", value: i.Text, view: true, edit: x}
	var l []field
	switch i.Type {
	case store.Story:
		link.edit = e
		l = []field{title, link, text,
			{kind: textField, name: "year", value: i.Year, view: true, edit: x},
			{kind: textField, name: "tags", value: i.Tags, view: true, edit: x}}
	case store.Comment:
		text.kind = mdField
		l = []field{text}
	case store.Poll:
		l = []field{title, text}
	case store.PollOpt:
		title.kind = textField
		l = []field{title, link, text}
	}
	return append(l,
		field{kind: intField, name: "votes", value: itoa(len(i.Votes)), view: a},
		field{kind: intField, name: "score", value: itoa(i.Score), view: true, edit: a},
		field{kind: intField, name: "sockvotes", value: itoa(i.SockVotes), view: a, edit: a},
		field{kind: yesNoField, name: "dead", value: yesNo(i.Dead), view: e, edit: e},
		field{kind: yesNoField, name: "deleted", value: yesNo(i.Deleted), view: a, edit: a},
		field{kind: symsField, name: "flags", value: strings.Join(i.Flags, " "), view: a},
		field{kind: symsField, name: "keys", value: strings.Join(i.Keys, " "), view: a, edit: a},
		field{kind: textField, name: "ip", value: markup.EscapeTags(i.IP), view: e},
	)
}

// editable returns the item to edit, or nil if the user can't see it.
func (r *request) editable() *store.Item {
	i := r.item(r.arg("id"))
	if i == nil || !r.canSee(r.user, i) {
		r.notFound("No such item.")
		return nil
	}
	return i
}

func editOp(r *request) {
	if i := r.editable(); i != nil {
		r.editPage(i, "")
	}
}

func (r *request) editPage(i *store.Item, msg string) {
	here := "edit?id=" + itoa(i.ID)
	r.layout("", "Edit", here, func() {
		r.w("<table border=0>")
		r.item1(i, here, false, false)
		r.itemText(i)
		r.w("</table><br><br>", msg)
		r.fieldForm("edit", r.itemFields(i), hidden("id", itoa(i.ID)))
	})
}

func editPost(r *request) {
	i := r.editable()
	if i == nil || !r.checkAuth() {
		return
	}
	msg := ""
	if tooLong(r.arg("text")) {
		msg = msgLongText + " Your change to it was not saved."
	}
	changed := false
	r.readFields(r.itemFields(i), func(name, v string) {
		changed = true
		switch name {
		case "title":
			if utf8.RuneCountInString(v) <= titleLimit {
				i.Title = v
			}
		case "url":
			i.URL = v
		case "text":
			i.Text = v
		case "year":
			if validYear(v) {
				i.Year = strings.TrimSpace(v)
			}
		case "tags":
			if tags := parseTags(v); checkTags(tags) == "" {
				i.Tags = strings.Join(tags, " ")
			}
		case "score":
			i.Score, _ = strconv.Atoi(v)
		case "sockvotes":
			i.SockVotes, _ = strconv.Atoi(v)
		case "dead":
			if i.HasKey("nokill") && !r.admin(r.user) {
				return
			}
			if v == "yes" && !i.Dead {
				r.event(r.ip, r.user, "kill", i.ID)
			}
			i.Dead = v == "yes"
		case "deleted":
			i.Deleted = v == "yes"
		case "keys":
			l, _ := sexp.ReadAll(v)
			i.Keys = store.Strings(l)
		}
	})
	if changed {
		if r.admin(r.user) {
			i.AddKey("locked") // its author can no longer change it
		}
		if i.Type == store.Story && i.URL != "" && i.Live() {
			r.byURL[i.URL] = i
		}
		r.store.SaveItem(i)
		r.rerank()
	}
	r.editPage(i, msg)
}

func deleteOp(r *request) {
	i := r.item(r.arg("id"))
	if i == nil || !r.canDelete(r.user, i) {
		r.w("You can't delete that.")
		return
	}
	be := "be"
	if i.Deleted {
		be = "stay"
	}
	r.layout("Confirm", "Confirm", r.whence(), func() {
		r.w("<table border=0>")
		r.item1(i, r.whence(), false, false)
		r.w(spaceRow(20), `<tr><td></td><td><form method=post action="delete">`, hidden("id", itoa(i.ID)), hidden("whence", r.whence()), r.authField(),
			"Do you want this to ", be, ` deleted?<br><br><input type=submit name="b" value="Yes"> <input type=submit name="b" value="No"></form></td></tr></table>`)
	})
}

func deletePost(r *request) {
	if !r.checkAuth() {
		return
	}
	if i := r.item(r.arg("id")); i != nil && r.canDelete(r.user, i) {
		i.Deleted = r.arg("b") == "Yes"
		r.store.SaveItem(i)
	}
	r.redirect(r.whence())
}

// Flagging and what admins can do to an item

func flagOp(r *request) {
	if !r.checkAuth() {
		return
	}
	if i := r.item(r.arg("id")); i != nil && r.canFlag(r.user, i) {
		r.flag(r.user, i)
	}
	r.redirect(r.whence())
}

func itemAction(f func(s *Site, user string, i *store.Item)) func(*request) {
	return func(r *request) {
		if !r.checkAuth() {
			return
		}
		if i := r.item(r.arg("id")); i != nil {
			f(r.Site, r.user, i)
		}
		r.redirect(r.whence())
	}
}

func toggleKey(key string) func(*Site, string, *store.Item) {
	return func(s *Site, _ string, i *store.Item) {
		i.Keys = store.Toggle(i.Keys, key)
		s.store.SaveItem(i)
	}
}

// Poll choices

func (r *request) ownPoll() *store.Item {
	if i := r.item(r.arg("id")); i != nil && i.Type == store.Poll && (r.admin(r.user) || r.author(r.user, i)) {
		return i
	}
	r.notFound("No such poll.")
	return nil
}

func addOptOp(r *request) {
	if p := r.ownPoll(); p != nil {
		r.layout("Add Poll Choice", "Add Poll Choice", itemURL(p), func() {
			r.w(`<form method=post action="addopt">`, hidden("id", itoa(p.ID)), r.authField(), "<table border=0>",
				row("text", textarea("x", 4, 50, "")), row("", submitButton("submit")), "</table></form>")
		})
	}
}

func addOptPost(r *request) {
	if p := r.ownPoll(); p != nil && r.checkAuth() {
		r.addPollOption(r.user, r.ip, p, markup.Ellipsize(markup.StripTags(r.arg("x")), lineLimit))
		r.redirect(itemURL(p))
	}
}
