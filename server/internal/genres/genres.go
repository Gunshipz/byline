// Package genres holds the data shape for Byline's document genres: the
// structured document types a person can ask Byline to write, each with
// its own required sections, length caps and style rules. It parses
// rules/genres.json, validates it, and looks a genre up by its id or one
// of its aliases. The real genre set ships in only one copy of Byline;
// the other ships none, so this package and its own tests must never
// name a real genre or the copy that ships them (see scrub_test.go) --
// fixtures use invented names instead.
package genres

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	bembed "byline/embed"
)

// Section is one section of a genre: a required or optional heading, the
// aliases a document's own heading text is matched against, and an
// optional word cap (0 means no limit).
type Section struct {
	Name      string   `json:"name"`
	Aliases   []string `json:"aliases"`
	Required  bool     `json:"required"`
	MaxWords  int      `json:"maxWords"`
	BulletsOK bool     `json:"bulletsOK"`
}

// Genre is one document genre's rules: its sections in order, its length
// and style caps, and where its guide and sources are.
type Genre struct {
	ID                     string    `json:"id"`
	Name                   string    `json:"name"`
	Aliases                []string  `json:"aliases"`
	Guide                  string    `json:"guide"`
	Intent                 string    `json:"intent"`
	MaxBodyWords           int       `json:"maxBodyWords"`
	SentenceCap            int       `json:"sentenceCap"`
	BulletsInNarrative     bool      `json:"bulletsInNarrative"`
	AppendixAliases        []string  `json:"appendixAliases"`
	VagueWords             []string  `json:"vagueWords"`
	Sources                []string  `json:"sources"`
	Sections               []Section `json:"sections"`
	RequiresRecommendation bool      `json:"requiresRecommendation"`
	// RequiresConfidentialityMarking is set only for a genre whose own
	// guide asks for the marking; every other genre skips that check.
	RequiresConfidentialityMarking bool `json:"requiresConfidentialityMarking"`
}

// Set is the whole genres.json document: every genre Byline knows, plus
// the shared page-to-words conversion, the acronyms every genre allows
// undefined, and the confidentiality markings a document is checked for.
// ConfidentialityMarkings carries no default: the actual marking text is
// company-specific wording, so it lives only in genres.json's own data,
// never hardcoded in this shared package.
type Set struct {
	Format                  int      `json:"format"`
	WordsPerPage            int      `json:"wordsPerPage"`
	AcronymAllow            []string `json:"acronymAllow"`
	ConfidentialityMarkings []string `json:"confidentialityMarkings"`
	Genres                  []Genre  `json:"genres"`
}

// Parse decodes data as a Set. It does not validate.
func Parse(data []byte) (*Set, error) {
	var s Set
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// Load reads genres.json at the root of fsys, parses it, and validates it.
func Load(fsys fs.FS) (*Set, error) {
	data, err := fs.ReadFile(fsys, "genres.json")
	if err != nil {
		return nil, err
	}
	s, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if err := Validate(s); err != nil {
		return nil, err
	}
	return s, nil
}

// coreFS is the embedded rules folder, rooted so Load (and rules.LoadCore)
// can read genres.json (and core-rules.json) from its top.
func coreFS() fs.FS {
	sub, err := fs.Sub(bembed.Files, "rules")
	if err != nil {
		panic(err) // baked into the binary at build time; cannot fail
	}
	return sub
}

// Default loads the embedded rules/genres.json. A missing file -- the
// public copy ships none, and so does this repo before the lead's
// embed.sh run -- is not an error: it returns an empty Set, so a document
// request falls back to a structured message.
func Default() (*Set, error) {
	return loadOrEmpty(coreFS())
}

// loadOrEmpty is Default()'s own fallback logic, fsys taken as a
// parameter so a test can exercise the no-file branch directly with a
// fixture FS (genres_test.go) -- the embedded FS, once this copy ships
// genres.json, can no longer reach it at all (review finding).
func loadOrEmpty(fsys fs.FS) (*Set, error) {
	if _, err := fs.Stat(fsys, "genres.json"); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &Set{}, nil
		}
		return nil, err
	}
	return Load(fsys)
}

// SupportedFormat is the genres file format this binary reads. Bump it
// when the schema changes in a way an older binary would misread.
const SupportedFormat = 1

// Validate checks s for every problem it can find, joining them all with
// errors.Join: duplicate ids, a genre missing a name, an alias, a
// required section or a source, an intent other than persuade or inform,
// a negative maxBodyWords/sentenceCap/section maxWords, or a section
// missing a name or an alias.
func Validate(s *Set) error {
	var errs []error
	if s.Format != SupportedFormat {
		errs = append(errs, fmt.Errorf("genres: unsupported format %d, want %d", s.Format, SupportedFormat))
	}
	seen := map[string]bool{}
	for _, g := range s.Genres {
		if g.ID == "" {
			errs = append(errs, fmt.Errorf("genres: a genre has no id"))
		}
		if seen[g.ID] {
			errs = append(errs, fmt.Errorf("genres: id %q appears twice", g.ID))
		}
		seen[g.ID] = true

		if g.Name == "" {
			errs = append(errs, fmt.Errorf("genre %q: no name", g.ID))
		}
		if len(g.Aliases) == 0 {
			errs = append(errs, fmt.Errorf("genre %q: no aliases", g.ID))
		}
		if g.Guide == "" {
			errs = append(errs, fmt.Errorf("genre %q: no guide", g.ID))
		}
		if len(g.Sources) == 0 {
			errs = append(errs, fmt.Errorf("genre %q: no sources", g.ID))
		}
		if g.Intent != "persuade" && g.Intent != "inform" {
			errs = append(errs, fmt.Errorf("genre %q: intent must be persuade or inform, got %q", g.ID, g.Intent))
		}
		if g.MaxBodyWords < 0 {
			errs = append(errs, fmt.Errorf("genre %q: maxBodyWords is negative", g.ID))
		}
		if g.SentenceCap < 0 {
			errs = append(errs, fmt.Errorf("genre %q: sentenceCap is negative", g.ID))
		}

		required := 0
		for _, sec := range g.Sections {
			if sec.Name == "" {
				errs = append(errs, fmt.Errorf("genre %q: a section has no name", g.ID))
			}
			if len(sec.Aliases) == 0 {
				errs = append(errs, fmt.Errorf("genre %q: section %q has no aliases", g.ID, sec.Name))
			}
			if sec.MaxWords < 0 {
				errs = append(errs, fmt.Errorf("genre %q: section %q maxWords is negative", g.ID, sec.Name))
			}
			if sec.Required {
				required++
			}
		}
		if required == 0 {
			errs = append(errs, fmt.Errorf("genre %q: no required section", g.ID))
		}
		// Lookup returns the first match, so a name that reaches another
		// genre would leave this one unreachable by that name.
		for _, n := range append([]string{g.ID}, g.Aliases...) {
			if other, ok := s.Lookup(n); ok && other.ID != g.ID {
				errs = append(errs, fmt.Errorf("genre %q: alias %q resolves to genre %q", g.ID, n, other.ID))
			}
		}
	}
	return errors.Join(errs...)
}
