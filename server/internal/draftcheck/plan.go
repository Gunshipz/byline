package draftcheck

import (
	"encoding/json"
	"fmt"
	"strings"

	"byline/internal/genres"
	"byline/internal/rules"
	"byline/internal/textutil"
)

// PlanCheck checks spec -- parsed the same way Run parses a draftcheck
// spec, including its lenient budget and sectionMap handling -- before
// any draft exists, using Byline's embedded genre set. It never writes a
// pass record: there is no draft yet to write one for. checks carries
// Result.Checks' own shape; pass is true only when every check passed.
func PlanCheck(spec []byte) (pass bool, checks []Check, err error) {
	var s Spec
	if err := json.Unmarshal(stripBOM(spec), &s); err != nil {
		return false, nil, err
	}
	checks = planCheckWith(s, defaultGenres())
	pass = true
	for _, c := range checks {
		if !c.Pass {
			pass = false
		}
	}
	return pass, checks, nil
}

// planCheckWith is PlanCheck's testable core: set lets a test feed a
// fixture genre set instead of the embedded one.
func planCheckWith(s Spec, set *genres.Set) []Check {
	if !validKind(s.Kind) {
		return []Check{unknownKindCheck(s.Kind)}
	}
	kind := s.Kind
	if kind == "" {
		kind = "message"
	}
	checks := []Check{{Name: "kind", Pass: true, Detail: []string{fmt.Sprintf("kind: %s", kind)}}}

	var genre *genres.Genre
	if s.Kind == "document" {
		gc, g := genreCheck(s.Genre, set)
		checks = append(checks, gc)
		genre = g
	}

	qMin, qMax := questionRange(s.Kind)
	checks = append(checks,
		planReaderCheck(s.Reader),
		readerQuestionsCheck(s.Questions, qMin, qMax),
		planDecisionCheck(s.Decision),
		sectionMapPlanCheck(s.Questions, s.SectionMap),
	)
	if genre != nil {
		checks = append(checks, requiredSectionsMappedCheck(genre, s.SectionMap, s.NoHeadings))
	}
	checks = append(checks, planBudgetCheck(s.Budget, genre))
	return checks
}

// questionRange gives readerQuestionsCheck's own allowed range for kind:
// the same 2-6, 1-6 and 2-10 checkMessage, checkReply and checkDocument
// already use.
func questionRange(kind string) (min, max int) {
	switch kind {
	case "reply":
		return 1, 6
	case "document":
		return 2, 10
	default:
		return 2, 6
	}
}

// planReaderCheck is PlanCheck's "a reader" check: draftcheck's own
// checks never require spec.Reader (an empty one prints as
// "(unspecified)"), but a plan with no named reader is a planning mistake
// worth catching before anything is drafted.
func planReaderCheck(reader string) Check {
	if strings.TrimSpace(reader) == "" {
		return Check{Name: "reader declared", Detail: []string{"spec has no reader; name who this is for"}}
	}
	return Check{Name: "reader declared", Pass: true, Detail: []string{fmt.Sprintf("reader: %s", reader)}}
}

// planDecisionCheck is PlanCheck's "decision declared" check: decision is
// optional (round 5 change 2 -- a source has to name a pending decision
// before the plan has one), so this only echoes it back for the person to
// confirm before drafting, and never fails.
func planDecisionCheck(decision string) Check {
	if strings.TrimSpace(decision) == "" {
		return Check{Name: "decision declared", Pass: true, Detail: []string{"no decision declared"}}
	}
	return Check{Name: "decision declared", Pass: true, Detail: []string{fmt.Sprintf("decision: %s", decision)}}
}

// sectionMapPlanCheck is checkSectionMap's planning-time view: everything
// it requires that depends on the spec alone, never on a draft's own
// headers (which don't exist yet at plan time). A nil sectionMap always
// fails, the same as checkSectionMap's own nil case. Once sectionMap has
// at least one entry, checkSectionMap's shortForm exception (an empty
// map, no headers) can never apply, so every entry must map to one of
// the declared questions and every question must have an entry mapping
// to it -- both guaranteed draftcheck failures regardless of the draft,
// so PlanCheck catches them here first. An empty sectionMap ({}) itself
// passes: whether that turns out short-form depends on the draft's own
// headers, not the spec.
func sectionMapPlanCheck(questions []string, sectionMap *rules.Object) Check {
	if sectionMap == nil {
		return Check{Name: "section map declared", Detail: []string{
			"spec has no sectionMap; declare which question each section answers, or set it to {} for a short unsectioned message"}}
	}
	var mapped []string
	for _, kv := range *sectionMap {
		mapped = append(mapped, kv.Key)
	}

	var problems []string
	answered := map[float64]bool{}
	for _, m := range mapped {
		qi, ok := sectionMapNumber(sectionMap, m)
		if !ok || qi < 1 || qi > float64(len(questions)) {
			problems = append(problems, fmt.Sprintf("section \"%s\" maps to question %s, which is not one of the %d declared", m, sectionMapDisplay(sectionMap, m), len(questions)))
			continue
		}
		answered[qi] = true
	}
	if len(mapped) > 0 {
		for i, q := range questions {
			if !answered[float64(i+1)] {
				problems = append(problems, fmt.Sprintf(`question %d ("%s") has no section answering it`, i+1, q))
			}
		}
	}

	if len(problems) > 0 {
		return Check{Name: "section map declared", Pass: false, Detail: problems}
	}
	if len(mapped) == 0 {
		return Check{Name: "section map declared", Pass: true, Detail: []string{"empty sectionMap declared (short, unsectioned draft)"}}
	}
	return Check{Name: "section map declared", Pass: true, Detail: []string{fmt.Sprintf("%d section(s), each mapped to a declared question", len(mapped))}}
}

// requiredSectionsMappedCheck is PlanCheck's "for a document" sections
// check: every one of genre's required sections needs an entry in
// sectionMap (matched by name or alias, matchesSection's own rule). The
// structure check's "required sections in order" can't run yet -- order
// needs the draft's real headings -- so this checks presence only.
//
// noHeadings is spec.NoHeadings: with no headings coming, there's
// nothing to map a section to in sectionMap either (same reason
// requiredSectionsInOrderCheck skips its own heading match), so this
// passes instead of telling the model to plan sections it was just told
// not to write.
func requiredSectionsMappedCheck(genre *genres.Genre, sectionMap *rules.Object, noHeadings bool) Check {
	if noHeadings {
		return Check{Name: "genre's required sections in sectionMap", Pass: true, Detail: []string{"no section headings requested; not checked"}}
	}
	var missing []string
	n := 0
	for _, sec := range genre.Sections {
		if !sec.Required {
			continue
		}
		n++
		found := false
		if sectionMap != nil {
			for _, kv := range *sectionMap {
				if matchesSection(kv.Key, sec) {
					found = true
					break
				}
			}
		}
		if !found {
			missing = append(missing, sec.Name)
		}
	}
	if len(missing) > 0 {
		var detail []string
		for _, m := range missing {
			detail = append(detail, fmt.Sprintf("required section %q is missing from sectionMap", m))
		}
		return Check{Name: "genre's required sections in sectionMap", Pass: false, Detail: detail}
	}
	return Check{Name: "genre's required sections in sectionMap", Pass: true, Detail: []string{fmt.Sprintf("%d required section(s) mapped", n)}}
}

// planBudgetCheck is PlanCheck's budget check: draftcheck's own
// budgetCheck treats a zero budget as "no limit" and never fails on it,
// but a plan with no budget at all is a planning mistake worth catching
// here, before any draft exists -- so this requires a positive one. For a
// document whose genre resolved, the budget must also fit inside the
// genre's own maxBodyWords cap (when it sets one).
func planBudgetCheck(budget float64, genre *genres.Genre) Check {
	if budget <= 0 {
		return Check{Name: "budget declared", Detail: []string{"spec has no positive word budget; declare one before drafting"}}
	}
	detail := []string{fmt.Sprintf("budget: %s", textutil.FormatNum(budget))}
	if genre != nil && genre.MaxBodyWords > 0 && budget > float64(genre.MaxBodyWords) {
		detail = append(detail, fmt.Sprintf("over the genre's %d-word limit", genre.MaxBodyWords))
		return Check{Name: "budget declared", Pass: false, Detail: detail}
	}
	return Check{Name: "budget declared", Pass: true, Detail: detail}
}
