package site

import (
	"context"
	"encoding/json"
	"log"
	"math/rand/v2"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jgrahamc/twostopbits-go/internal/sexp"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

// Run performs the periodic work of the site until ctx is done.
func (s *Site) Run(ctx context.Context) {
	every := func(d time.Duration, f func()) {
		go func() {
			t := time.NewTicker(d)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					f()
				}
			}
		}()
	}
	locked := func(f func()) func() {
		return func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			f()
		}
	}
	every(30*time.Second, locked(s.refreshRanking))
	every(45*time.Second, locked(s.updateRandomAverage))
	every(time.Hour, locked(s.forgetVisitors))
	every(24*time.Hour, locked(s.mergeTags))
	if s.opt.Archive {
		every(24*time.Hour, func() { s.findArchived(ctx) })
	}
}

func (s *Site) refreshRanking() {
	s.rerank()
	if slices.Equal(s.savedRanking, s.ranked) {
		return
	}
	// Only the Arc version reads this file.
	var ids sexp.List
	for _, i := range firstN(s.ranked, 180) {
		ids = append(ids, i.ID)
	}
	s.store.SaveList("topstories", ids)
	s.savedRanking = s.ranked
}

func (s *Site) updateRandomAverage() {
	posters := s.users(func(_ string, p *store.Profile) bool { return len(p.Submitted) > 0 })
	if len(posters) > 0 {
		u := posters[rand.IntN(len(posters))]
		s.updateProfile(u, func(p *store.Profile) { p.Avg = s.averageScore(u) })
	}
}

// findArchived looks up copies of stories in the Internet Archive.
func (s *Site) findArchived(ctx context.Context) {
	type story struct {
		id  int
		url string
	}
	var todo []story
	s.mu.Lock()
	for _, i := range s.stories {
		if i.Type == store.Story && i.URL != "" && i.ArchiveURL == "" && len(todo) < 50 {
			todo = append(todo, story{i.ID, i.URL})
		}
	}
	s.mu.Unlock()
	for _, t := range todo {
		found, err := s.archived(t.url)
		if err != nil {
			log.Printf("internet archive: %v", err)
		} else if strings.HasPrefix(found, "http") && !strings.ContainsAny(found, `"<>`) {
			s.mu.Lock()
			s.items[t.id].ArchiveURL = found
			s.store.SaveItem(s.items[t.id])
			s.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (s *Site) archived(u string) (string, error) {
	resp, err := s.http.Get("https://archive.org/wayback/available?url=" + url.QueryEscape(u))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var r struct {
		Snapshots struct{ Closest struct{ URL string } } `json:"archived_snapshots"`
	}
	err = json.NewDecoder(resp.Body).Decode(&r)
	return r.Snapshots.Closest.URL, err
}

// tagMerges lists tags that are replaced by another one, once a day.
var tagMerges = []struct{ to, from string }{
	{"game", "games"},
	{"game", "gaming"},
	{"mathematics", "maths"},
	{"286", "80286"},
	{"386", "80386"},
	{"386", "i386"},
	{"appleii", "apple2"},
	{"appleiie", "apple2e"},
	{"msdos", "dos"},
	{"mac", "macintosh"},
	{"historical", "history"},
	{"6502", "mos6502"},
	{"floppy", "floppydisk"},
	{"micro", "microcomputer"},
	{"mini", "minicomputer"},
	{"68k", "68000"},
	{"emulation", "emulator"},
	{"spectrum", "zxspectrum"},
	{"game", "videogames"},
	{"cpu", "microprocessor"},
	{"c64", "commodore64"},
	{"cpu", "processor"},
	{"education", "educational"},
	{"assembly", "assembler"},
	{"gates", "bill"},
	{"1980s", "80s"},
	{"1990s", "90s"},
	{"1970s", "70s"},
	{"debugging", "debugger"},
	{"accessory", "accessories"},
	{"advent", "adventofcode"},
	{"algorithm", "algorithms"},
	{"altair", "altair8800"},
	{"animation", "animations"},
	{"archive", "archival"},
	{"archive", "archivist"},
	{"archive", "archiving"},
	{"bankrupt", "bankruptcy"},
	{"benchmark", "benchmarks"},
	{"gates", "billgates"},
	{"book", "books"},
	{"bug", "bugfix"},
	{"bug", "bugfixes"},
	{"bug", "bugs"},
	{"cabinet", "cabinets"},
	{"cache", "caching"},
	{"canada", "canadian"},
	{"card", "cards"},
	{"carmack", "carmackslaw"},
	{"challenge", "challenges"},
	{"china", "chinese"},
	{"chip", "chips"},
	{"classic", "classical"},
	{"collecting", "collection"},
	{"collecting", "collector"},
	{"color", "colour"},
	{"communication", "communications"},
	{"compatible", "compatibility"},
	{"compiler", "compiling"},
	{"crash", "crashes"},
	{"advertisement", "advertising"},
	{"advertisement", "advertisements"},
	{"bbc", "bbcmicro"},
}

func (s *Site) mergeTags() {
	counts := s.tagCounts()
	for _, m := range tagMerges {
		if counts[m.from] == 0 {
			continue
		}
		for _, i := range s.stories {
			old := strings.Fields(i.Tags)
			if !slices.Contains(old, m.from) {
				continue
			}
			tags := []string{m.to}
			for _, t := range old {
				if t != m.from {
					tags = append(tags, t)
				}
			}
			i.Tags = strings.Join(dedup(tags), " ")
			s.store.SaveItem(i)
		}
	}
}

// Close waits for changes in progress and stops further ones.
func (s *Site) Close() { s.mu.Lock() }
