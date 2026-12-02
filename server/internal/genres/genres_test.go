package genres

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"byline/internal/rules"
)

func TestLoad_ValidFixture(t *testing.T) {
	set, err := Load(os.DirFS("testdata/valid"))
	if err != nil {
		t.Fatal(err)
	}
	if set.Format != 1 || set.WordsPerPage != 650 || len(set.Genres) != 2 {
		t.Fatalf("%+v", set)
	}
	if !strings.Contains(strings.Join(set.AcronymAllow, ","), "ABC") {
		t.Fatal(set.AcronymAllow)
	}
}

func TestDefault_NoEmbeddedFile_EmptySetNoError(t *testing.T) {
	// The embedded copy under server/embed/rules/ isn't synced with
	// rules/genres.json until the lead runs embed.sh (and the other
	// copy of Byline never ships one), so Default() sees no file here
	// today and must not error.
	set, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if set == nil {
		t.Fatal("Default() returned a nil set with no error")
	}
	if len(set.Genres) != 0 {
		t.Skip("rules/genres.json has been embedded since this test was written")
	}
}

// Review finding (release 1.1.0): once this copy's embedded FS
// actually ships genres.json, TestDefault_NoEmbeddedFile_EmptySetNoError
// always takes the t.Skip branch above, so the no-file fallback itself
// stops being exercised. loadOrEmpty takes fsys as a parameter for
// exactly this reason: a fixture FS with no genres.json at all keeps the
// fallback covered regardless of what the real embedded copy ships.
func TestLoadOrEmpty_NoFile_EmptySetNoError(t *testing.T) {
	set, err := loadOrEmpty(fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	if set == nil || len(set.Genres) != 0 {
		t.Fatalf("%+v", set)
	}
}

func validSet() *Set {
	return &Set{
		Format: 1, WordsPerPage: 650,
		Genres: []Genre{
			{
				ID: "memo", Name: "memo", Aliases: []string{"memo"}, Guide: "references/genres/memo.md",
				Intent: "persuade", Sources: []string{"https://example.test"},
				Sections: []Section{
					{Name: "Purpose", Aliases: []string{"purpose"}, Required: true},
				},
			},
		},
	}
}

func TestValidate_ValidSetPasses(t *testing.T) {
	if err := Validate(validSet()); err != nil {
		t.Fatal(err)
	}
}

func TestValidate_DuplicateID(t *testing.T) {
	s := validSet()
	s.Genres = append(s.Genres, s.Genres[0])
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("want a duplicate-id error, got %v", err)
	}
}

// A genre whose aliases are another genre's would be unreachable, since
// Lookup returns the first match.
func TestValidate_AliasResolvesToAnotherGenre(t *testing.T) {
	s := validSet()
	g := s.Genres[0]
	g.ID = "copy-of-first"
	s.Genres = append(s.Genres, g)
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "resolves to") {
		t.Fatalf("want an alias-collision error, got %v", err)
	}
}

func TestValidate_UnknownFormat(t *testing.T) {
	s := validSet()
	s.Format = 2
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "format") {
		t.Fatalf("want an unsupported-format error, got %v", err)
	}
}

func TestValidate_NoGuide(t *testing.T) {
	s := validSet()
	s.Genres[0].Guide = ""
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "no guide") {
		t.Fatalf("want a no-guide error, got %v", err)
	}
}

func TestValidate_EmptyID(t *testing.T) {
	s := validSet()
	s.Genres[0].ID = ""
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "no id") {
		t.Fatalf("want a no-id error, got %v", err)
	}
}

func TestValidate_NoName(t *testing.T) {
	s := validSet()
	s.Genres[0].Name = ""
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("want a no-name error, got %v", err)
	}
}

func TestValidate_NoAlias(t *testing.T) {
	s := validSet()
	s.Genres[0].Aliases = nil
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "alias") {
		t.Fatalf("want a no-alias error, got %v", err)
	}
}

func TestValidate_NoRequiredSection(t *testing.T) {
	s := validSet()
	s.Genres[0].Sections[0].Required = false
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "required") {
		t.Fatalf("want a no-required-section error, got %v", err)
	}
}

func TestValidate_NoSource(t *testing.T) {
	s := validSet()
	s.Genres[0].Sources = nil
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "source") {
		t.Fatalf("want a no-source error, got %v", err)
	}
}

func TestValidate_BadIntent(t *testing.T) {
	s := validSet()
	s.Genres[0].Intent = "convince"
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "intent") {
		t.Fatalf("want a bad-intent error, got %v", err)
	}
}

func TestValidate_NegativeNumbers(t *testing.T) {
	for _, mutate := range []func(*Set){
		func(s *Set) { s.Genres[0].MaxBodyWords = -1 },
		func(s *Set) { s.Genres[0].SentenceCap = -1 },
		func(s *Set) { s.Genres[0].Sections[0].MaxWords = -1 },
	} {
		s := validSet()
		mutate(s)
		if err := Validate(s); err == nil || !strings.Contains(err.Error(), "negative") {
			t.Fatalf("want a negative-number error, got %v", err)
		}
	}
}

func TestValidate_SectionNoName(t *testing.T) {
	s := validSet()
	s.Genres[0].Sections[0].Name = ""
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("want a section-no-name error, got %v", err)
	}
}

func TestValidate_SectionNoAlias(t *testing.T) {
	s := validSet()
	s.Genres[0].Sections[0].Aliases = nil
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "alias") {
		t.Fatalf("want a section-no-alias error, got %v", err)
	}
}

func TestLookup_ByIDAndAlias(t *testing.T) {
	set, err := Load(os.DirFS("testdata/valid"))
	if err != nil {
		t.Fatal(err)
	}
	if g, ok := set.Lookup("memo"); !ok || g.ID != "memo" {
		t.Fatalf("lookup by id: %v %v", g, ok)
	}
	if g, ok := set.Lookup("Memorandum"); !ok || g.ID != "memo" {
		t.Fatalf("lookup by alias, case-insensitive: %v %v", g, ok)
	}
	if g, ok := set.Lookup("post-mortem"); !ok || g.ID != "postmortem" {
		t.Fatalf("lookup by hyphenated alias: %v %v", g, ok)
	}
	if _, ok := set.Lookup("agenda"); ok {
		t.Fatal("lookup of an unknown genre must fail")
	}
	if _, ok := set.Lookup(""); ok {
		t.Fatal("lookup of an empty name must fail")
	}
}

func TestLookup_NilSet(t *testing.T) {
	var s *Set
	if _, ok := s.Lookup("memo"); ok {
		t.Fatal("lookup on a nil set must fail, not panic")
	}
}

// TestVagueWords_NoOverlapWithCoreBannedStrings is the design's own test:
// a genre's vagueWords must never repeat a word core-rules.json already
// bans, so the two advisory layers never double-flag the same word. It
// skips when no genres file is embedded (the public copy, or this repo
// before the lead's embed.sh run).
func TestVagueWords_NoOverlapWithCoreBannedStrings(t *testing.T) {
	set, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Genres) == 0 {
		t.Skip("no genres embedded")
	}
	core, err := rules.LoadCore(coreFS())
	if err != nil {
		t.Fatal(err)
	}
	banned := map[string]bool{}
	for _, r := range core.Rules {
		for _, s := range r.Strings {
			banned[strings.ToLower(s)] = true
		}
	}
	for _, g := range set.Genres {
		for _, vw := range g.VagueWords {
			if banned[strings.ToLower(vw)] {
				t.Errorf("genre %q: vague word %q is also a core banned string", g.ID, vw)
			}
		}
	}
}
