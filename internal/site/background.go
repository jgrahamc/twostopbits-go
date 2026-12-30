package site

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jgrahamc/twostopbits-go/internal/sexp"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

// Run performs the periodic work of the site until ctx is done. Jobs with a
// long interval also run soon after the start, or they would never run on a
// site that is restarted often.
func (s *Site) Run(ctx context.Context) {
	every := func(first, interval time.Duration, f func()) {
		go func() {
			for wait := first; sleep(ctx, wait); wait = interval {
				f()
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
	every(30*time.Second, 30*time.Second, locked(s.refreshRanking))
	every(45*time.Second, 45*time.Second, locked(s.updateRandomAverage))
	every(time.Hour, time.Hour, locked(s.forgetVisitors))
	every(time.Minute, 24*time.Hour, locked(s.mergeTags))
	if s.opt.Archive {
		every(5*time.Minute, time.Hour, func() { s.findArchived(ctx) })
	}
}

// sleep waits for d. It returns false if ctx is done first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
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

// Looking for copies of stories in the Internet Archive.
const (
	archiveBatch   = 25           // stories to look up each time
	archiveRetry   = 24 * 60 * 60 // seconds before a story is looked up again
	archiveErrors  = 3            // errors in a row before giving up for now
	archiveAddress = "https://archive.org/wayback/available?url="
)

// unarchived returns the stories to look up next: new ones first, and then
// those that were looked up the longest time ago.
func (s *Site) unarchived() []*store.Item {
	l := keep(s.stories, func(i *store.Item) bool {
		return i.Type == store.Story && i.Live() && i.URL != "" && i.ArchiveURL == "" &&
			s.now()-s.archiveChecked[i.ID] >= archiveRetry
	})
	slices.SortStableFunc(l, func(a, b *store.Item) int {
		return cmp.Compare(s.archiveChecked[a.ID], s.archiveChecked[b.ID])
	})
	return firstN(l, archiveBatch)
}

// findArchived looks up a batch of stories. The site is only locked between
// the requests.
func (s *Site) findArchived(ctx context.Context) {
	type story struct {
		id  int
		url string
	}
	var todo []story
	s.mu.Lock()
	for _, i := range s.unarchived() {
		todo = append(todo, story{i.ID, i.URL})
	}
	s.mu.Unlock()

	found, checked, failed := 0, 0, 0
	for _, t := range todo {
		if checked > 0 && !sleep(ctx, s.archivePause) {
			break
		}
		to, err := s.archived(ctx, t.url)
		if ctx.Err() != nil {
			break
		}
		checked++
		s.mu.Lock()
		s.archiveChecked[t.id] = s.now() // also after an error, so that it can't block the others
		i := s.items[t.id]
		if err == nil && i.URL == t.url && strings.HasPrefix(to, "http") && !strings.ContainsAny(to, `"<> `) {
			i.ArchiveURL = to
			s.store.SaveItem(i)
			found++
		}
		s.mu.Unlock()
		if err == nil {
			failed = 0
			continue
		}
		log.Printf("internet archive: %v", err)
		if failed++; failed == archiveErrors {
			break
		}
	}
	if checked == 0 {
		return
	}
	log.Printf("internet archive: found %d of %d stories", found, checked)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saveArchiveChecked()
}

func (s *Site) loadArchiveChecked() error {
	l, err := s.store.LoadList("archive-checked")
	for _, x := range l {
		if p := asList(x); len(p) == 2 {
			id, _ := p[0].(int64)
			s.archiveChecked[int(id)], _ = p[1].(int64)
		}
	}
	return err
}

// saveArchiveChecked saves when stories without a copy were last looked up.
func (s *Site) saveArchiveChecked() {
	var l sexp.List
	for _, i := range s.stories {
		if t := s.archiveChecked[i.ID]; t == 0 {
			continue
		} else if i.ArchiveURL != "" {
			delete(s.archiveChecked, i.ID)
		} else {
			l = append(l, sexp.List{i.ID, t})
		}
	}
	s.store.SaveList("archive-checked", l)
}

// archived returns the address of a copy, or "" if there is none.
func (s *Site) archived(ctx context.Context, u string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, archiveAddress+url.QueryEscape(u), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", siteName+" ("+siteURL+")")
	resp, err := s.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New(resp.Status)
	}
	var r struct {
		Snapshots struct{ Closest struct{ URL string } } `json:"archived_snapshots"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r)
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
