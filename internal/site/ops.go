package site

import "github.com/jgrahamc/twostopbits-go/internal/store"

// Who may use an op.
type access int

const (
	everyone access = iota
	users
	editors
	admins
)

// op is what the site does for one path. POST requests go to post if it is
// set, everything else to get.
type op struct {
	access    access
	get, post func(*request)
}

var ops map[string]op

func init() { // not an initializer, because some handlers refer to ops
	ops = map[string]op{
		// Lists of stories and comments
		"":     {get: newsOp},
		"news": {get: newsOp},
		"newest": {get: func(r *request) {
			r.listPage(r.visible(r.user, r.stories), "new", "New Links", "newest", true)
		}},
		"best": {get: func(r *request) {
			r.listPage(best(maxListed, r.visible(r.user, r.stories), realScore), "best", "Top Links", "best", true)
		}},
		"active":       {get: activeOp},
		"noobstories":  {get: func(r *request) { r.noobsPage(r.stories) }},
		"noobcomments": {get: func(r *request) { r.noobsPage(r.comments) }},
		"newcomments": {get: func(r *request) {
			r.listPage(r.visible(r.user, firstN(r.comments, maxListed)), "comments", "New Comments", "newcomments", false)
		}},
		"bestcomments": {get: func(r *request) {
			l := best(maxListed, r.visible(r.user, r.comments), realScore)
			r.listPage(l, "best comments", "Best Comments", "bestcomments", false)
		}},
		"ask":      {get: askOp},
		"from":     {get: fromOp},
		"tag":      {get: tagOp},
		"notags":   {get: noTagsOp},
		"year":     {get: yearOp},
		"search":   {get: searchOp},
		"tags":     {get: tagsOp},
		"taggraph": {get: tagGraphOp},

		// Items
		"item":    {get: itemOp},
		"vote":    {get: voteOp},
		"submit":  {get: submitOp, post: submitPost},
		"reply":   {get: replyOp},
		"comment": {post: commentPost},
		"edit":    {get: editOp, post: editPost},
		"delete":  {access: users, get: deleteOp, post: deletePost},
		"addopt":  {access: users, get: addOptOp, post: addOptPost},
		"flag":    {access: users, get: flagOp},
		"submitlink": {get: func(r *request) {
			r.submitPage(storyForm{url: r.arg("u"), title: r.arg("t"), urlOnly: true}, "")
		}},

		// Users
		"user":          {get: userOp, post: userPost},
		"submitted":     {get: submittedOp},
		"threads":       {get: threadsOp},
		"saved":         {get: savedOp},
		"leaders":       {get: leadersOp},
		"welcome":       {get: welcomeOp},
		"personal-data": {access: users, get: personalDataOp},

		// Accounts
		"login":    {get: loginOp, post: loginPost},
		"signup":   {post: signupPost},
		"logout":   {get: logoutOp},
		"whoami":   {get: whoamiOp},
		"forgotpw": {get: forgotOp, post: forgotPost},
		"newpw":    {get: newPasswordOp, post: newPasswordPost},
		"resetpw":  {access: users, get: func(r *request) { r.resetPage("") }, post: resetPost},

		// Feeds
		"rss":    {get: rssOp},
		"follow": {get: followOp},

		// Static pages
		"page":       {get: pageOp},
		"newpage":    {access: admins, get: newPageOp, post: newPagePost},
		"editpage":   {access: admins, get: editPageOp, post: editPagePost},
		"deletepage": {access: admins, get: deletePageOp},

		// Moderation
		"kill":       {access: admins, get: itemAction((*Site).toggleKill)},
		"blast":      {access: admins, get: itemAction(func(s *Site, u string, i *store.Item) { s.toggleBlast(u, i, false) })},
		"nuke":       {access: admins, get: itemAction(func(s *Site, u string, i *store.Item) { s.toggleBlast(u, i, true) })},
		"lock":       {access: admins, get: itemAction(toggleKey("locked"))},
		"note":       {access: admins, get: itemAction(toggleKey("nokill"))},
		"flagged":    {access: editors, get: flaggedOp},
		"killed":     {access: editors, get: killedOp},
		"badsites":   {access: admins, get: badSitesOp},
		"badips":     {access: admins, get: badIPsOp},
		"badguys":    {access: admins, get: badGuysOp},
		"editors":    {access: admins, get: editorsOp},
		"newsadmin":  {access: admins, get: newsAdminOp, post: newsAdminPost},
		"killall":    {access: admins, post: killAllPost},
		"banip":      {access: admins, get: banIPOp, post: banIPOp},
		"bansite":    {access: admins, get: banSiteOp},
		"scrubrules": {access: admins, get: func(r *request) { r.scrubPage("") }, post: scrubPost},

		// Statistics
		"goodlogins": {access: admins, get: func(r *request) { r.loginsPage(r.stats.goodLogins) }},
		"badlogins":  {access: admins, get: func(r *request) { r.loginsPage(r.stats.badLogins) }},
		"optimes":    {access: admins, get: opTimesOp},
		"topips":     {access: admins, get: topIPsOp},
		"spurned":    {access: admins, get: spurnedOp},
	}
}
