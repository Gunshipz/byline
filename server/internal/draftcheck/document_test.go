package draftcheck

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"byline/internal/genres"
	"byline/internal/rules"
)

// docSectionMap builds a *rules.Object the same shape SelftestCases()
// uses: "name", question-index, "name", question-index, ...
func docSectionMap(pairs ...any) *rules.Object {
	o := &rules.Object{}
	for i := 0; i < len(pairs); i += 2 {
		n := pairs[i+1].(int)
		*o = append(*o, rules.KV{Key: pairs[i].(string), Value: json.RawMessage(fmt.Sprintf("%d", n))})
	}
	return o
}

// docGenre returns a generic, invented genre fixture (never a real genre
// name: this package's tests sync to the public copy's own tests, and the
// real genres live only in the data file, not here). tweak, when non-nil,
// adjusts it before it's wrapped in a Set.
func docGenre(tweak func(*genres.Genre)) *genres.Set {
	g := genres.Genre{
		ID: "memo", Name: "memo", Aliases: []string{"memo"},
		Intent: "persuade", Sources: []string{"https://example.test"},
		AppendixAliases: []string{"appendix"},
		Sections: []genres.Section{
			{Name: "Purpose", Aliases: []string{"purpose"}, Required: true},
			{Name: "Approach", Aliases: []string{"approach"}, Required: true},
			{Name: "Risks", Aliases: []string{"risks"}, Required: true},
			{Name: "FAQ", Aliases: []string{"faq"}, Required: false, BulletsOK: true},
		},
	}
	if tweak != nil {
		tweak(&g)
	}
	return &genres.Set{Format: 1, Genres: []genres.Genre{g}}
}

// needsMarking makes the fixture genre one whose guide asks for the marking.
func needsMarking(g *genres.Genre) { g.RequiresConfidentialityMarking = true }

func checkNamed(t *testing.T, r Result, prefix string) Check {
	t.Helper()
	for _, c := range r.Checks {
		if strings.HasPrefix(c.Name, prefix) {
			return c
		}
	}
	t.Fatalf("no check named %q among %v", prefix, checkNames(r))
	return Check{}
}

func checkNames(r Result) []string {
	var names []string
	for _, c := range r.Checks {
		names = append(names, c.Name)
	}
	return names
}

// TestCheckWith_DocumentKind_TitlePlusH2Passes is the full end-to-end pass
// case: an H1 title (the lone heading at the smallest level, and first),
// so the H2s underneath it are the top level, all three required
// sections present and in order, nothing over any limit, no bullets in
// narrative.
func TestCheckWith_DocumentKind_TitlePlusH2Passes(t *testing.T) {
	set := docGenre(nil)
	text := "# Monthly update\n\n" +
		"## Purpose\n\nThis memo asks for the budget to move ahead.\n\n" +
		"## Approach\n\nWe will ship it in two steps.\n\n" +
		"## Risks\n\nThe vendor could slip the date.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"},
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	r := checkWith(text, spec, set)
	if g := checkNamed(t, r, "genre"); !g.Pass {
		t.Fatal(g)
	}
	if o := checkNamed(t, r, "required sections in order"); !o.Pass {
		t.Fatal(o)
	}
	if b := checkNamed(t, r, "no bullets in narrative"); !b.Pass {
		t.Fatal(b)
	}
	if !r.Pass {
		t.Fatalf("want pass, got: %+v", r.Checks)
	}
}

// TestCheckWith_DocumentKind_TitleAndAppendixAtH1 is the case local
// review found: an H1 title and an H1 appendix with H2 sections between.
// The appendix mustn't stop the title from being read as a title.
func TestCheckWith_DocumentKind_TitleAndAppendixAtH1(t *testing.T) {
	set := docGenre(nil)
	text := "# Monthly update\n\n" +
		"## Purpose\n\nThis memo asks for the budget to move ahead.\n\n" +
		"## Approach\n\nWe will ship it in two steps, see Appendix A.\n\n" +
		"## Risks\n\nThe vendor could slip the date.\n\n" +
		"# Appendix A: Data\n\n- one\n- two\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"},
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	r := checkWith(text, spec, set)
	if o := checkNamed(t, r, "required sections in order"); !o.Pass {
		t.Fatal(o)
	}
	if b := checkNamed(t, r, "no bullets in narrative"); !b.Pass {
		t.Fatalf("the appendix bullets must not count: %v", b)
	}
	if !r.Pass {
		t.Fatalf("want pass, got: %+v", r.Checks)
	}
}

// An appendix written one level below the sections still ends the body:
// its words don't count and its bullets aren't narrative bullets.
func TestCheckWith_DocumentKind_SubLevelAppendixEndsBody(t *testing.T) {
	set := docGenre(func(g *genres.Genre) { g.MaxBodyWords = 40 })
	text := "# Purpose\n\nThis memo asks for the budget.\n\n# Approach\n\nShip it in two steps.\n\n# Risks\n\nThe vendor could slip.\n\n" +
		"## Appendix A: Data\n\n- " + strings.Repeat("row ", 60) + "\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if l := checkNamed(t, r, "within the genre's length limits"); !l.Pass {
		t.Fatalf("appendix words must not count: %v", l)
	}
	if b := checkNamed(t, r, "no bullets in narrative"); !b.Pass {
		t.Fatalf("appendix bullets must not count: %v", b)
	}
}

// Code in a fenced block isn't a heading or a bullet.
func TestCheckWith_DocumentKind_CodeFenceIgnored(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nThis memo asks for the budget.\n\n```\n# load config\n- item one\n```\n\n" +
		"# Approach\n\nShip it in two steps.\n\n# Risks\n\nThe vendor could slip.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"},
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	r := checkWith(text, spec, set)
	if !r.Pass {
		t.Fatalf("code in a fence must not count as a heading or a bullet: %+v", r.Checks)
	}
}

// Review finding (release 1.1.0): a ``` fence holding its own
// ~~~ example line must not close early. The line after it ("- still
// inside the fence") would read as a real narrative bullet if it did.
func TestCheckWith_DocumentKind_MismatchedFenceMarkerDoesNotCloseEarly(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nThis memo asks for the budget.\n\n```\nexample output:\n~~~\n- still inside the fence\n```\n\n" +
		"# Approach\n\nShip it in two steps.\n\n# Risks\n\nThe vendor could slip.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"},
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	r := checkWith(text, spec, set)
	if !r.Pass {
		t.Fatalf("a nested ~~~ line inside a ``` fence must not close it early: %+v", r.Checks)
	}
}

// Review finding (release 1.1.0 draft, same class as the
// mismatched-marker fix above): CommonMark forbids an info string on a
// closing fence, only an opening one may carry one, so a nested example
// line like "```bash" inside a ``` block -- same marker, same or
// greater length, but with trailing text -- must not close it either.
func TestCheckWith_DocumentKind_FenceWithInfoStringCannotClose(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nThis memo asks for the budget.\n\n```\nexample:\n```bash\n- still inside the fence\n```\n\n" +
		"# Approach\n\nShip it in two steps.\n\n# Risks\n\nThe vendor could slip.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"},
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	r := checkWith(text, spec, set)
	if !r.Pass {
		t.Fatalf("a nested fence line carrying an info string must not close the outer fence early: %+v", r.Checks)
	}
}

// Found during self-review (same masking gap the review findings on
// this file caught elsewhere): a cut name sitting inside an unrelated
// fenced code example must not read as revived content.
func TestCheckWith_DocumentKind_KillListNameInCodeFenceNotRevived(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nThis memo asks for the budget.\n\n# Approach\n\n```\nvendor_id: Stonegate\n```\n\n" +
		"# Risks\n\nThe vendor could slip.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"},
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3), KillList: []string{"Stonegate"}}
	r := checkWith(text, spec, set)
	if c := checkNamed(t, r, "cut content did not return"); !c.Pass {
		t.Fatalf("want a cut name inside a code example to not count as revived: %v", c.Detail)
	}
}

// Review finding (release 1.1.0): fenced code must not count
// toward the hard body or section word limits either, the same as it's
// already excluded from the advisory checks (vague words, acronyms,
// long sentences).
func TestCheckWith_DocumentKind_CodeFenceNotCountedTowardLengthLimits(t *testing.T) {
	set := docGenre(func(g *genres.Genre) { g.MaxBodyWords = 20 })
	text := "# Purpose\n\nThis memo asks for the budget.\n\n```\n" + strings.Repeat("row ", 60) + "\n```\n\n" +
		"# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"},
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	r := checkWith(text, spec, set)
	if l := checkNamed(t, r, "within the genre's length limits"); !l.Pass {
		t.Fatalf("60 words of fenced code must not count toward maxBodyWords: %v", l.Detail)
	}
}

// An acronym spelled out in a heading is defined there.
func TestCheckWith_DocumentKind_AcronymDefinedInHeading(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# The ACR (Annual Cost Review)\n\nThe ACR will track this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if a := checkNamed(t, r, "acronyms"); !a.Pass {
		t.Fatalf("ACR was spelled out in a heading: %+v", a)
	}
}

// A thematic break written with spaces ("* * *", "- - -") isn't a bullet.
func TestCheckWith_DocumentKind_ThematicBreakNotABullet(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nThis memo asks for the budget.\n\n* * *\n\n# Approach\n\nShip it.\n\n- - -\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if b := checkNamed(t, r, "no bullets in narrative"); !b.Pass {
		t.Fatalf("a thematic break isn't a bullet: %+v", b)
	}
}

func TestCheckWith_DocumentKind_SectionsOutOfOrder(t *testing.T) {
	set := docGenre(nil)
	text := "# Approach\n\nShip it fast.\n\n# Purpose\n\nWhy we need this.\n\n# Risks\n\nThe vendor could slip.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	o := checkNamed(t, r, "required sections in order")
	if o.Pass {
		t.Fatal("want the order check to fail")
	}
	if !strings.Contains(strings.Join(o.Detail, "\n"), "Approach") {
		t.Fatalf("want the out-of-order section named: %v", o.Detail)
	}
}

func TestCheckWith_DocumentKind_ExtraSectionBetweenRequiredOnesIsFine(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Background\n\nSome context nobody required.\n\n# Approach\n\nShip it fast.\n\n# Risks\n\nThe vendor could slip.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if o := checkNamed(t, r, "required sections in order"); !o.Pass {
		t.Fatalf("an extra section between required ones must not fail order: %v", o.Detail)
	}
}

func TestCheckWith_DocumentKind_MissingRequiredSection(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it fast.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2"}}
	r := checkWith(text, spec, set)
	o := checkNamed(t, r, "required sections in order")
	if o.Pass || !strings.Contains(strings.Join(o.Detail, "\n"), "Risks") {
		t.Fatalf("want Risks reported missing: %v", o.Detail)
	}
}

// A request that explicitly asks for no section
// headings sets spec.NoHeadings, so a genre's required sections (which
// this text, correctly, never marks with a heading) must not block the
// document.
func TestCheckWith_DocumentKind_NoHeadingsRequestedPassesMissingSections(t *testing.T) {
	set := docGenre(nil)
	text := "Why we need this. How we'll approach it. The main risk is the vendor's timeline."
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}, SectionMap: &rules.Object{}, NoHeadings: true}
	r := checkWith(text, spec, set)
	if o := checkNamed(t, r, "required sections in order"); !o.Pass {
		t.Fatalf("want the order check to pass when no headings were requested: %v", o.Detail)
	}
}

// The same conflict without NoHeadings set must still fail as before:
// the override only fires when the person's own request asked for it.
func TestCheckWith_DocumentKind_MissingSectionsStillFailWithoutNoHeadings(t *testing.T) {
	set := docGenre(nil)
	text := "Why we need this. How we'll approach it. The main risk is the vendor's timeline."
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}, SectionMap: &rules.Object{}}
	r := checkWith(text, spec, set)
	if o := checkNamed(t, r, "required sections in order"); o.Pass {
		t.Fatal("want the order check to still fail when no-headings wasn't requested")
	}
}

// NoHeadings also covers the recommendation check: with no Purpose or
// Proposal heading to look the recommendation up by, it instead looks
// for a plain recommendation anywhere in the body.
func TestCheckWith_DocumentKind_NoHeadingsRecommendationFoundAnywherePasses(t *testing.T) {
	set := docGenre(func(g *genres.Genre) {
		g.RequiresRecommendation = true
		g.Sections[1] = genres.Section{Name: "Proposal", Aliases: []string{"proposal"}, Required: true}
	})
	text := "This is the context. We recommend moving the budget now. That's the risk."
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}, SectionMap: &rules.Object{}, NoHeadings: true}
	r := checkWith(text, spec, set)
	if c := checkNamed(t, r, "recommends plainly"); !c.Pass {
		t.Fatalf("want a plain recommendation anywhere in the body to pass: %v", c.Detail)
	}
}

// NoHeadings doesn't waive the recommendation requirement itself: a
// headingless document that never states one at all must still fail.
func TestCheckWith_DocumentKind_NoHeadingsNoRecommendationFails(t *testing.T) {
	set := docGenre(func(g *genres.Genre) {
		g.RequiresRecommendation = true
		g.Sections[1] = genres.Section{Name: "Proposal", Aliases: []string{"proposal"}, Required: true}
	})
	text := "This is the context. We are still reviewing the options. That's the risk."
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}, SectionMap: &rules.Object{}, NoHeadings: true}
	r := checkWith(text, spec, set)
	if c := checkNamed(t, r, "recommends plainly"); c.Pass {
		t.Fatal("want a document with no stated recommendation anywhere to still fail")
	}
}

func TestCheckWith_DocumentKind_BulletInNarrativeFails(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\n- a bullet in plain narrative\n\n# Approach\n\nShip it fast.\n\n# Risks\n\nThe vendor could slip.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if b := checkNamed(t, r, "no bullets in narrative"); b.Pass {
		t.Fatal("want the bullet in Purpose to fail")
	}
}

func TestCheckWith_DocumentKind_BulletInBulletsOKSectionPasses(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it fast.\n\n# Risks\n\nThe vendor could slip.\n\n" +
		"# FAQ\n\n- a bullet here is fine\n- so is this one\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if b := checkNamed(t, r, "no bullets in narrative"); !b.Pass {
		t.Fatalf("a bulletsOK section must be exempt: %v", b.Detail)
	}
}

func TestCheckWith_DocumentKind_BulletInAppendixPasses(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it fast.\n\n# Risks\n\nThe vendor could slip.\n\n" +
		"# Appendix A\n\n- a bullet in an appendix is fine\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if b := checkNamed(t, r, "no bullets in narrative"); !b.Pass {
		t.Fatalf("an appendix must be exempt: %v", b.Detail)
	}
}

func TestCheckWith_DocumentKind_NumberedListAllowed(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\n1. First step\n2. Second step\n\n# Approach\n\nShip it fast.\n\n# Risks\n\nThe vendor could slip.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if b := checkNamed(t, r, "no bullets in narrative"); !b.Pass {
		t.Fatalf("a numbered list must not count as a bullet: %v", b.Detail)
	}
}

// A placeholder standing in for a real owner in a Next Steps section
// fails, even when the genre itself defines no such section.
func TestCheckWith_DocumentKind_NextStepsPlaceholderOwnerFails(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it fast.\n\n# Risks\n\nThe vendor could slip.\n\n" +
		"# Next Steps\n\nOwner: TBD. Date: next week.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if n := checkNamed(t, r, "next steps name a real owner"); n.Pass {
		t.Fatal("want a TBD owner in Next Steps to fail")
	}
}

// "unassigned" in an Action Items section fails the same way TBD does
// in Next Steps.
func TestCheckWith_DocumentKind_ActionItemsUnassignedFails(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it fast.\n\n# Risks\n\nThe vendor could slip.\n\n" +
		"# Action Items\n\nFix the alarm threshold. Owner: unassigned.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if n := checkNamed(t, r, "next steps name a real owner"); n.Pass {
		t.Fatal("want an unassigned owner in Action Items to fail")
	}
}

// Review finding (release 1.1.0): a TBD inside a fenced code
// example within Next Steps must not count -- it's a sample, not this
// document's own next step. namedOwnersCheck now scans the masked text,
// the same as every other hard check here.
func TestCheckWith_DocumentKind_NextStepsCodeExampleTBDDoesNotCount(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it fast.\n\n# Risks\n\nThe vendor could slip.\n\n" +
		"# Next Steps\n\nJordan signs the contract before 3 Dec.\n\n```\nOwner: TBD\n```\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if n := checkNamed(t, r, "next steps name a real owner"); !n.Pass {
		t.Fatalf("want a TBD inside a code example to not count: %v", n.Detail)
	}
}

// A real, named owner and a sourced date in Next Steps pass, and a TBD
// outside that section (here, in Risks) is none of this check's business.
func TestCheckWith_DocumentKind_NextStepsNamedOwnerPasses(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it fast.\n\n# Risks\n\nThe TBD vendor could slip.\n\n" +
		"# Next Steps\n\nJordan signs the contract before 3 Dec.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if n := checkNamed(t, r, "next steps name a real owner"); !n.Pass {
		t.Fatalf("want a named owner to pass, scoped to the Next Steps section: %v", n.Detail)
	}
}

func TestCheckWith_DocumentKind_BodyWordCapExcludesAppendix(t *testing.T) {
	set := docGenre(func(g *genres.Genre) { g.MaxBodyWords = 20 })
	// Body (before the appendix) is well under 20 words; the appendix
	// alone, padded past 20 words, must not count against the cap.
	text := "# Purpose\n\nShort purpose text here.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n\n" +
		"# Appendix A\n\n" + strings.Repeat("padding ", 40) + "\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if l := checkNamed(t, r, "within the genre's length limits"); !l.Pass {
		t.Fatalf("appendix content must not count toward the body cap: %v", l.Detail)
	}
}

func TestCheckWith_DocumentKind_BodyWordCapOverLimitFails(t *testing.T) {
	set := docGenre(func(g *genres.Genre) { g.MaxBodyWords = 10 })
	text := "# Purpose\n\n" + strings.Repeat("word ", 30) + "\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if l := checkNamed(t, r, "within the genre's length limits"); l.Pass {
		t.Fatal("want the body cap to fail")
	}
}

func TestCheckWith_DocumentKind_SectionCapFails(t *testing.T) {
	set := docGenre(func(g *genres.Genre) {
		g.Sections[2].MaxWords = 5 // Risks
	})
	text := "# Purpose\n\nShort.\n\n# Approach\n\nShip it.\n\n# Risks\n\n" + strings.Repeat("word ", 10) + "\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	l := checkNamed(t, r, "within the genre's length limits")
	if l.Pass || !strings.Contains(strings.Join(l.Detail, "\n"), "Risks") {
		t.Fatalf("want Risks's section cap to fail: %v", l.Detail)
	}
}

func TestCheckWith_DocumentKind_SectionCapUnderLimitPasses(t *testing.T) {
	set := docGenre(func(g *genres.Genre) {
		g.Sections[2].MaxWords = 50 // Risks
	})
	text := "# Purpose\n\nShort.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk only.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if l := checkNamed(t, r, "within the genre's length limits"); !l.Pass {
		t.Fatalf("want the section cap to pass: %v", l.Detail)
	}
}

func TestCheckWith_DocumentKind_VagueWordsAdvisory(t *testing.T) {
	set := docGenre(func(g *genres.Genre) { g.VagueWords = []string{"leverage"} })
	text := "# Purpose\n\nWe will leverage the new process to leverage results.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"},
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	r := checkWith(text, spec, set)
	v := checkNamed(t, r, "vague words")
	if !v.Advisory {
		t.Fatal("vague words must be advisory")
	}
	if v.Pass {
		t.Fatal("want vague words found")
	}
	if !strings.Contains(strings.Join(v.Detail, "\n"), "leverage") || !strings.Contains(strings.Join(v.Detail, "\n"), "2") {
		t.Fatalf("want leverage counted twice: %v", v.Detail)
	}
	if !r.Pass {
		t.Fatal("an advisory finding must never fail Result.Pass")
	}
}

// All-caps headings and ordinary all-caps words aren't acronyms.
func TestCheckWith_DocumentKind_AllCapsHeadingAndWordsNotFlagged(t *testing.T) {
	set := docGenre(nil)
	text := "# PURPOSE\n\nWe will NOT ship the NEW flow yet.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if a := checkNamed(t, r, "acronyms"); !a.Pass {
		t.Fatalf("want no acronym flagged: %+v", a)
	}
}

// An acronym first seen in a heading still gets flagged at its first
// undefined use in the body.
func TestCheckWith_DocumentKind_AcronymInHeadingThenBody(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach and the ACR\n\nThe ACR will track this.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if a := checkNamed(t, r, "acronyms"); a.Pass {
		t.Fatalf("want the body use of ACR flagged: %+v", a)
	}
}

// The plural of a defined acronym is defined too.
func TestCheckWith_DocumentKind_PluralOfDefinedAcronym(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nThe Annual Cost Review (ACR) is due. Two ACRs ran late.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if a := checkNamed(t, r, "acronyms"); !a.Pass {
		t.Fatalf("ACRs is the plural of a defined acronym: %+v", a)
	}
}

func TestCheckWith_DocumentKind_UndefinedAcronymAdvisory(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nThe ACR will track this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	a := checkNamed(t, r, "acronyms")
	if !a.Advisory || a.Pass {
		t.Fatalf("want an undefined acronym flagged: %+v", a)
	}
	if !strings.Contains(strings.Join(a.Detail, "\n"), "ACR") {
		t.Fatalf("want ACR named: %v", a.Detail)
	}
}

func TestCheckWith_DocumentKind_DefinedAcronymNotFlagged(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nThe Annual Cost Review (ACR) will track this. The ACR meets monthly.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	a := checkNamed(t, r, "acronyms")
	if !a.Pass {
		t.Fatalf("a defined acronym must not be flagged: %v", a.Detail)
	}
}

func TestCheckWith_DocumentKind_AcronymAllowlistSkipsIt(t *testing.T) {
	set := docGenre(func(g *genres.Genre) {})
	set.AcronymAllow = []string{"ACR"}
	text := "# Purpose\n\nThe ACR will track this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	a := checkNamed(t, r, "acronyms")
	if !a.Pass {
		t.Fatalf("an allow-listed acronym must not be flagged: %v", a.Detail)
	}
}

func TestCheckWith_DocumentKind_LongSentenceAdvisory(t *testing.T) {
	set := docGenre(func(g *genres.Genre) { g.SentenceCap = 6 })
	text := "# Purpose\n\nThis single sentence runs on for far more than six words in a row.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	s := checkNamed(t, r, "long sentences")
	if !s.Advisory || s.Pass {
		t.Fatalf("want a long sentence flagged: %+v", s)
	}
}

// A heading followed by a single newline sits in the same sentence piece
// as the text after it; the long sentence must still be measured.
func TestCheckWith_DocumentKind_LongSentenceAfterTightHeading(t *testing.T) {
	set := docGenre(func(g *genres.Genre) { g.SentenceCap = 6 })
	text := "# Purpose\nThis single sentence runs on for far more than six words in a row.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if s := checkNamed(t, r, "long sentences"); s.Pass {
		t.Fatalf("want the long sentence under a tight heading flagged: %+v", s)
	}
}

func TestCheckWith_DocumentKind_UnreferencedAppendixAdvisory(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n\n" +
		"# Appendix A\n\nSupporting detail.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	a := checkNamed(t, r, "unreferenced appendices")
	if !a.Advisory || a.Pass {
		t.Fatalf("want Appendix A flagged as never mentioned: %+v", a)
	}
}

// Review finding (release 1.1.0 draft): unreferencedAppendicesCheck
// was the one body-scoped check in checkDocument still reading unmasked
// body, so an "Appendix A" mention sitting only inside a fenced code
// example read as a real cross-reference and wrongly suppressed the
// advisory.
func TestCheckWith_DocumentKind_AppendixMentionInCodeFenceDoesNotCount(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it.\n\n```\nsee Appendix A for an example\n```\n\n" +
		"# Risks\n\nSmall risk.\n\n# Appendix A\n\nSupporting detail.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	a := checkNamed(t, r, "unreferenced appendices")
	if a.Pass {
		t.Fatalf("a mention only inside a fenced code example must not count as a real reference: %v", a.Detail)
	}
}

func TestCheckWith_DocumentKind_ReferencedAppendixNotFlagged(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nSee Appendix A for the detail.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n\n" +
		"# Appendix A\n\nSupporting detail.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	a := checkNamed(t, r, "unreferenced appendices")
	if !a.Pass {
		t.Fatalf("a referenced appendix must not be flagged: %v", a.Detail)
	}
}

func TestCheckWith_DocumentKind_NoDateAdvisory(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"},
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	r := checkWith(text, spec, set)
	d := checkNamed(t, r, "a date")
	if !d.Advisory || d.Pass {
		t.Fatalf("want a missing date flagged: %+v", d)
	}
	if !r.Pass {
		t.Fatal("an advisory finding must never fail Result.Pass")
	}
}

// Any of the common ways a document names a date -- ISO, numeric, or a
// month name either order -- satisfies the check.
func TestCheckWith_DocumentKind_DatePresentPasses(t *testing.T) {
	for _, date := range []string{"2026-12-02", "12/2/2026", "December 2, 2026", "2 December 2026"} {
		set := docGenre(nil)
		text := "# Purpose\n\nWritten " + date + ".\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
		spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
		r := checkWith(text, spec, set)
		if d := checkNamed(t, r, "a date"); !d.Pass {
			t.Errorf("date %q: want it found, got %+v", date, d)
		}
	}
}

func TestCheckWith_DocumentKind_NoConfidentialityMarkingAdvisory(t *testing.T) {
	set := docGenre(needsMarking)
	set.ConfidentialityMarkings = []string{"Fixture Confidential"}
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"},
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	r := checkWith(text, spec, set)
	c := checkNamed(t, r, "a confidentiality marking")
	if !c.Advisory || c.Pass {
		t.Fatalf("want a missing confidentiality marking flagged: %+v", c)
	}
	if !r.Pass {
		t.Fatal("an advisory finding must never fail Result.Pass")
	}
}

func TestCheckWith_DocumentKind_ConfidentialityMarkingPresentPasses(t *testing.T) {
	set := docGenre(needsMarking)
	set.ConfidentialityMarkings = []string{"Fixture Confidential"}
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk. Fixture Confidential\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if c := checkNamed(t, r, "a confidentiality marking"); !c.Pass {
		t.Fatalf("want the marking found: %+v", c)
	}
}

// Review finding: a multi-word marking's own internal whitespace must
// match a line wrap or more than one space in the document, not only
// the single literal space the marking string itself is written with.
func TestCheckWith_DocumentKind_ConfidentialityMarkingAcrossLineWrapPasses(t *testing.T) {
	set := docGenre(needsMarking)
	set.ConfidentialityMarkings = []string{"Fixture Confidential"}
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n\nFixture\nConfidential\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if c := checkNamed(t, r, "a confidentiality marking"); !c.Pass {
		t.Fatalf("want the marking found across the line wrap: %+v", c)
	}
}

// A copy with no confidentiality markings configured (the public copy, or
// an older genres.json) passes outright: there's nothing to check for.
func TestCheckWith_DocumentKind_NoConfidentialityMarkingsConfiguredPasses(t *testing.T) {
	set := docGenre(needsMarking)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if c := checkNamed(t, r, "a confidentiality marking"); !c.Pass {
		t.Fatalf("want it to pass when this copy configures none: %+v", c)
	}
}

// A genre whose guide doesn't ask for the marking is never checked for it,
// even when this copy configures one.
func TestCheckWith_DocumentKind_MarkingNotRequiredSkipsCheck(t *testing.T) {
	set := docGenre(nil)
	set.ConfidentialityMarkings = []string{"Fixture Confidential"}
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	for _, n := range checkNames(r) {
		if strings.HasPrefix(n, "a confidentiality marking") {
			t.Fatalf("want no marking check when the genre doesn't ask for one, got %v", checkNames(r))
		}
	}
}

// A genre with requiresRecommendation unset never runs the check at all.
func TestCheckWith_DocumentKind_RecommendationNotRequiredSkipsCheck(t *testing.T) {
	set := docGenre(nil)
	text := "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	for _, n := range checkNames(r) {
		if strings.HasPrefix(n, "recommends plainly") {
			t.Fatalf("want no recommendation check when the genre doesn't require one, got %v", checkNames(r))
		}
	}
}

// requiresRecommendation set, and Purpose and Proposal each state one
// plainly: passes.
func TestCheckWith_DocumentKind_RecommendationStatedPlainlyPasses(t *testing.T) {
	set := docGenre(func(g *genres.Genre) {
		g.RequiresRecommendation = true
		g.Sections[1] = genres.Section{Name: "Proposal", Aliases: []string{"proposal"}, Required: true}
	})
	text := "# Purpose\n\nWe recommend moving the budget now.\n\n# Proposal\n\nWe propose shipping in two steps.\n\n# Risks\n\nThe vendor could slip the date.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if c := checkNamed(t, r, "recommends plainly"); !c.Pass {
		t.Fatalf("want a stated recommendation in both sections to pass: %v", c.Detail)
	}
}

// requiresRecommendation set, and Proposal hedges its recommendation
// away ("cannot recommend"): fails, naming the section.
func TestCheckWith_DocumentKind_RecommendationHedgedFails(t *testing.T) {
	set := docGenre(func(g *genres.Genre) {
		g.RequiresRecommendation = true
		g.Sections[1] = genres.Section{Name: "Proposal", Aliases: []string{"proposal"}, Required: true}
	})
	text := "# Purpose\n\nWe recommend moving the budget now.\n\n# Proposal\n\nWe cannot recommend a vendor yet.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	c := checkNamed(t, r, "recommends plainly")
	if c.Pass || !strings.Contains(strings.Join(c.Detail, "\n"), "Proposal") {
		t.Fatalf("want a hedged recommendation in Proposal to fail, naming it: %v", c.Detail)
	}
}

// Review finding (release 1.1.0): a hedge word naming the
// rejected alternative, in its own clause after the comma, must not walk
// back the recommendation made before it.
func TestCheckWith_DocumentKind_RecommendationNamingRejectedAlternativePasses(t *testing.T) {
	set := docGenre(func(g *genres.Genre) {
		g.RequiresRecommendation = true
		g.Sections[1] = genres.Section{Name: "Proposal", Aliases: []string{"proposal"}, Required: true}
	})
	text := "# Purpose\n\nWe recommend Option A, not Option B.\n\n# Proposal\n\nWe recommend keeping all three sites, with no phased rollout.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if c := checkNamed(t, r, "recommends plainly"); !c.Pass {
		t.Fatalf("want a hedge naming the rejected alternative, not the recommendation itself, to pass: %v", c.Detail)
	}
}

// Review finding (release 1.1.0 draft): a hedge word after the
// recommend/propose verb, in the same clause, qualifies the recommended
// action rather than walking back the recommendation ("We recommend no
// change", "We recommend not delaying the launch"), and must still
// pass.
func TestCheckWith_DocumentKind_RecommendationNegatingActionNotHedged(t *testing.T) {
	set := docGenre(func(g *genres.Genre) {
		g.RequiresRecommendation = true
		g.Sections[1] = genres.Section{Name: "Proposal", Aliases: []string{"proposal"}, Required: true}
	})
	text := "# Purpose\n\nWe recommend no change to the current plan.\n\n# Proposal\n\nWe recommend not delaying the launch.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	if c := checkNamed(t, r, "recommends plainly"); !c.Pass {
		t.Fatalf("want a hedge word after the verb, qualifying the action, to pass: %v", c.Detail)
	}
}

// Found during self-review (same masking gap as the other hard-check
// findings on this file): a sample "We recommend ..." sentence sitting
// inside a fenced code example must not count as this section's own
// recommendation. The real prose here never recommends anything, so
// the check must still fail.
func TestCheckWith_DocumentKind_RecommendationInCodeFenceDoesNotCount(t *testing.T) {
	set := docGenre(func(g *genres.Genre) {
		g.RequiresRecommendation = true
		g.Sections[1] = genres.Section{Name: "Proposal", Aliases: []string{"proposal"}, Required: true}
	})
	text := "# Purpose\n\nWe recommend moving the budget now.\n\n# Proposal\n\n" +
		"We are reviewing options and have not finalized a choice.\n\n```\nexample: We recommend Option A\n```\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	c := checkNamed(t, r, "recommends plainly")
	if c.Pass || !strings.Contains(strings.Join(c.Detail, "\n"), "Proposal") {
		t.Fatalf("want a code-example recommendation to not satisfy Proposal's own: %v", c.Detail)
	}
}

func TestCheckWith_DocumentKind_UnknownGenreFails(t *testing.T) {
	set := docGenre(nil)
	spec := Spec{Kind: "document", Genre: "nonexistent", Reader: "Jordan"}
	r := checkWith("# Purpose\n\ntext\n", spec, set)
	if r.Pass {
		t.Fatal("want an unknown genre to fail")
	}
	g := checkNamed(t, r, "genre")
	if !strings.Contains(strings.Join(g.Detail, "\n"), "memo") {
		t.Fatalf("want the known ids listed: %v", g.Detail)
	}
}

func TestCheckWith_DocumentKind_EmptySetFails(t *testing.T) {
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan"}
	r := checkWith("# Purpose\n\ntext\n", spec, &genres.Set{})
	if r.Pass {
		t.Fatal("want an empty genre set to fail")
	}
	g := checkNamed(t, r, "genre")
	if !strings.Contains(strings.Join(g.Detail, "\n"), "kind: message") {
		t.Fatalf("want the message-kind fallback named: %v", g.Detail)
	}
}

func TestCheckWith_DocumentKind_DefaultIntentFromGenre(t *testing.T) {
	set := docGenre(func(g *genres.Genre) { g.Intent = "inform" })
	text := "# Purpose\n\nWorth noting that this reads as a report.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	p := checkNamed(t, r, "no persuasion architecture (intent: inform)")
	if p.Pass {
		t.Fatalf("want the genre's inform intent to catch persuasion language: %v", p.Detail)
	}
}

// Review finding (release 1.1.0): a persuasion phrase quoted
// inside a fenced code example must not fail this hard check -- the
// same reason lengthLimitsCheck and namedOwnersCheck read masked text.
func TestCheckWith_DocumentKind_PersuasionPhraseInCodeFenceDoesNotCount(t *testing.T) {
	set := docGenre(func(g *genres.Genre) { g.Intent = "inform" })
	text := "# Purpose\n\nShip the migration.\n\n# Approach\n\n```\nlog line: worth noting the cache was cold\n```\n\n" +
		"# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, set)
	p := checkNamed(t, r, "no persuasion architecture (intent: inform)")
	if !p.Pass {
		t.Fatalf("want a persuasion phrase inside a code example to not count: %v", p.Detail)
	}
}

func TestCheckWith_DocumentKind_SpecIntentOverridesGenre(t *testing.T) {
	set := docGenre(func(g *genres.Genre) { g.Intent = "inform" })
	text := "# Purpose\n\nWorth noting that this reads as a report.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}, Intent: "persuade"}
	r := checkWith(text, spec, set)
	p := checkNamed(t, r, "no persuasion architecture (intent: persuade)")
	if !p.Pass {
		t.Fatalf("the spec's own intent must win over the genre's default: %v", p.Detail)
	}
}

func TestCheckWith_ReplyKind_HeadingFails(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"q1"}}
	r := checkWith("**A heading**\n\nSome reply text.\n", spec, docGenre(nil))
	h := checkNamed(t, r, "no headings in a reply")
	if h.Pass {
		t.Fatal("want a heading to fail a reply")
	}
	if r.Pass {
		t.Fatal("a failing hard check must fail Result.Pass")
	}
}

func TestCheckWith_ReplyKind_OneQuestionAllowed(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"q1"}}
	r := checkWith("Just a short reply with no headings.\n", spec, docGenre(nil))
	q := checkNamed(t, r, "reader questions declared (1-6)")
	if !q.Pass {
		t.Fatalf("want 1 question allowed for a reply: %v", q.Detail)
	}
}

func TestCheckWith_ReplyKind_SevenQuestionsFails(t *testing.T) {
	qs := []string{"q1", "q2", "q3", "q4", "q5", "q6", "q7"}
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: qs}
	r := checkWith("Just a short reply with no headings.\n", spec, docGenre(nil))
	q := checkNamed(t, r, "reader questions declared (1-6)")
	if q.Pass {
		t.Fatalf("want 7 questions to fail the raised 1-6 range: %v", q.Detail)
	}
}

// TestCheckReply_QuestionsAnsweredCheck_MissingItemFails pins round 3
// change 1: a reply that drops one of the sender's own questions fails,
// naming it.
func TestCheckReply_QuestionsAnsweredCheck_MissingItemFails(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan",
		Questions: []string{"what's the November driver headcount", "is the route change confirmed"}}
	draft := "Jordan, the route change is confirmed for Monday. I'll send the schedule once it's final.\n"
	r := checkWith(draft, spec, docGenre(nil))
	q := checkNamed(t, r, "every question answered")
	if q.Pass {
		t.Fatalf("want the dropped headcount question to fail: %v", q.Detail)
	}
	if !strings.Contains(strings.Join(q.Detail, " "), "headcount") {
		t.Fatalf("want the failure to name the headcount question: %v", q.Detail)
	}
}

// TestCheckReply_QuestionsAnsweredCheck_NamedGapPasses: naming the gap
// ("the November headcount isn't in yet") instead of dropping it silently
// satisfies the check.
func TestCheckReply_QuestionsAnsweredCheck_NamedGapPasses(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan",
		Questions: []string{"what's the November driver headcount", "is the route change confirmed"}}
	draft := "Jordan, the route change is confirmed for Monday. The November driver headcount isn't in yet; I'll send it Friday.\n"
	r := checkWith(draft, spec, docGenre(nil))
	q := checkNamed(t, r, "every question answered")
	if !q.Pass {
		t.Fatalf("want naming the gap to satisfy the check: %v", q.Detail)
	}
}

// TestCheckReply_AnswersStatedPlainlyCheck_HedgeFlagged pins round 4
// change 5: a settled answer stated with a softener is flagged as
// advisory, naming the question and the hedge word, but doesn't fail
// Result.Pass.
func TestCheckReply_AnswersStatedPlainlyCheck_HedgeFlagged(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"is the route change confirmed"}}
	draft := "Jordan, I think the route change is confirmed for Monday.\n"
	r := checkWith(draft, spec, docGenre(nil))
	a := checkNamed(t, r, "answers stated plainly")
	if !a.Advisory || a.Pass {
		t.Fatalf("want the hedged answer flagged as advisory: %v", a)
	}
	detail := strings.Join(a.Detail, " ")
	if !strings.Contains(detail, "route change") || !strings.Contains(detail, `"i think"`) {
		t.Fatalf("want the failure to name the question and the hedge word: %v", a.Detail)
	}
	if !r.Pass {
		t.Fatal("an advisory check must never fail Result.Pass")
	}
}

// TestCheckReply_AnswersStatedPlainlyCheck_PlainAnswerPasses: a settled
// answer with no softener passes clean.
func TestCheckReply_AnswersStatedPlainlyCheck_PlainAnswerPasses(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"is the route change confirmed"}}
	draft := "Jordan, the route change is confirmed for Monday.\n"
	r := checkWith(draft, spec, docGenre(nil))
	a := checkNamed(t, r, "answers stated plainly")
	if !a.Pass {
		t.Fatalf("want a plainly stated answer to pass: %v", a.Detail)
	}
}

// TestCheckReply_LeadCheck_BuriedAnswerFails pins round 5 change 3: a
// reply that answers question 1 only after a preamble, past the first two
// sentences, fails and says where the answer landed.
func TestCheckReply_LeadCheck_BuriedAnswerFails(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Harriet",
		Questions: []string{"how many dock doors need converting"}}
	draft := "Harriet, thanks for the note. I looked into the schedule yesterday and checked with the crew. We need 12 dock doors converted by Friday.\n"
	r := checkWith(draft, spec, docGenre(nil))
	l := checkNamed(t, r, "leads with what the reader needs first")
	if l.Pass {
		t.Fatalf("want a buried answer to fail: %v", l.Detail)
	}
	if !strings.Contains(strings.Join(l.Detail, " "), "sentence 3") {
		t.Fatalf("want the failure to say where the answer landed: %v", l.Detail)
	}
}

// TestCheckReply_LeadCheck_FirstSentencePasses: the answer to question 1
// in the first sentence after the greeting passes.
func TestCheckReply_LeadCheck_FirstSentencePasses(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Harriet",
		Questions: []string{"how many dock doors need converting"}}
	draft := "Harriet, we need 12 dock doors converted by Friday. I'll send the crew schedule once it's set.\n"
	r := checkWith(draft, spec, docGenre(nil))
	l := checkNamed(t, r, "leads with what the reader needs first")
	if !l.Pass {
		t.Fatalf("want the lead answer to pass: %v", l.Detail)
	}
}

// TestCheckReply_LeadCheck_GreetingLineSkipped: a greeting on its own line
// doesn't use up one of the first two sentence slots -- the answer right
// after it still passes.
func TestCheckReply_LeadCheck_GreetingLineSkipped(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Harriet",
		Questions: []string{"how many dock doors need converting"}}
	draft := "Harriet,\n\nWe need 12 dock doors converted by Friday. I'll send the crew schedule once it's set.\n"
	r := checkWith(draft, spec, docGenre(nil))
	l := checkNamed(t, r, "leads with what the reader needs first")
	if !l.Pass {
		t.Fatalf("want the greeting line to be skipped, not counted as sentence 1: %v", l.Detail)
	}
}

// A document-kind draft gets no lead check at all: a document has no such
// ordering promise.
func TestCheckWith_DocumentKind_NoLeadCheck(t *testing.T) {
	text := "# Purpose\n\nShip it\n\n# Approach\n\nShip it\n\n# Risks\n\nSmall risk\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, docGenre(nil))
	for _, c := range r.Checks {
		if strings.HasPrefix(c.Name, "leads with what the reader needs first") {
			t.Fatalf("a document must not get the lead check: %v", checkNames(r))
		}
	}
}

// A sectioned message gets no lead check either: a section carries the
// answer's place, not sentence order.
func TestCheckMessage_SectionMap_NoLeadCheck(t *testing.T) {
	spec := Spec{Reader: "Jordan", Questions: []string{"is the plan confirmed", "what does it cost"},
		SectionMap: docSectionMap("Plan", 1, "Cost", 2)}
	draft := "## Plan\n\nThe plan is confirmed.\n\n## Cost\n\nIt costs $4,000.\n"
	r := checkWith(draft, spec, docGenre(nil))
	for _, c := range r.Checks {
		if strings.HasPrefix(c.Name, "leads with what the reader needs first") {
			t.Fatalf("a sectioned message must not get the lead check: %v", checkNames(r))
		}
	}
}

// Round 4 change 1: a reply or message that ends mid-sentence fails the
// new "ends on a finished sentence" check, naming the cut-off reading.
func TestCheckReply_EndingCheck_UnfinishedSentenceFails(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"is the plan confirmed"}}
	draft := "Jordan, the plan is confirmed and we still owe the team an answer on the budget caveat we flagged\n"
	r := checkWith(draft, spec, docGenre(nil))
	e := checkNamed(t, r, "ends on a finished sentence")
	if e.Pass || e.Detail[0] != "the reply ends without a full stop, so a reader takes it as cut off." {
		t.Fatalf("want an unfinished ending to fail with the named detail: %v", e)
	}
}

// The same check also runs on kind "message" (default), not only "reply".
func TestCheckMessage_EndingCheck_UnfinishedSentenceFails(t *testing.T) {
	spec := Spec{Reader: "Jordan", Questions: []string{"is the plan confirmed", "what does it cost"}, SectionMap: &rules.Object{}}
	draft := "Jordan, the plan is confirmed and we still owe the team an answer on the budget caveat we flagged\n"
	r := checkWith(draft, spec, docGenre(nil))
	e := checkNamed(t, r, "ends on a finished sentence")
	if e.Pass {
		t.Fatalf("want an unfinished ending to fail on a message too: %v", e.Detail)
	}
}

// A document-kind draft gets no ending check at all.
func TestCheckWith_DocumentKind_NoEndingCheck(t *testing.T) {
	text := "# Purpose\n\nShip it\n\n# Approach\n\nShip it\n\n# Risks\n\nSmall risk\n"
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, docGenre(nil))
	for _, c := range r.Checks {
		if strings.HasPrefix(c.Name, "ends on a finished sentence") {
			t.Fatalf("a document must not get the ending check: %v", checkNames(r))
		}
	}
}

func TestCheckReply_EndingCheck_FinishedSentencePasses(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"is the plan confirmed"}}
	draft := "Jordan, the plan is confirmed and we still owe the team an answer on the budget caveat we flagged.\n"
	r := checkWith(draft, spec, docGenre(nil))
	e := checkNamed(t, r, "ends on a finished sentence")
	if !e.Pass {
		t.Fatalf("want a closing full stop to pass: %v", e.Detail)
	}
}

// A closing quote, bracket or Markdown bold/italic marker after the full
// stop still counts as finished.
func TestCheckReply_EndingCheck_ClosingQuoteOrMarkdownPasses(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"is the plan confirmed"}}
	for _, draft := range []string{
		`Jordan, she said "the plan is confirmed."` + "\n",
		"Jordan, the plan is **confirmed.**\n",
	} {
		r := checkWith(draft, spec, docGenre(nil))
		e := checkNamed(t, r, "ends on a finished sentence")
		if !e.Pass {
			t.Fatalf("want a trailing quote or markdown closer to still pass: %q -> %v", draft, e.Detail)
		}
	}
}

// Even behind a stray full stop, a last word like "and" or "the" still
// reads as cut off.
func TestCheckReply_EndingCheck_BannedLastWordFailsDespitePeriod(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"is the plan confirmed"}}
	draft := "Jordan, the plan is confirmed and we still owe the team an answer on the.\n"
	r := checkWith(draft, spec, docGenre(nil))
	e := checkNamed(t, r, "ends on a finished sentence")
	if e.Pass {
		t.Fatalf("want a banned last word to fail even with a trailing period: %v", e.Detail)
	}
}

// A short, one-sentence reply (under 15 words) keeps the sample messages'
// habit of dropping the closing full stop.
func TestCheckReply_EndingCheck_ShortOneSentencePasses(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"is the plan confirmed"}}
	draft := "Jordan, yes, the plan is confirmed\n"
	r := checkWith(draft, spec, docGenre(nil))
	e := checkNamed(t, r, "ends on a finished sentence")
	if !e.Pass {
		t.Fatalf("want a short one-sentence reply to be exempt: %v", e.Detail)
	}
}

// A longer reply of several sentences does NOT get the short-reply
// exemption just because its last sentence is short.
func TestCheckReply_EndingCheck_MultiSentenceShortLastLineStillFails(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"is the plan confirmed"}}
	draft := "Jordan, the plan is confirmed for Monday. Let's go\n"
	r := checkWith(draft, spec, docGenre(nil))
	e := checkNamed(t, r, "ends on a finished sentence")
	if e.Pass {
		t.Fatalf("want a multi-sentence reply to still need its closing full stop: %v", e.Detail)
	}
}

// A list item, a bare link or a trailing emoji is exempt: none of them
// end in a sentence to punctuate.
func TestCheckReply_EndingCheck_ListURLAndEmojiExempt(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"is the plan confirmed"}}
	for _, draft := range []string{
		"Jordan, two things are still open:\n\n- the budget sign-off\n- the venue confirmation\n",
		"Jordan, the doc with the full breakdown is here: https://example.test/plan\n",
		"Jordan, the plan is confirmed 🎉\n",
	} {
		r := checkWith(draft, spec, docGenre(nil))
		e := checkNamed(t, r, "ends on a finished sentence")
		if !e.Pass {
			t.Fatalf("want this ending to be exempt: %q -> %v", draft, e.Detail)
		}
	}
}

// Review finding (release 1.1.0 draft): a message ending in a
// Markdown table row or a heading has no sentence-ending punctuation
// either, the same shape as a list item, a URL or an emoji. (A reply
// can't carry this case: any heading already fails its own "no
// headings in a reply" check.)
func TestCheckMessage_EndingCheck_TableRowAndHeadingExempt(t *testing.T) {
	spec := Spec{Kind: "message", Reader: "Jordan", Questions: []string{"is the plan confirmed"}}
	for _, draft := range []string{
		"Jordan, here's the breakdown:\n\n| Region | Count |\n| --- | --- |\n| East | 12 |\n",
		"Jordan, quick update below.\n\n### Risks\n",
	} {
		r := checkWith(draft, spec, docGenre(nil))
		e := checkNamed(t, r, "ends on a finished sentence")
		if !e.Pass {
			t.Fatalf("want this ending to be exempt: %q -> %v", draft, e.Detail)
		}
	}
}

// A generic sign-off block ("Thanks,\nJordan") is cut before the ending
// check looks at the last line, so the body's own ending still decides
// the result, not the sign-off.
func TestCheckReply_EndingCheck_LooksPastSignOff(t *testing.T) {
	spec := Spec{Kind: "reply", Reader: "Jordan", Questions: []string{"is the plan confirmed"}}
	cutOff := "Jordan, the plan is confirmed and we still owe the team an answer on the budget caveat we flagged\n\nThanks,\nSam\n"
	r := checkWith(cutOff, spec, docGenre(nil))
	e := checkNamed(t, r, "ends on a finished sentence")
	if e.Pass {
		t.Fatalf("want the body's own unfinished ending to fail behind a sign-off: %v", e.Detail)
	}

	finished := "Jordan, the plan is confirmed and we still owe the team an answer on the budget caveat we flagged.\n\nThanks,\nSam\n"
	r = checkWith(finished, spec, docGenre(nil))
	e = checkNamed(t, r, "ends on a finished sentence")
	if !e.Pass {
		t.Fatalf("want a finished body to pass behind a sign-off: %v", e.Detail)
	}
}

func TestCheckWith_UnknownKindFails(t *testing.T) {
	spec := Spec{Kind: "essay", Reader: "Jordan"}
	r := checkWith("anything", spec, docGenre(nil))
	if r.Pass {
		t.Fatal("want an unknown kind to fail")
	}
	all := strings.Join(checkNames(r), " ") + " " + strings.Join(r.Checks[0].Detail, " ")
	for _, want := range []string{"message", "reply", "document"} {
		if !strings.Contains(all, want) {
			t.Fatalf("want the three kinds named, missing %q: %v", want, r.Checks)
		}
	}
}

// TestCheckWith_MessageKindUnchanged pins today's exact behavior for the
// default (missing) kind and the explicit "message" kind: both call
// through to the same checks as before Task 2, word for word.
func TestCheckWith_MessageKindUnchanged(t *testing.T) {
	c := caseByName("clean draft passes")
	withKind := c.Spec
	withKind.Kind = "message"
	r1 := check(c.Draft, c.Spec)
	r2 := checkWith(c.Draft, withKind, nil)
	if len(r1.Checks) != len(r2.Checks) {
		t.Fatalf("%d vs %d checks", len(r1.Checks), len(r2.Checks))
	}
	for i := range r1.Checks {
		if r1.Checks[i].Name != r2.Checks[i].Name || r1.Checks[i].Pass != r2.Checks[i].Pass {
			t.Fatalf("check %d differs: %+v vs %+v", i, r1.Checks[i], r2.Checks[i])
		}
	}
}

// excerptAround must never cut a multi-byte character in half.
func TestExcerptAround_KeepsRunesWhole(t *testing.T) {
	body := strings.Repeat("€", 30) + "ACR" + strings.Repeat("€", 30) // 3 bytes each, so a 20- or 40-byte step lands mid-character
	start := strings.Index(body, "ACR")
	if got := excerptAround(body, start, start+3); !utf8.ValidString(got) {
		t.Fatalf("excerpt cut a character: %q", got)
	}
}

// The long-sentence advice also runs on a reply and a message, over
// messageSentenceCap words, and never fails the structure check. The made-up
// sentence below has 52 words; its trimmed form has 32.
func TestCheckReplyAndMessage_LongSentenceAdvice(t *testing.T) {
	long := "I would move the Elmwood depot onto the new rota from 3 March, because the old rota leaves the Friday evening gap open, and the extra cover we need for it has not been priced yet, so that figure has to come from the depot manager before anyone signs off the change."
	short := "I would move the Elmwood depot onto the new rota from 3 March, because the old rota leaves the Friday evening gap open, and the extra cover has not been priced yet."
	for _, spec := range []Spec{
		{Kind: "reply", Reader: "Jordan", Questions: []string{"move the depot"}},
		{Reader: "Jordan", Questions: []string{"move the depot", "who prices it"}, SectionMap: &rules.Object{}},
	} {
		r := checkWith("Hi Jordan,\n\n"+long+"\n\nCheers,\nSam\n", spec, docGenre(nil))
		c := checkNamed(t, r, "long sentences")
		if c.Pass || !c.Advisory || !strings.HasPrefix(c.Detail[0], "1 sentence(s) over 45 words") {
			t.Fatalf("%q: want one advisory long-sentence finding: %+v", spec.Kind, c)
		}
		if r.Pass != checkWith("Hi Jordan,\n\n"+short+"\n\nCheers,\nSam\n", spec, docGenre(nil)).Pass {
			t.Fatalf("%q: the advice changed whether the structure check passes", spec.Kind)
		}
		c = checkNamed(t, checkWith("Hi Jordan,\n\n"+short+"\n\nCheers,\nSam\n", spec, docGenre(nil)), "long sentences")
		if !c.Pass {
			t.Fatalf("%q: a 32-word sentence was advised on: %+v", spec.Kind, c)
		}
	}
}

// withCountedSection adds a required section whose own name holds a count
// word, the way a genre can ("Five Whys"), to docGenre's invented memo.
func withCountedSection(g *genres.Genre) {
	g.Sections = append(g.Sections, genres.Section{Name: "Five Whys", Aliases: []string{"five whys", "5 whys"}, Required: true})
}

func detailHas(c Check, want string) bool {
	for _, d := range c.Detail {
		if strings.Contains(d, want) {
			return true
		}
	}
	return false
}

// vagueFor runs the document check on text and returns the "vague words"
// advisory, which also lists a heading whose label is a count and a section
// or callout that opens by pointing back at an earlier paragraph.
func vagueFor(t *testing.T, text string, tweak func(*genres.Genre)) (Result, Check) {
	t.Helper()
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Jordan", Questions: []string{"q1", "q2", "q3"}}
	r := checkWith(text, spec, docGenre(tweak))
	return r, checkNamed(t, r, "vague words")
}

const docFrame = "# Purpose\n\nWhy we need this.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n\n"

// A heading whose label is a count ("Six themes"), or that strings counts
// together, is advice under the vague words check; the plain noun is the fix.
func TestVagueWords_FlagsACountUsedAsAHeadingLabel(t *testing.T) {
	text := docFrame + "# Six themes\n\nCovered.\n\n# Twelve open questions\n\nCovered.\n\n" +
		"# 1 Setup: one account, three kinds of file, five retry settings\n\nDone.\n"
	_, c := vagueFor(t, text, withCountedSection)
	if !c.Advisory || c.Pass {
		t.Fatalf("want the count headings flagged as advice: %+v", c)
	}
	for _, h := range []string{"Six themes", "Twelve open questions", "1 Setup: one account, three kinds of file, five retry settings"} {
		if !detailHas(c, h) {
			t.Errorf("want %q named in %v", h, c.Detail)
		}
	}
	if len(c.Detail) != 3 {
		t.Errorf("want only the three count headings, got %v", c.Detail)
	}
}

// Plain headings, a count that says what it counts, a year, a numbered step,
// a numbered section, a time span, a range, and a genre's own required
// section name that holds a count ("Five Whys", also "5 Whys") stay quiet.
func TestVagueWords_QuietOnPlainHeadingsAndRequiredSectionNames(t *testing.T) {
	text := docFrame + "# Setup\n\nx\n\n# Results\n\nx\n\n# Findings\n\nx\n\n# Method\n\nx\n\n" +
		"# Three options considered\n\nx\n\n# Top 5 risks\n\nx\n\n# One of two options\n\nx\n\n# 2026 priorities\n\nx\n\n" +
		"# Step 1: Setup\n\nx\n\n# 2 Results\n\nx\n\n# 3 Next steps\n\nx\n\n# 30 days\n\nx\n\n# Next 90 days\n\nx\n\n" +
		"# Eight weeks\n\nx\n\n# From 3 sites to 12 sites\n\nx\n\n# Open items, ranked by 3 factors\n\nx\n\n# Five Whys\n\nx\n\n# 5 Whys\n\nx\n"
	if _, c := vagueFor(t, text, withCountedSection); !c.Pass || !c.Advisory {
		t.Fatalf("want it quiet: %+v", c)
	}
}

// A count heading inside a fenced code example is not a heading.
func TestVagueWords_IgnoresCountHeadingsInCodeFences(t *testing.T) {
	text := docFrame + "```\n# Six themes\n```\n"
	if _, c := vagueFor(t, text, nil); !c.Pass {
		t.Fatalf("a heading inside a code fence must not count: %+v", c)
	}
}

// A section's first paragraph, or a callout, that opens on a pronoun or
// demonstrative stands for something in an earlier paragraph and can't
// stand alone. A heading glued to its paragraph by one newline still counts.
func TestVagueWords_FlagsASectionOrCalloutThatOpensByPointingBack(t *testing.T) {
	text := "# Purpose\n\nThe vendor shipped the batch late.\n\n# Approach\n\nThey did not log the delay.\n\n" +
		"> This changes the schedule.\n\n# Risks\nIt cost two days.\n"
	_, c := vagueFor(t, text, nil)
	if !c.Advisory || c.Pass {
		t.Fatalf("want the three openers flagged as advice: %+v", c)
	}
	for _, w := range []string{"They did not log the delay.", "This changes the schedule.", "It cost two days."} {
		if !detailHas(c, w) {
			t.Errorf("want %q named in %v", w, c.Detail)
		}
	}
	if len(c.Detail) != 3 {
		t.Errorf("want three findings, got %v", c.Detail)
	}
}

// Nothing precedes the document's first paragraph, so "This memo asks..."
// points back at nothing. A pronoun inside its own paragraph, a second
// paragraph in a section, a section that opens on a bullet or numbered list,
// a "This week" or "This document" opening, a callout marker, code, and a
// required section opening on its named subject are all quiet.
func TestVagueWords_QuietOnOrdinaryOpeners(t *testing.T) {
	text := "# Monthly update\n\nThis memo asks for the budget to move ahead.\n\n" +
		"# Approach\n\nThe vendor shipped late, and it cost two days.\n\nThis broke the import.\n\n" +
		"# Risks\n\n- They have no backup.\n\n# Steps\n\n1. This step installs it.\n\n" +
		"# Status\n\nThis week the team shipped the parser.\n\n# Scope\n\nThis document covers the import.\n\n" +
		"# Five Whys\n\nThe batch was late because the vendor missed the cut-off.\n\n" +
		"> [!NOTE]\n> The vendor missed the cut-off.\n\n```\nThey did not log it.\n```\n"
	if _, c := vagueFor(t, text, withCountedSection); !c.Pass || !c.Advisory {
		t.Fatalf("want it quiet: %+v", c)
	}
}

// The genre's own vague words are still listed alongside the new findings.
func TestVagueWords_StillListsTheGenreVagueWords(t *testing.T) {
	text := docFrame + "# Six themes\n\nWe will leverage this.\n"
	_, c := vagueFor(t, text, func(g *genres.Genre) { g.VagueWords = []string{"leverage"} })
	if c.Pass || !detailHas(c, `"leverage": 1`) || !detailHas(c, "Six themes") {
		t.Fatalf("want both the vague word and the count heading: %+v", c)
	}
}

// A dummy "It" ("It took 41 minutes") stands for nothing earlier, so a section
// opening on one isn't pointing back.
func TestVagueWords_QuietOnADummyItOpener(t *testing.T) {
	text := docFrame + "# Pager log\n\nIt took 41 minutes to page the owner.\n\n# Migration\n\nIt takes about three weeks to move a region.\n"
	if _, c := vagueFor(t, text, nil); !c.Pass || !c.Advisory {
		t.Fatalf("want a dummy It quiet: %+v", c)
	}
}

// A date line near the top isn't a paragraph the next section can point back
// at, so a summary right after it is the document's first real paragraph.
func TestVagueWords_QuietOnASummaryAfterADateLine(t *testing.T) {
	text := "# Monthly review\n\nUpdated 3 December 2026\n\n# Purpose\n\nThis is the November review of vendor spend.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	if _, c := vagueFor(t, text, nil); !c.Pass || !c.Advisory {
		t.Fatalf("want a summary after a date line quiet: %+v", c)
	}
	// A real sentence that holds a date is a paragraph like any other.
	text = "# Monthly review\n\nThe vendor shipped on 2 November 2026.\n\n# Purpose\n\nThey missed the cut-off.\n\n# Approach\n\nShip it.\n\n# Risks\n\nSmall risk.\n"
	if _, c := vagueFor(t, text, nil); c.Pass || !detailHas(c, "They missed the cut-off.") {
		t.Fatalf("want the opener after a dated sentence flagged: %+v", c)
	}
}

// A presentation script is spoken, so its openings ("That's the backdrop.")
// are transitions, not stranded pronouns. The same text in another genre is
// flagged.
func TestVagueWords_QuietOnAPresentationScript(t *testing.T) {
	text := docFrame + "# Backdrop\n\nThat's the backdrop for tonight.\n\n# Queue\n\nThis is where the queue comes in.\n"
	if _, c := vagueFor(t, text, func(g *genres.Genre) { g.ID = "presentation-script" }); !c.Pass {
		t.Fatalf("want a script's spoken openings quiet: %+v", c)
	}
	if _, c := vagueFor(t, text, nil); c.Pass {
		t.Fatalf("want the same text flagged in a written genre: %+v", c)
	}
}

// A callout's marker line ("> [!NOTE]") isn't its first word.
func TestVagueWords_FlagsACalloutThatOpensAfterItsMarker(t *testing.T) {
	text := docFrame + "> [!NOTE]\n> This changes the schedule.\n"
	if _, c := vagueFor(t, text, nil); c.Pass || !detailHas(c, "This changes the schedule.") {
		t.Fatalf("want the callout flagged: %+v", c)
	}
}

// The spoken-openings skip keys on the genre id "presentation-script"; this
// pins that the shipped genres file still has that id, so a rename fails here.
func TestVagueWords_PresentationScriptIDExists(t *testing.T) {
	set, err := genres.Default()
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Genres) == 0 {
		t.Skip("no genres embedded")
	}
	if _, ok := set.Lookup("presentation-script"); !ok {
		t.Fatal(`no genre "presentation-script" in the shipped genres file; update the skip in document.go`)
	}
}
