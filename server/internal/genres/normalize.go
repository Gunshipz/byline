package genres

import (
	"regexp"
	"strings"
)

// leadingNumberRe drops a leading numbering marker: "1.", "2)", a
// multi-level number such as "3.2", or a
// single letter or a roman numeral up to xxxix ("a.", "iv.") followed by
// a space, so a heading word like "Civil." or "E.g." keeps its letters.
// A bare tens run with no ones digit ("xx.", "xxx.") has no suffix for
// the roman branch's mandatory ix/iv/v?i{1,3} group to match, so it's a
// separate alternative here (review finding); "x." (ten) alone still
// works only via the single-letter branch, unchanged.
var leadingNumberRe = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+)+\.?\s+|[0-9]+[.)]\s*|(?:[a-z]|x{0,3}(?:ix|iv|v?i{1,3})|x{2,3})[.)]\s+)`)

// punctRe matches any punctuation other than "/", which the heading
// normalizer keeps (so "Problem/Opportunity" stays one token).
var punctRe = regexp.MustCompile(`[^\p{L}\p{N}\s/]`)

var spaceRunRe = regexp.MustCompile(`\s+`)

// slashSpaceRe drops the spaces around a "/", so "Problem / Opportunity"
// and "problem/opportunity" normalize the same.
var slashSpaceRe = regexp.MustCompile(`\s*/\s*`)

// NormalizeHeading lowercases s, drops a leading numbering marker such as
// "1.", "2)", "a." or "iv.", turns punctuation other than "/" into a
// space, collapses runs of whitespace to one space, and drops the spaces
// around a "/". draftcheck's
// document structure check uses this same function to match a heading
// against a genre's section and appendix aliases.
func NormalizeHeading(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = leadingNumberRe.ReplaceAllString(s, "")
	s = punctRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(spaceRunRe.ReplaceAllString(s, " "))
	return slashSpaceRe.ReplaceAllString(s, "/")
}

// MatchesAlias reports whether heading matches alias: once both are run
// through NormalizeHeading, they're equal, or heading starts with alias
// followed by a space. An empty alias never matches.
func MatchesAlias(heading, alias string) bool {
	a := NormalizeHeading(alias)
	if a == "" {
		return false
	}
	h := NormalizeHeading(heading)
	return h == a || strings.HasPrefix(h, a+" ")
}

// Lookup finds a genre by its id or one of its aliases, matched with
// MatchesAlias. It reports ok=false on a nil set, an empty name, or no
// match.
func (s *Set) Lookup(name string) (*Genre, bool) {
	if s == nil || name == "" {
		return nil, false
	}
	for i := range s.Genres {
		g := &s.Genres[i]
		if MatchesAlias(name, g.ID) {
			return g, true
		}
		for _, a := range g.Aliases {
			if MatchesAlias(name, a) {
				return g, true
			}
		}
	}
	return nil, false
}
