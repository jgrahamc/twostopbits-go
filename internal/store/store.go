// Package store loads and saves the site's data directory.
//
// The layout and file format are those of the original Arc version, so either
// version can be started on the same directory:
//
//	admins                     user names of the administrators
//	hpw, emails, cooks         password hashes, email addresses, login cookies
//	story/<id>                 one item (story, comment, poll or poll option)
//	profile/<user>             one user's settings
//	vote/<user>                the votes a user has cast, by item id
//	page/<id>                  one static page
//	banned-ips, banned-sites, big-spamsites, lightweights,
//	comment-kill, comment-ignore, scrubrules, ignore-log    moderation data
//	archive-checked            when stories were last looked up in the Internet
//	                           Archive (not used by the Arc version)
//	logs/                      request and event logs
package store

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jgrahamc/twostopbits-go/internal/sexp"
)

// Store is a data directory. It has no locking of its own.
type Store struct{ dir string }

// Open prepares dir for use, creating it if needed.
func Open(dir string) (*Store, error) {
	for _, d := range []string{"story", "profile", "vote", "page", "logs"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	// The directory holds password hashes and login cookies.
	if err := os.Chmod(dir, 0o700); err != nil {
		log.Printf("WARNING: other users of this machine may be able to read the data: %v", err)
	}
	return &Store{dir}, nil
}

// Path returns the full path of a file in the data directory.
func (s *Store) Path(name string) string { return filepath.Join(s.dir, name) }

// read returns the first expression in a file, or nil if there is no file.
func (s *Store) read(name string) (any, error) {
	b, err := os.ReadFile(s.Path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v, err := sexp.Read(string(b))
	if err == io.EOF {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return v, nil
}

// write replaces a file atomically. Failures are logged: the change is still
// in memory, and there is nothing useful a request could do about them.
func (s *Store) write(name string, v any) {
	path := s.Path(name)
	err := func() error {
		f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+"-*.tmp")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.WriteString(sexp.Write(v))
		if err2 := f.Close(); err == nil {
			err = err2
		}
		if err == nil {
			err = os.Chmod(f.Name(), 0o600)
		}
		if err != nil {
			return err
		}
		return os.Rename(f.Name(), path)
	}()
	if err != nil {
		log.Printf("ERROR: could not save %s: %v", name, err)
	}
}

// names lists a subdirectory, deleting temporary files from a crash. Those of
// the Arc version, such as Anarchy.17886099101788609910934, are left alone: no
// id or user name contains a dot.
func (s *Store) names(dir string) ([]string, error) {
	entries, err := os.ReadDir(s.Path(dir))
	if err != nil {
		return nil, err
	}
	var out []string
	ignored, example := 0, ""
	for _, e := range entries {
		switch name := e.Name(); {
		case e.IsDir(), strings.HasPrefix(name, "."):
		case strings.HasSuffix(name, ".tmp"):
			os.Remove(filepath.Join(s.Path(dir), name))
		case strings.Contains(name, "."):
			ignored, example = ignored+1, name
		default:
			out = append(out, name)
		}
	}
	if ignored > 0 {
		log.Printf("ignoring %d temporary files in %s, such as %s", ignored, dir, example)
	}
	return out, nil
}

// LoadItems reads every item. Files that can't be read are logged and left
// alone. maxID covers those files too, so their ids are not reused.
func (s *Store) LoadItems() (items map[int]*Item, maxID int, err error) {
	names, err := s.names("story")
	if err != nil {
		return nil, 0, err
	}
	items = make(map[int]*Item, len(names))
	for _, n := range names {
		id, err := strconv.Atoi(n)
		if err != nil {
			log.Printf("ignoring story/%s: not an item id", n)
			continue
		}
		maxID = max(maxID, id)
		v, err := s.read("story/" + n)
		if err == nil && v == nil {
			err = errors.New("empty file")
		}
		if err != nil {
			log.Printf("ERROR: skipping item %d: %v", id, err)
			continue
		}
		i := parseItem(v)
		i.ID = id
		items[id] = i
	}
	return items, maxID, nil
}

// SaveItem writes an item.
func (s *Store) SaveItem(i *Item) { s.write("story/"+strconv.Itoa(i.ID), i.Sexp()) }

// LoadProfiles reads every profile.
func (s *Store) LoadProfiles(now int64) (map[string]*Profile, error) {
	names, err := s.names("profile")
	if err != nil {
		return nil, err
	}
	out := make(map[string]*Profile, len(names))
	for _, n := range names {
		v, err := s.read("profile/" + n)
		if err == nil && v == nil {
			err = errors.New("empty file")
		}
		if err != nil {
			// Starting without it would replace the file with a blank profile
			// at the user's next login.
			return nil, fmt.Errorf("profile/%s cannot be read, repair or remove it: %w", n, err)
		}
		out[n] = parseProfile(n, v, now)
	}
	return out, nil
}

// SaveProfile writes a profile.
func (s *Store) SaveProfile(p *Profile) { s.write("profile/"+p.ID, p.Sexp()) }

// LoadVotes reads the votes a user has cast. A damaged file is set aside so
// that it isn't overwritten.
func (s *Store) LoadVotes(user string) map[int]Vote {
	out := map[int]Vote{}
	v, err := s.read("vote/" + user)
	if err != nil {
		log.Printf("ERROR: votes of %s, moved to %s.damaged: %v", user, user, err)
		os.Rename(s.Path("vote/"+user), s.Path("vote/"+user+".damaged"))
	}
	for _, x := range list(v) {
		pair := list(x)
		out[int(integer(at(pair, 0)))] = parseVote(at(pair, 1))
	}
	return out
}

// SaveVotes writes the votes a user has cast.
func (s *Store) SaveVotes(user string, votes map[int]Vote) {
	var l sexp.List
	for id, v := range votes {
		l = append(l, sexp.List{id, v.sexp()})
	}
	s.write("vote/"+user, l)
}

// LoadPages reads the static pages.
func (s *Store) LoadPages() (map[int]*Page, error) {
	names, err := s.names("page")
	if err != nil {
		return nil, err
	}
	out := map[int]*Page{}
	for _, n := range names {
		id, err := strconv.Atoi(n)
		if err != nil {
			continue
		}
		v, err := s.read("page/" + n)
		if err != nil {
			return nil, err
		}
		p := &Page{ID: id}
		for _, f := range list(v) {
			switch val := str(at(list(f), 1)); str(at(list(f), 0)) {
			case "url":
				p.URL = val
			case "title":
				p.Title = val
			case "text":
				p.Text = val
			}
		}
		out[id] = p
	}
	return out, nil
}

// SavePage writes a static page.
func (s *Store) SavePage(p *Page) {
	var f fields
	f.add("id", p.ID)
	f.add("url", p.URL)
	f.add("title", p.Title)
	f.add("text", p.Text)
	s.write("page/"+strconv.Itoa(p.ID), f.l)
}

// DeletePage removes a static page.
func (s *Store) DeletePage(id int) {
	if err := os.Remove(s.Path("page/" + strconv.Itoa(id))); err != nil {
		log.Printf("ERROR: deleting page %d: %v", id, err)
	}
}

// LoadWords reads a file of bare words or strings, such as admins.
func (s *Store) LoadWords(name string) ([]string, error) {
	b, err := os.ReadFile(s.Path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l, err := sexp.ReadAll(string(b))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return strs(l), nil
}

// LoadMap reads a table from strings to strings, such as emails.
func (s *Store) LoadMap(name string) (map[string]string, error) {
	v, err := s.read(name)
	out := map[string]string{}
	for _, x := range list(v) {
		if val := at(list(x), 1); val != nil {
			out[str(at(list(x), 0))] = str(val)
		}
	}
	return out, err
}

// SaveMap writes a table. The keys of cooks are symbols, all others strings.
func (s *Store) SaveMap(name string, m map[string]string) {
	var l sexp.List
	for k, v := range m {
		var key any = k
		if name == "cooks" {
			key = sexp.Sym(k)
		}
		l = append(l, sexp.List{key, v})
	}
	s.write(name, l)
}

// LoadList reads one list, as used for the moderation data.
func (s *Store) LoadList(name string) (sexp.List, error) {
	v, err := s.read(name)
	return list(v), err
}

// SaveList writes one list.
func (s *Store) SaveList(name string, l sexp.List) { s.write(name, l) }

// Strings converts a list to strings.
func Strings(l sexp.List) []string { return strs(l) }

// FromStrings converts strings to a list.
func FromStrings(l []string) sexp.List { return strList(l) }

// Append adds a line to a file in the logs directory.
func (s *Store) Append(name, line string) {
	f, err := os.OpenFile(s.Path("logs/"+name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("ERROR: logging: %v", err)
		return
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}
