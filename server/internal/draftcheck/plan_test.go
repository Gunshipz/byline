package draftcheck

import (
	"encoding/json"
	"strings"
	"testing"

	"byline/internal/genres"
)

// planChecks runs PlanCheck's testable core against defaultGenres(), for
// tests that don't need a fixture genre set.
func planChecks(spec Spec) (bool, []Check) {
	specBytes, _ := json.Marshal(spec)
	pass, checks, err := PlanCheck(specBytes)
	if err != nil {
		panic(err)
	}
	return pass, checks
}

func TestPlanCheck_UnknownKindFailsAlone(t *testing.T) {
	pass, checks := planChecks(Spec{Kind: "poem", Reader: "Sam"})
	if pass {
		t.Fatal("want fail")
	}
	if len(checks) != 1 || checks[0].Name != "kind" || checks[0].Pass {
		t.Fatalf("%+v", checks)
	}
}

func TestPlanCheckWith_CleanMessagePasses(t *testing.T) {
	spec := caseByName("clean draft passes").Spec // reader, 3 questions, budget 350, a full sectionMap
	checks := planCheckWith(spec, &genres.Set{})
	names := []string{"kind", "reader declared", "reader questions declared (2-6)", "decision declared", "section map declared", "budget declared"}
	for i, c := range checks {
		if c.Name != names[i] || !c.Pass {
			t.Fatalf("check %d: %+v", i, c)
		}
	}
	if len(checks) != len(names) {
		t.Fatalf("%+v", checks)
	}
}

func TestPlanCheckWith_NoReaderFails(t *testing.T) {
	spec := caseByName("clean draft passes").Spec
	spec.Reader = ""
	checks := planCheckWith(spec, &genres.Set{})
	c := checkNamed2(t, checks, "reader declared")
	if c.Pass {
		t.Fatal(c)
	}
}

func TestPlanCheckWith_TooFewReaderQuestionsFails(t *testing.T) {
	spec := caseByName("clean draft passes").Spec
	spec.Questions = []string{"only one"}
	checks := planCheckWith(spec, &genres.Set{})
	c := checkNamed2(t, checks, "reader questions declared")
	if c.Pass {
		t.Fatal(c)
	}
}

func TestPlanCheckWith_NilSectionMapFails(t *testing.T) {
	spec := caseByName("clean draft passes").Spec
	spec.SectionMap = nil
	checks := planCheckWith(spec, &genres.Set{})
	c := checkNamed2(t, checks, "section map declared")
	if c.Pass || c.Detail[0] != "spec has no sectionMap; declare which question each section answers, or set it to {} for a short unsectioned message" {
		t.Fatal(c)
	}
}

func TestPlanCheckWith_EmptySectionMapPasses(t *testing.T) {
	spec := caseByName("clean draft passes").Spec
	spec.SectionMap = docSectionMap()
	checks := planCheckWith(spec, &genres.Set{})
	c := checkNamed2(t, checks, "section map declared")
	if !c.Pass {
		t.Fatal(c)
	}
}

func TestPlanCheckWith_SectionMapBadQuestionNumberFails(t *testing.T) {
	spec := caseByName("clean draft passes").Spec
	spec.SectionMap = docSectionMap("Why it's realistic", 1, "Planning time", 99, "What it costs the team", 3)
	checks := planCheckWith(spec, &genres.Set{})
	c := checkNamed2(t, checks, "section map declared")
	if c.Pass {
		t.Fatal(c)
	}
}

func TestPlanCheckWith_SectionMapMissingQuestionCoverageFails(t *testing.T) {
	spec := caseByName("clean draft passes").Spec
	// Drops question 3's section: mapped is non-empty, so checkWith's own
	// shortForm exception can never apply, and this is a guaranteed
	// checkWith failure regardless of the draft.
	spec.SectionMap = docSectionMap("Why it's realistic", 1, "Planning time", 2)
	checks := planCheckWith(spec, &genres.Set{})
	c := checkNamed2(t, checks, "section map declared")
	if c.Pass {
		t.Fatal(c)
	}
}

// Round 5 change 2: decision is optional, so planDecisionCheck only
// echoes it back for the person to confirm, and never fails either way.
func TestPlanDecisionCheck_EchoesDecisionOrSaysNone(t *testing.T) {
	spec := caseByName("clean draft passes").Spec
	checks := planCheckWith(spec, &genres.Set{})
	c := checkNamed2(t, checks, "decision declared")
	if !c.Pass || c.Detail[0] != "no decision declared" {
		t.Fatal(c)
	}

	spec.Decision = "whether to book the temps before Friday"
	checks = planCheckWith(spec, &genres.Set{})
	c = checkNamed2(t, checks, "decision declared")
	if !c.Pass || c.Detail[0] != "decision: whether to book the temps before Friday" {
		t.Fatal(c)
	}
}

func TestPlanCheckWith_NonPositiveBudgetFails(t *testing.T) {
	spec := caseByName("clean draft passes").Spec
	spec.Budget = 0
	checks := planCheckWith(spec, &genres.Set{})
	c := checkNamed2(t, checks, "budget declared")
	if c.Pass {
		t.Fatal(c)
	}
}

func TestPlanCheckWith_DocumentUnknownGenreFailsButOtherChecksStillRun(t *testing.T) {
	spec := Spec{Kind: "document", Genre: "not-a-genre", Reader: "Sam",
		Questions: []string{"q1", "q2"}, Budget: 100, SectionMap: docSectionMap("Purpose", 1, "Approach", 2)}
	checks := planCheckWith(spec, docGenre(nil))
	g := checkNamed2(t, checks, "genre")
	if g.Pass {
		t.Fatal(g)
	}
	r := checkNamed2(t, checks, "reader declared")
	if !r.Pass {
		t.Fatalf("genre failing should not block the reader check: %+v", r)
	}
}

func TestPlanCheckWith_DocumentMissingRequiredSectionFails(t *testing.T) {
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Sam",
		Questions: []string{"q1", "q2"}, Budget: 100, SectionMap: docSectionMap("Purpose", 1, "Approach", 2)}
	// docGenre's "memo" requires Purpose, Approach AND Risks; Risks has no
	// entry in sectionMap.
	checks := planCheckWith(spec, docGenre(nil))
	c := checkNamed2(t, checks, "genre's required sections in sectionMap")
	if c.Pass {
		t.Fatal(c)
	}
}

// When the person's request already told the plan
// no section headings are coming (spec.NoHeadings), the plan check must
// not fail a document for not mapping sections it was just told not to
// write.
func TestPlanCheckWith_DocumentMissingRequiredSectionPassesWithNoHeadings(t *testing.T) {
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Sam",
		Questions: []string{"q1", "q2"}, Budget: 100, SectionMap: docSectionMap(), NoHeadings: true}
	checks := planCheckWith(spec, docGenre(nil))
	c := checkNamed2(t, checks, "genre's required sections in sectionMap")
	if !c.Pass {
		t.Fatal(c)
	}
}

func TestPlanCheckWith_DocumentBudgetOverGenreLimitFails(t *testing.T) {
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Sam",
		Questions: []string{"q1", "q2", "q3"}, Budget: 1000,
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	set := docGenre(func(g *genres.Genre) { g.MaxBodyWords = 300 })
	checks := planCheckWith(spec, set)
	c := checkNamed2(t, checks, "budget declared")
	if c.Pass {
		t.Fatal(c)
	}
}

func TestPlanCheckWith_DocumentCleanPasses(t *testing.T) {
	spec := Spec{Kind: "document", Genre: "memo", Reader: "Sam",
		Questions: []string{"q1", "q2", "q3"}, Budget: 300,
		SectionMap: docSectionMap("Purpose", 1, "Approach", 2, "Risks", 3)}
	set := docGenre(func(g *genres.Genre) { g.MaxBodyWords = 300 })
	pass, checks := func() (bool, []Check) {
		c := planCheckWith(spec, set)
		p := true
		for _, ch := range c {
			if !ch.Pass {
				p = false
			}
		}
		return p, c
	}()
	if !pass {
		t.Fatalf("%+v", checks)
	}
}

// checkNamed2 is checkNamed for a bare []Check slice instead of a Result
// (PlanCheck has no Result to wrap its checks in).
func checkNamed2(t *testing.T, checks []Check, prefix string) Check {
	t.Helper()
	for _, c := range checks {
		if strings.HasPrefix(c.Name, prefix) {
			return c
		}
	}
	var names []string
	for _, c := range checks {
		names = append(names, c.Name)
	}
	t.Fatalf("no check named %q among %v", prefix, names)
	return Check{}
}

// TestPlanCheck_CatchesEverySpecOnlyDraftcheckFailure is the task's own
// success test: for each spec mutation below, checkWith fails a fixture
// draft purely because of the spec (the draft itself never changes, and
// each mutation's own failing check doesn't depend on the draft's
// content), so PlanCheck must fail it first, before any draft exists.
func TestPlanCheck_CatchesEverySpecOnlyDraftcheckFailure(t *testing.T) {
	base := caseByName("clean draft passes")
	mutate := []struct {
		name string
		fn   func(Spec) Spec
	}{
		{"unknown kind", func(s Spec) Spec { s.Kind = "poem"; return s }},
		{"too few reader questions", func(s Spec) Spec { s.Questions = []string{"only one"}; return s }},
		{"nil sectionMap", func(s Spec) Spec { s.SectionMap = nil; return s }},
		{"sectionMap bad question number", func(s Spec) Spec {
			s.SectionMap = docSectionMap("Why it's realistic", 1, "Planning time", 99, "What it costs the team", 3)
			return s
		}},
		{"sectionMap missing question coverage", func(s Spec) Spec {
			s.SectionMap = docSectionMap("Why it's realistic", 1, "Planning time", 2)
			return s
		}},
	}
	for _, m := range mutate {
		t.Run(m.name, func(t *testing.T) {
			spec := m.fn(base.Spec)
			if r := checkWith(base.Draft, spec, &genres.Set{}); r.Pass {
				t.Fatalf("test setup assumption failed: checkWith still passes for %q", m.name)
			}
			pass, checks := planChecks(spec)
			if pass {
				t.Fatalf("PlanCheck passed for %q, want fail (checks: %+v)", m.name, checks)
			}
		})
	}
}
