package site

import (
	"slices"

	"github.com/jgrahamc/twostopbits-go/internal/sexp"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

// kill hides an item from everyone except its author and people who ask to
// see dead items.
func (s *Site) kill(i *store.Item, why string) {
	if !i.Dead {
		s.event("", "", "kill", i.ID, why)
		i.Dead = true
		s.store.SaveItem(i)
	}
}

// ignore bans a user: what they post from now on starts out dead. by is
// empty when this happens automatically.
func (s *Site) ignore(by, user, why string) {
	s.updateProfile(user, func(p *store.Profile) { p.Ignore = true })
	s.logIgnore(by, user, why)
}

func (s *Site) logIgnore(by, user, why string) {
	var admin any
	if by != "" {
		admin = by
	}
	s.ignoreLog = append(sexp.List{sexp.List{user, admin, sexp.Sym(why)}}, s.ignoreLog...)
	s.store.SaveList("ignore-log", s.ignoreLog)
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Site) banIP(by, ip string, ban bool) {
	if ban {
		s.bannedIPs[ip] = sexp.List{nilIfEmpty(by), s.now(), nil}
	} else {
		delete(s.bannedIPs, ip)
	}
	s.saveBans("banned-ips", s.bannedIPs)
}

// banSite sets what happens to submissions from a site: "kill" makes them
// start out dead, "ignore" also bans the submitter, and "" lifts the ban.
func (s *Site) banSite(by, site, kind string) {
	if kind != "" {
		s.bannedSites[site] = sexp.List{sexp.Sym(kind), nilIfEmpty(by), s.now(), nil}
	} else {
		delete(s.bannedSites, site)
	}
	s.saveBans("banned-sites", s.bannedSites)
}

func banKind(ban sexp.List) string {
	if len(ban) == 0 {
		return ""
	}
	return store.Strings(ban[:1])[0]
}

// maybeBanIP bans an address when several banned users have posted more than
// a few dead stories from it.
func (s *Site) maybeBanIP(i *store.Item) {
	if !i.Dead || !s.ignored(i.By) {
		return
	}
	bad := keep(s.stories, func(x *store.Item) bool { return x.Dead && x.Type == store.Story && oldIP(x.IP) == oldIP(i.IP) })
	if len(bad) > deadStoriesForBan &&
		slices.ContainsFunc(bad, func(x *store.Item) bool { return s.ignored(x.By) && x.By != i.By }) {
		s.banIP("", oldIP(i.IP), true)
	}
}

func (s *Site) flag(user string, i *store.Item) {
	i.Flags = store.Toggle(i.Flags, user)
	if !i.HasKey("nokill") && len(i.Flags) > flagsToKill && i.RealScore() < 10 {
		s.kill(i, "flags")
	}
	s.store.SaveItem(i)
}

// toggleKill kills or restores an item. A restored item can't be killed by
// flags again.
func (s *Site) toggleKill(user string, i *store.Item) {
	i.Dead = !i.Dead
	if i.Dead {
		i.RemoveKey("nokill")
		s.event("", user, "kill", i.ID)
	} else {
		i.AddKey("nokill")
	}
	s.store.SaveItem(i)
}

// toggleBlast kills an item and bans its author, or undoes both. With nuke it
// also bans the site.
func (s *Site) toggleBlast(user string, i *store.Item, nuke bool) {
	site := ""
	if nuke {
		site = siteOf(i)
	}
	if s.ignored(i.By) {
		i.Dead = false
		s.updateProfile(i.By, func(p *store.Profile) { p.Ignore = false })
		if site != "" {
			s.banSite(user, site, "")
		}
	} else {
		i.Dead = true
		why := "blast"
		if nuke {
			why = "nuke"
		}
		s.event("", user, why, i.ID)
		s.ignore(user, i.By, why)
		if site != "" {
			s.banSite(user, site, "ignore")
		}
	}
	s.store.SaveItem(i)
}

func (s *Site) saveSet(name string, m map[string]bool) {
	var l sexp.List
	for k := range m {
		l = append(l, sexp.List{k, sexp.Sym("t")})
	}
	s.store.SaveList(name, l)
}

func (s *Site) saveScrubRules() {
	var l sexp.List
	for _, r := range s.scrubRules {
		l = append(l, sexp.List{r[0], r[1]})
	}
	s.store.SaveList("scrubrules", l)
}
