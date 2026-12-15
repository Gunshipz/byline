package draftcheck

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"byline/internal/genres"
	"byline/internal/textutil"
)

// mdHeading is one Markdown "#" heading found in a document: its level
// (the number of "#"s), its text, and its byte offsets in the normalized
// text (start at the "#", end right after the heading line's newline, or
// len(text) for the last line).
type mdHeading struct {
	level int
	text  string
	start int
	end   int
}

var mdHeadingRe = regexp.MustCompile(`(?m)^(#{1,6})[ \t]+(.+?)[ \t]*$`)

// mdHeadings finds every Markdown "#" heading in text, in document order.
func mdHeadings(text string) []mdHeading {
	var out []mdHeading
	for _, m := range mdHeadingRe.FindAllStringSubmatchIndex(text, -1) {
		level := m[3] - m[2]
		h := mdHeading{level: level, text: text[m[4]:m[5]], start: m[0]}
		end := m[1]
		if end < len(text) && text[end] == '\n' {
			end++
		}
		h.end = end
		out = append(out, h)
	}
	return out
}

// topLevelHeadings picks out the headings that count as this document's
// top level. Appendix headings don't decide the level: among the rest,
// it's the smallest heading level used, unless exactly one heading sits
// at that level and it's the first heading in the document -- then that
// one is the title, and the next level up is the top level instead. An
// appendix heading at any level also counts as top level, so an appendix
// always ends the body, whatever heading level it's written at.
func topLevelHeadings(all []mdHeading, isAppendix func(string) bool) []mdHeading {
	var body []mdHeading
	for _, h := range all {
		if !isAppendix(h.text) {
			body = append(body, h)
		}
	}
	if len(body) == 0 {
		body = all
	}
	if len(body) == 0 {
		return nil
	}
	levels := map[int]bool{}
	for _, h := range body {
		levels[h.level] = true
	}
	sorted := make([]int, 0, len(levels))
	for l := range levels {
		sorted = append(sorted, l)
	}
	sort.Ints(sorted)

	top := sorted[0]
	atTop := 0
	for _, h := range body {
		if h.level == top {
			atTop++
		}
	}
	if atTop == 1 && body[0].level == top && all[0].start == body[0].start && len(sorted) > 1 {
		top = sorted[1]
	}

	var out []mdHeading
	for _, h := range all {
		if h.level == top || isAppendix(h.text) {
			out = append(out, h)
		}
	}
	return out
}

// isAppendixHeading reports whether heading matches one of genre's
// appendixAliases.
func isAppendixHeading(genre *genres.Genre, heading string) bool {
	for _, a := range genre.AppendixAliases {
		if genres.MatchesAlias(heading, a) {
			return true
		}
	}
	return false
}

// matchingSection returns the first of genre's sections whose name or
// alias matches heading, or nil.
func matchingSection(genre *genres.Genre, heading string) *genres.Section {
	for i := range genre.Sections {
		sec := &genre.Sections[i]
		if genres.MatchesAlias(heading, sec.Name) {
			return sec
		}
		for _, a := range sec.Aliases {
			if genres.MatchesAlias(heading, a) {
				return sec
			}
		}
	}
	return nil
}

// enclosingTopHeading returns the last of top whose start is at or before
// pos, or nil when pos comes before every top-level heading. top must be
// in document order.
func enclosingTopHeading(top []mdHeading, pos int) *mdHeading {
	var cur *mdHeading
	for i := range top {
		if top[i].start <= pos {
			cur = &top[i]
		} else {
			break
		}
	}
	return cur
}

// sectionWords returns the word count of top[i]'s own content: from the
// end of its heading line to the start of the next top-level heading, or
// the end of text when it's the last one.
func sectionWords(text string, top []mdHeading, i int) int {
	start := top[i].end
	end := len(text)
	if i+1 < len(top) {
		end = top[i+1].start
	}
	if start > end {
		start = end
	}
	return len(words(text[start:end]))
}

// knownGenreIDs lists set's genre ids, in order, for an unknown-genre
// failure message.
func knownGenreIDs(set *genres.Set) []string {
	ids := make([]string, len(set.Genres))
	for i, g := range set.Genres {
		ids[i] = g.ID
	}
	return ids
}

// genreCheck resolves genreName through set the way checkDocument always
// has: no genres embedded, or genreName matching none of them, each fail
// with their own plain message; a match passes, naming the genre. Shared
// by checkDocument and PlanCheck, so a genre that fails one fails the
// other the same way.
func genreCheck(genreName string, set *genres.Set) (Check, *genres.Genre) {
	if set == nil || len(set.Genres) == 0 {
		return Check{Name: "genre", Detail: []string{"This copy of Byline has no document guides; write it as a structured message (kind: message)."}}, nil
	}
	genre, ok := set.Lookup(genreName)
	if !ok {
		return Check{Name: "genre", Detail: []string{fmt.Sprintf("%q is not a known genre; known genres: %s", genreName, strings.Join(knownGenreIDs(set), ", "))}}, nil
	}
	return Check{Name: "genre", Pass: true, Detail: []string{fmt.Sprintf("genre: %s", genre.Name)}}, genre
}

// checkDocument is kind "document". It resolves spec.Genre through set,
// then runs every check draftcheck.mjs's five checks already run (budget
// scoped to body words, the section map scoped to this document's own
// top-level, non-appendix headings), plus three hard checks genres.json
// drives (required sections in order, length, no bullets in narrative),
// a fourth genres.json-driven hard check when the genre sets
// requiresRecommendation (the Purpose and Proposal sections each hold a
// plain recommendation), one fixed hard check (a Next Steps or Action
// Items section names a real owner, never a placeholder), and four
// advisory ones (vague words, undefined acronyms, long sentences,
// unreferenced appendices).
func checkDocument(text string, spec Spec, set *genres.Set) Result {
	gc, genre := genreCheck(spec.Genre, set)
	if !gc.Pass {
		return Result{Reader: spec.Reader, Checks: []Check{gc}}
	}

	text = textutil.Normalize(text)
	text = stripMeta(text)

	// Code in a fenced block is blanked out (same length, so positions
	// still line up with text) before looking for headings and bullets.
	// killListCheck's own paragraphs are cut from this masked text too
	// (not text): a cut name sitting inside an unrelated code example
	// was never revived prose, and this is a hard check, same reason as
	// lengthLimitsCheck, namedOwnersCheck and persuasionCheck.
	masked := maskCodeFences(text)
	paras := paragraphs(masked)
	all := mdHeadings(masked)
	top := topLevelHeadings(all, func(h string) bool { return isAppendixHeading(genre, h) })

	appendixIdx := -1
	for i, h := range top {
		if isAppendixHeading(genre, h.text) {
			appendixIdx = i
			break
		}
	}
	bodyEnd := len(text)
	if appendixIdx >= 0 {
		bodyEnd = top[appendixIdx].start
	}
	maskedBody := masked[:bodyEnd]
	// Word counts (the hard body and per-section limits, same as the
	// advisory checks below) are taken from maskedBody, not body: fenced
	// code isn't prose, and a code-heavy document shouldn't be able to
	// trip its own length limit on code it isn't scored on elsewhere
	// (review finding).
	bodyWC := len(words(maskedBody))

	var sectionHeaders []string
	for _, h := range top {
		if !isAppendixHeading(genre, h.text) {
			sectionHeaders = append(sectionHeaders, h.text)
		}
	}

	intent := spec.Intent
	if intent == "" {
		intent = genre.Intent
	}

	checks := []Check{
		gc,
		killListCheck(paras, spec.KillList),
		budgetCheck(bodyWC, spec.Budget, "body words"),
		readerQuestionsCheck(spec.Questions, 2, 10),
		sectionsCheck(sectionHeaders, spec.Questions, spec.SectionMap),
		// maskedBody, not text: persuasionCheck is a hard check, and a
		// persuasion-sounding word inside a fenced code block or a quoted
		// appendix excerpt shouldn't fail it, same reason lengthLimitsCheck
		// and namedOwnersCheck read masked text (review finding).
		persuasionCheck(maskedBody, intent),
		requiredSectionsInOrderCheck(genre, top, spec.NoHeadings),
		lengthLimitsCheck(masked, genre, top, bodyWC),
		noBulletsInNarrativeCheck(masked, genre, top),
		namedOwnersCheck(masked, top),
		vagueWordsCheck(maskedBody, genre),
		undefinedAcronymsCheck(maskedBody, set, genre),
		longSentencesCheck(maskedBody, genre.SentenceCap),
		// maskedBody, not body: an "Appendix A" mention sitting only
		// inside a fenced code example isn't a real cross-reference,
		// same reason every other body-scoped check above reads masked
		// text (review finding).
		unreferencedAppendicesCheck(maskedBody, genre, top),
		// masked, not maskedBody: a date or a confidentiality marking
		// commonly sits in a footer or front matter the appendix cut
		// would otherwise exclude, so these two read the whole document.
		dateCheck(masked),
	}
	// Only a genre whose own guide asks for the marking is checked for it.
	if genre.RequiresConfidentialityMarking {
		checks = append(checks, confidentialityMarkingCheck(masked, set))
	}
	if genre.RequiresRecommendation {
		// masked, not text: this is a hard check too, so an example
		// recommend/propose word or hedge inside a fenced code block in
		// Purpose or Proposal shouldn't decide it (same gap as the other
		// hard checks above).
		checks = append(checks, recommendationCheck(genre, masked, top, spec.NoHeadings))
	}
	return finishResult(spec.Reader, text, bodyWC, checks)
}

// requiredSectionsInOrderCheck is hard check 1: each required genre
// section's first matching top-level, non-appendix heading must exist,
// and those positions must rise in the genre's own order. Extra sections
// may sit between them.
//
// noHeadings is spec.NoHeadings: the person's own request explicitly
// asked for no section headings, so a genre's
// required sections can never show up as the literal headings this
// check otherwise looks for. The check passes instead of blocking a
// draft that correctly kept the format the person asked for; the
// genre's other hard checks (budget, bullets, length) still run on the
// full body either way.
func requiredSectionsInOrderCheck(genre *genres.Genre, top []mdHeading, noHeadings bool) Check {
	if noHeadings {
		return Check{Name: "required sections in order", Pass: true, Detail: []string{"no section headings requested; not checked by heading"}}
	}
	var sectionHeadings []mdHeading
	for _, h := range top {
		if !isAppendixHeading(genre, h.text) {
			sectionHeadings = append(sectionHeadings, h)
		}
	}

	var missing, outOfOrder []string
	lastPos, lastName := -1, ""
	for _, sec := range genre.Sections {
		if !sec.Required {
			continue
		}
		pos := -1
		for i, h := range sectionHeadings {
			if matchesSection(h.text, sec) {
				pos = i
				break
			}
		}
		if pos == -1 {
			missing = append(missing, sec.Name)
			continue
		}
		if pos <= lastPos {
			outOfOrder = append(outOfOrder, fmt.Sprintf("%q comes before the required %q", sec.Name, lastName))
			continue
		}
		lastPos, lastName = pos, sec.Name
	}

	var detail []string
	for _, m := range missing {
		detail = append(detail, fmt.Sprintf("required section %q is missing", m))
	}
	detail = append(detail, outOfOrder...)
	pass := len(missing) == 0 && len(outOfOrder) == 0
	if pass {
		n := 0
		for _, sec := range genre.Sections {
			if sec.Required {
				n++
			}
		}
		detail = []string{fmt.Sprintf("%d required section(s), in order", n)}
	}
	return Check{Name: "required sections in order", Pass: pass, Detail: detail}
}

func matchesSection(heading string, sec genres.Section) bool {
	if genres.MatchesAlias(heading, sec.Name) {
		return true
	}
	for _, a := range sec.Aliases {
		if genres.MatchesAlias(heading, a) {
			return true
		}
	}
	return false
}

// lengthLimitsCheck is hard check 2: the body word count at or under the
// genre's maxBodyWords (when above 0), and every section with a maxWords
// above 0 at or under its own cap. masked is the code-fence-blanked text
// (checkDocument's own "masked", matching bodyWC and every advisory
// check below), so fenced code never counts toward a length limit.
func lengthLimitsCheck(masked string, genre *genres.Genre, top []mdHeading, bodyWC int) Check {
	pass := true
	var detail []string

	detail = append(detail, fmt.Sprintf("body: %d word(s)", bodyWC))
	if genre.MaxBodyWords > 0 && bodyWC > genre.MaxBodyWords {
		pass = false
		detail[len(detail)-1] += fmt.Sprintf(", over the %d-word limit by %d", genre.MaxBodyWords, bodyWC-genre.MaxBodyWords)
	}

	for _, sec := range genre.Sections {
		if sec.MaxWords <= 0 {
			continue
		}
		idx := -1
		for i, h := range top {
			if matchesSection(h.text, sec) {
				idx = i
				break
			}
		}
		if idx == -1 {
			continue
		}
		wc := sectionWords(masked, top, idx)
		line := fmt.Sprintf("%q: %d word(s)", sec.Name, wc)
		if wc > sec.MaxWords {
			pass = false
			line += fmt.Sprintf(", over the %d-word limit by %d", sec.MaxWords, wc-sec.MaxWords)
		}
		detail = append(detail, line)
	}

	return Check{Name: "within the genre's length limits", Pass: pass, Detail: detail}
}

// ownerSectionAliases are the generic heading names a Next Steps or
// Action Items section is matched against, independent of whether the
// document's own genre defines either as one of its sections.
var ownerSectionAliases = []string{"next steps", "next step", "action items", "action item"}

// placeholderOwnerRe matches a placeholder standing in for a real owner
// or date on a next step or action item: TBD/TBC, "to be
// confirmed/assigned/determined", or "unassigned". [documents.md,
// "Owners and dates on next steps"]
var placeholderOwnerRe = regexp.MustCompile(`(?i)\bTB[DC]\b|\bto be (?:confirmed|assigned|determined)\b|\bunassigned\b`)

// namedOwnersCheck is hard check 4: a Next Steps or Action Items
// section's own content -- found the same way sectionWords finds a
// section's content -- must never carry a placeholder in place of a
// real, named owner or date. text is the masked, code-fence-blanked
// text (checkDocument's own "masked", matching every other hard check
// here), so an example "TBD" inside a code block or quoted sample
// can't trip this check (review finding).
func namedOwnersCheck(text string, top []mdHeading) Check {
	var hits []string
	for i, h := range top {
		isOwnerSection := false
		for _, a := range ownerSectionAliases {
			if genres.MatchesAlias(h.text, a) {
				isOwnerSection = true
				break
			}
		}
		if !isOwnerSection {
			continue
		}
		end := len(text)
		if i+1 < len(top) {
			end = top[i+1].start
		}
		for _, m := range placeholderOwnerRe.FindAllString(text[h.end:end], -1) {
			hits = append(hits, fmt.Sprintf("%q in %q", m, h.text))
		}
	}
	if len(hits) == 0 {
		return Check{Name: "next steps name a real owner, not a placeholder", Pass: true, Detail: []string{"none found"}}
	}
	return Check{Name: "next steps name a real owner, not a placeholder", Pass: false, Detail: hits}
}

// recommendationStatedRe matches a sentence that states a recommendation
// or proposal, any verb or noun form (recommend, recommends,
// recommendation, propose, proposes, proposal, ...).
var recommendationStatedRe = regexp.MustCompile(`(?i)\b(recommend\w*|propos\w*)\b`)

// recommendationHedgeRe matches a word that walks a recommendation back
// rather than just qualifying its subject.
var recommendationHedgeRe = regexp.MustCompile(`(?i)\b(not|no|cannot|can't|won't|don't|unable)\b`)

// sectionNamed returns the genre section whose Name is exactly name, or
// nil.
func sectionNamed(genre *genres.Genre, name string) *genres.Section {
	for i := range genre.Sections {
		if genre.Sections[i].Name == name {
			return &genre.Sections[i]
		}
	}
	return nil
}

// recommendationHedgePrefix returns the text from the start of the
// clause holding byte position pos up to pos itself (the run after the
// nearest ',' or ';' before pos, or the sentence's own start). Only a
// hedge word there, between the subject and the recommend/propose verb,
// walks back the recommendation itself. A hedge word elsewhere never
// does: not in a different, comma-separated clause ("We recommend
// Option A, not Option B" -- review finding), and not after the verb,
// qualifying the recommended action instead ("We recommend no change",
// "We recommend not delaying" -- review finding).
func recommendationHedgePrefix(sentence string, pos int) string {
	start := strings.LastIndex(sentence[:pos], ",")
	if semi := strings.LastIndex(sentence[:pos], ";"); semi > start {
		start = semi
	}
	return sentence[start+1 : pos]
}

// holdsPlainRecommendation reports whether content has a sentence with a
// recommend/propose word whose clause carries none of
// recommendationHedgeRe's words before that verb.
func holdsPlainRecommendation(content string) bool {
	for _, p := range textutil.SplitSentences(content) {
		for _, loc := range recommendationStatedRe.FindAllStringIndex(p.Text, -1) {
			if !recommendationHedgeRe.MatchString(recommendationHedgePrefix(p.Text, loc[0])) {
				return true
			}
		}
	}
	return false
}

// recommendationCheck is the fourth genres.json-driven hard check, run
// only when the genre sets requiresRecommendation: its Purpose and its
// Proposal sections (found the same way sectionWords finds a section's
// content) must each hold a plain recommendation.
//
// noHeadings is spec.NoHeadings (see requiredSectionsInOrderCheck):
// with no section headings to look a Purpose or a Proposal up by, the
// check instead asks whether the document states a plain recommendation
// anywhere in its body -- looser than the per-section check (it can't
// require the recommendation to appear twice, once framed as the ask
// and once as the call), but it still fails a document that never
// states one at all.
func recommendationCheck(genre *genres.Genre, text string, top []mdHeading, noHeadings bool) Check {
	if noHeadings {
		if holdsPlainRecommendation(text) {
			return Check{Name: "recommends plainly, in Purpose and Proposal", Pass: true, Detail: []string{"no section headings requested; the document states a plain recommendation"}}
		}
		return Check{Name: "recommends plainly, in Purpose and Proposal", Pass: false, Detail: []string{"no section headings requested, and no plain recommendation found anywhere in the document"}}
	}
	var missing []string
	for _, name := range []string{"Purpose", "Proposal"} {
		sec := sectionNamed(genre, name)
		idx := -1
		if sec != nil {
			for i, h := range top {
				if matchesSection(h.text, *sec) {
					idx = i
					break
				}
			}
		}
		found := false
		if idx != -1 {
			end := len(text)
			if idx+1 < len(top) {
				end = top[idx+1].start
			}
			found = holdsPlainRecommendation(text[top[idx].end:end])
		}
		if !found {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return Check{Name: "recommends plainly, in Purpose and Proposal", Pass: true, Detail: []string{"both sections state it"}}
	}
	detail := make([]string, len(missing))
	for i, m := range missing {
		detail[i] = fmt.Sprintf("%q holds no plain recommendation", m)
	}
	return Check{Name: "recommends plainly, in Purpose and Proposal", Pass: false, Detail: detail}
}

var bulletLineRe = regexp.MustCompile(`^\s*[-*•+]\s+\S`)

// noBulletsInNarrativeCheck is hard check 3: a bullet-shaped line counts
// against the check unless the genre allows bullets in narrative, or the
// line sits in an appendix or in a section the genre marks bulletsOK. A
// heading matching no genre section counts as narrative.
func noBulletsInNarrativeCheck(text string, genre *genres.Genre, top []mdHeading) Check {
	if genre.BulletsInNarrative {
		return Check{Name: "no bullets in narrative", Pass: true, Detail: []string{"this genre allows bullets in narrative"}}
	}

	var hits []string
	offset := 0
	for _, line := range strings.Split(text, "\n") {
		lineStart := offset
		offset += len(line) + 1
		if !isBulletLine(line) {
			continue
		}
		if h := enclosingTopHeading(top, lineStart); h != nil {
			if isAppendixHeading(genre, h.text) {
				continue
			}
			if sec := matchingSection(genre, h.text); sec != nil && sec.BulletsOK {
				continue
			}
		}
		hits = append(hits, strings.TrimSpace(line))
	}

	if len(hits) == 0 {
		return Check{Name: "no bullets in narrative", Pass: true, Detail: []string{"no bullets found in narrative sections"}}
	}
	detail := []string{fmt.Sprintf("%d bullet line(s) in narrative sections", len(hits))}
	for _, h := range hits {
		detail = append(detail, fmt.Sprintf("%q", h))
	}
	return Check{Name: "no bullets in narrative", Pass: false, Detail: detail}
}

// wordMatcher builds a case-insensitive, whole-word (or whole-phrase)
// regex for term.
func wordMatcher(term string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(term) + `\b`)
}

// countWordAlt is every number word a heading might use as a count.
const countWordAlt = `one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety|hundred`

// countedWordRe finds a count (a number word, or one to three digits, so a
// year isn't one) and the word after it.
var countedWordRe = regexp.MustCompile(`(?i)\b(\d{1,3}|` + countWordAlt + `)\s+([a-z]+)`)

// notCountedNouns are words that follow a number without being what it
// counts ("one of", "two and"); durationNouns are what a time span counts.
var notCountedNouns = map[string]bool{"of": true, "and": true, "or": true, "to": true, "the": true, "a": true, "an": true,
	"is": true, "in": true, "on": true, "for": true, "with": true, "at": true, "by": true, "than": true, "more": true, "less": true, "per": true}
var durationNouns = map[string]bool{"days": true, "weeks": true, "months": true, "years": true, "hours": true, "minutes": true, "quarters": true}

// isPluralNoun is a rough test: ends in s, but not ss, us or is.
func isPluralNoun(w string) bool {
	return len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && !strings.HasSuffix(w, "is")
}

// headingCountProblem says what is wrong with heading when its label is a
// count, or "" when it's fine. Two shapes: only a count, an optional modifier
// and a plural noun ("Six themes", "Twelve open questions"); or counts
// strung together after commas ("1 Setup: one account, three kinds of file").
// A count that says what it counts ("Three options considered"), a year, a
// numbered section ("2 Results"), a time span and a range stay quiet.
// shortcut: these two shapes in headings only; a count in running prose is
// left to the writing rules. Upgrade if real headings slip through.
func headingCountProblem(heading string) string {
	fields := strings.Fields(strings.Trim(heading, "*_` #"))
	h := strings.Join(fields, " ")
	if n := len(fields); n == 2 || n == 3 {
		last := strings.ToLower(fields[n-1])
		// A digit followed by a capital numbers a section ("2 Results").
		numbered := fields[0][0] >= '0' && fields[0][0] <= '9' && fields[1][0] >= 'A' && fields[1][0] <= 'Z'
		if m := countedWordRe.FindStringSubmatchIndex(h); m != nil && m[0] == 0 && !numbered && isPluralNoun(last) && !durationNouns[last] &&
			(n == 2 || !notCountedNouns[strings.ToLower(fields[1])]) {
			return "the label is a count; use the plain noun, or the items"
		}
	}
	counted := 0
	for i, m := range countedWordRe.FindAllStringSubmatchIndex(h, -1) {
		if notCountedNouns[strings.ToLower(h[m[4]:m[5]])] {
			continue
		}
		// A leading bare number that numbers the section ("1 Setup") isn't a count.
		if i == 0 && m[0] == 0 && h[m[2]] >= '0' && h[m[2]] <= '9' && !isPluralNoun(strings.ToLower(h[m[4]:m[5]])) {
			continue
		}
		counted++
	}
	if counted >= 2 && strings.Contains(h, ",") {
		return "counts strung together in a heading; use the plain noun, or the items"
	}
	return ""
}

// backRefOpeners are the words that, opening a paragraph, stand for something
// in an earlier one; backRefSkip are the words after "this" that name a time or
// the document itself ("This week", "This memo"), which point at nothing earlier.
var backRefOpeners = map[string]bool{"this": true, "these": true, "those": true, "that": true, "it": true,
	"they": true, "them": true, "both": true, "such": true}
var backRefSkip = map[string]bool{"week": true, "month": true, "quarter": true, "year": true, "sprint": true,
	"document": true, "memo": true, "doc": true, "paper": true, "note": true, "plan": true, "page": true, "report": true, "section": true, "proposal": true}

// dummyItVerbs follow a dummy "It" ("It took 41 minutes"), which stands for nothing earlier.
var dummyItVerbs = map[string]bool{"take": true, "takes": true, "took": true, "taking": true}

var firstWordsRe = regexp.MustCompile(`^[^A-Za-z]*([A-Za-z]+)(?:[^A-Za-z]+([A-Za-z]+))?`)
var numberedLineRe = regexp.MustCompile(`^\s*\d+[.)]\s`)
var calloutQuoteRe = regexp.MustCompile(`(?m)^[> \t]+`)
var calloutMarkerRe = regexp.MustCompile(`^\[![A-Za-z]+\]\s*`)

// vagueWordsCheck is advisory check (a): the genre's vagueWords, matched
// whole-word and case-insensitive in the body, with a count for each one
// found. It also lists two wordings that name nothing: a heading whose label
// is a count where a plain noun would do (a genre's own section names, such as
// "Five Whys", are never second-guessed), and a section's first paragraph or a
// callout that opens on a pronoun or demonstrative pointing at an earlier
// paragraph, so it can't stand alone. body is the code-fence-blanked body.
// A presentation script is spoken, so the opener part skips it; a one-line date
// line is not a paragraph the next section can point back at.
// shortcut: the opener part can't tell "This" pointing back from "This" naming
// the document in a later section, and it keys on the genre id "presentation-script"
// (upgrade to a genres.json field if a second spoken genre appears); read each hit.
func vagueWordsCheck(body string, genre *genres.Genre) Check {
	var detail []string
	for _, w := range genre.VagueWords {
		n := len(wordMatcher(w).FindAllString(body, -1))
		if n > 0 {
			detail = append(detail, fmt.Sprintf("%q: %d", w, n))
		}
	}
	for _, h := range mdHeadings(body) {
		if matchingSection(genre, h.text) != nil {
			continue
		}
		if why := headingCountProblem(h.text); why != "" {
			detail = append(detail, fmt.Sprintf("heading %q: %s", h.text, why))
		}
	}
	sectionStart, seenText := false, false
	blocks := paraSplitRe.Split(body, -1)
	if genre.ID == "presentation-script" {
		blocks = nil
	}
	for _, block := range blocks {
		lines := strings.Split(strings.TrimSpace(block), "\n")
		for len(lines) > 0 && isHeadingLine(lines[0]) {
			sectionStart = true
			lines = lines[1:]
		}
		text := strings.TrimSpace(strings.Join(lines, "\n"))
		if text == "" {
			continue
		}
		first := strings.TrimSpace(lines[0])
		callout := strings.HasPrefix(first, ">")
		if !callout && (isBulletLine(first) || isTableLine(first) || numberedLineRe.MatchString(first)) {
			sectionStart, seenText = false, true
			continue
		}
		if callout {
			text = calloutMarkerRe.ReplaceAllString(calloutQuoteRe.ReplaceAllString(text, ""), "")
		} else if !strings.Contains(text, "\n") && len(strings.Fields(text)) <= 12 && !strings.HasSuffix(text, ".") && dateRe.MatchString(text) {
			continue // a date line
		}
		// The document's own first paragraph has nothing before it to point back at.
		if m := firstWordsRe.FindStringSubmatch(text); (sectionStart || callout) && seenText && m != nil &&
			backRefOpeners[strings.ToLower(m[1])] && !backRefSkip[strings.ToLower(m[2])] &&
			!(strings.EqualFold(m[1], "it") && dummyItVerbs[strings.ToLower(m[2])]) {
			detail = append(detail, fmt.Sprintf("%q opens on %q, which points back at an earlier paragraph", excerptAround(text, 0, 0), m[1]))
		}
		sectionStart, seenText = false, true
	}
	found := len(detail) > 0
	if !found {
		detail = []string{"none found"}
	}
	return Check{Name: "vague words", Pass: !found, Detail: detail, Advisory: true}
}

// genericAcronymAllow are common acronyms no document needs to define,
// matched after uppercasing and dropping a trailing plural "s".
var genericAcronymAllow = map[string]bool{
	"US": true, "UK": true, "EU": true, "AI": true, "API": true, "URL": true, "PDF": true,
	"FAQ": true, "CEO": true, "CFO": true, "CTO": true, "VP": true, "SVP": true, "OK": true,
	"ID": true, "IT": true, "HR": true, "UTC": true, "Q1": true, "Q2": true, "Q3": true, "Q4": true,
	"TBD": true, "ASAP": true, "FYI": true,
}

// allCapsWords are ordinary words people type in capitals for emphasis;
// they aren't acronyms, so the acronym advice skips them.
var allCapsWords = map[string]bool{
	"NOT": true, "NEW": true, "NO": true, "YES": true, "ALL": true, "AND": true, "OR": true, "THE": true,
	"FOR": true, "IF": true, "DO": true, "DONE": true, "NOTE": true, "TODO": true, "MUST": true, "ONLY": true,
}

func isAllowedAcronym(token string, extra []string) bool {
	up := strings.ToUpper(token)
	base := strings.TrimSuffix(up, "S")
	if genericAcronymAllow[up] || genericAcronymAllow[base] {
		return true
	}
	for _, e := range extra {
		eu := strings.ToUpper(e)
		if up == eu || base == eu {
			return true
		}
	}
	return false
}

var acronymTokenRe = regexp.MustCompile(`\b[A-Z][A-Z0-9]+s?\b`)

// acronymDefinedAt reports whether the token occupying body[start:end] is
// defined right there: wrapped in its own parens ("(ACR)"), or directly
// followed by " (" and a non-empty parenthetical ("ACR (Annual Cost
// Review)").
func acronymDefinedAt(body string, start, end int) bool {
	if start > 0 && body[start-1] == '(' && end < len(body) && body[end] == ')' {
		return true
	}
	if strings.HasPrefix(body[end:], " (") {
		rest := body[end+2:]
		if idx := strings.IndexByte(rest, ')'); idx > 0 && strings.TrimSpace(rest[:idx]) != "" {
			return true
		}
	}
	return false
}

// excerptAround returns a short, single-line excerpt of body around
// [start,end).
func excerptAround(body string, start, end int) string {
	from := start - 20
	if from < 0 {
		from = 0
	}
	to := end + 40
	if to > len(body) {
		to = len(body)
	}
	for from > 0 && !utf8.RuneStart(body[from]) {
		from--
	}
	for to < len(body) && !utf8.RuneStart(body[to]) {
		to++
	}
	return strings.Join(strings.Fields(body[from:to]), " ")
}

// undefinedAcronymsCheck is advisory check (b): an acronym token whose
// first appearance in the body isn't defined there, and isn't on the
// generic allowlist or the set's own acronymAllow. Lists up to 10.
func undefinedAcronymsCheck(body string, set *genres.Set, genre *genres.Genre) Check {
	seen := map[string]bool{}
	var undefined []string
	for _, loc := range acronymTokenRe.FindAllStringIndex(body, -1) {
		token := body[loc[0]:loc[1]]
		key := strings.TrimSuffix(token, "s") // a plural shares its acronym's first use
		if seen[key] {
			continue
		}
		if allCapsWords[token] || isAllowedAcronym(token, set.AcronymAllow) {
			continue
		}
		if onHeadingLine(body, loc[0]) {
			// A heading can spell an acronym out; otherwise a heading use
			// doesn't count as its first use.
			if acronymDefinedAt(body, loc[0], loc[1]) {
				seen[key] = true
			}
			continue
		}
		seen[key] = true
		if acronymDefinedAt(body, loc[0], loc[1]) {
			continue
		}
		undefined = append(undefined, fmt.Sprintf("%q: %s", token, excerptAround(body, loc[0], loc[1])))
		if len(undefined) >= 10 {
			break
		}
	}
	if len(undefined) == 0 {
		return Check{Name: "acronyms used before defined", Pass: true, Detail: []string{"none found"}, Advisory: true}
	}
	return Check{Name: "acronyms used before defined", Pass: false, Detail: undefined, Advisory: true}
}

func isHeadingLine(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "#") }

// fenceMarker reports the character ('`' or '~') and run length of the
// marker line starts with, when it has 3 or more; otherwise 0, 0.
func fenceMarker(line string) (char byte, n int) {
	if line == "" || (line[0] != '`' && line[0] != '~') {
		return 0, 0
	}
	char = line[0]
	for n < len(line) && line[n] == char {
		n++
	}
	if n < 3 {
		return 0, 0
	}
	return char, n
}

// maskCodeFences returns text with every fenced code block (``` or ~~~,
// fences included) replaced by spaces, keeping line breaks and length.
// A fence only closes on the same marker character as the one that
// opened it, at least as long (CommonMark's own rule): otherwise a
// ``` block holding its own ~~~ example line closed early, masking the
// rest of the real code as prose for mdHeadings, noBulletsInNarrativeCheck
// and the other hard checks that follow (review finding). A closing
// fence also can't carry an info string -- only an opening one can -- so
// a nested example line like "```bash" inside the block (same marker,
// same or greater length, but with trailing text) can't close it either
// (second review finding, same class).
func maskCodeFences(text string) string {
	b := []byte(text)
	var openChar byte
	var openLen int
	start := 0
	for start <= len(b) {
		end := strings.IndexByte(text[start:], '\n')
		if end < 0 {
			end = len(b)
		} else {
			end += start
		}
		line := strings.TrimSpace(text[start:end])
		char, n := fenceMarker(line)
		bare := n > 0 && n == len(line)
		opens := openChar == 0 && n > 0
		closes := openChar != 0 && char == openChar && n >= openLen && bare
		if openChar != 0 || opens || closes {
			for i := start; i < end; i++ {
				b[i] = ' '
			}
		}
		if opens {
			openChar, openLen = char, n
		} else if closes {
			openChar, openLen = 0, 0
		}
		start = end + 1
	}
	return string(b)
}

// onHeadingLine reports whether position pos in text sits on a heading line.
func onHeadingLine(text string, pos int) bool {
	start := strings.LastIndex(text[:pos], "\n") + 1
	return isHeadingLine(text[start:pos])
}
func isTableLine(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "|") }
func isBulletLine(line string) bool {
	return bulletLineRe.MatchString(line) && !thematicBreakRe.MatchString(line)
}

// thematicBreakRe is a Markdown thematic break written with spaces ("* * *",
// "- - -"), which bulletLineRe would otherwise take for a bullet.
var thematicBreakRe = regexp.MustCompile(`^\s*([-*_])(?:\s*[-*_]){2,}\s*$`)

// longSentencesCheck is advisory check (c): sentences in the body over
// sentenceCap words (a document's genre cap; a reply's or message's is
// messageSentenceCap), skipping headings, table lines and bullets. Reports
// the count and up to 3 excerpts of their first 12 words.
func longSentencesCheck(body string, sentenceCap int) Check {
	if sentenceCap <= 0 {
		return Check{Name: "long sentences", Pass: true, Detail: []string{"no sentence cap set for this genre"}, Advisory: true}
	}
	var over []string
	count := 0
	for _, p := range textutil.SplitSentences(body) {
		// A heading followed by a single newline shares a piece with the
		// text after it, so drop heading, table and bullet lines one by one.
		var kept []string
		for _, line := range strings.Split(p.Text, "\n") {
			if l := strings.TrimSpace(line); l != "" && !isHeadingLine(l) && !isTableLine(l) && !isBulletLine(l) {
				kept = append(kept, l)
			}
		}
		t := strings.Join(kept, " ")
		if t == "" {
			continue
		}
		fields := strings.Fields(t)
		if len(words(t)) <= sentenceCap {
			continue
		}
		count++
		if len(over) < 3 {
			n := 12
			if n > len(fields) {
				n = len(fields)
			}
			over = append(over, strings.Join(fields[:n], " "))
		}
	}
	if count == 0 {
		return Check{Name: "long sentences", Pass: true, Detail: []string{"none found"}, Advisory: true}
	}
	detail := append([]string{fmt.Sprintf("%d sentence(s) over %d words", count, sentenceCap)}, over...)
	return Check{Name: "long sentences", Pass: false, Detail: detail, Advisory: true}
}

var appendixLabelRe = regexp.MustCompile(`^(\S+)`)

// unreferencedAppendicesCheck is advisory check (d): for each appendix
// heading with a label after the alias ("Appendix A", "Appendix 2:"),
// the body must mention "appendix <label>", case-insensitive.
func unreferencedAppendicesCheck(body string, genre *genres.Genre, top []mdHeading) Check {
	var unreferenced []string
	for _, h := range top {
		var matchedAlias string
		for _, a := range genre.AppendixAliases {
			if genres.MatchesAlias(h.text, a) {
				matchedAlias = a
				break
			}
		}
		if matchedAlias == "" {
			continue
		}
		norm := genres.NormalizeHeading(h.text)
		prefix := genres.NormalizeHeading(matchedAlias) + " "
		if !strings.HasPrefix(norm, prefix) {
			continue // no label after the alias
		}
		rest := strings.TrimSpace(strings.TrimPrefix(norm, prefix))
		m := appendixLabelRe.FindString(rest)
		if m == "" {
			continue
		}
		mentionRe := regexp.MustCompile(`(?i)\bappendix\s+` + regexp.QuoteMeta(m) + `\b`)
		if !mentionRe.MatchString(body) {
			unreferenced = append(unreferenced, h.text)
		}
	}
	if len(unreferenced) == 0 {
		return Check{Name: "unreferenced appendices", Pass: true, Detail: []string{"none found"}, Advisory: true}
	}
	var detail []string
	for _, h := range unreferenced {
		detail = append(detail, fmt.Sprintf("%q is never mentioned in the body", h))
	}
	return Check{Name: "unreferenced appendices", Pass: false, Detail: detail, Advisory: true}
}

// monthNameAlt is every English month name and its common abbreviation,
// for dateRe below.
const monthNameAlt = `Jan(?:uary)?|Feb(?:ruary)?|Mar(?:ch)?|Apr(?:il)?|May|Jun(?:e)?|Jul(?:y)?|Aug(?:ust)?|Sep(?:t|tember)?|Oct(?:ober)?|Nov(?:ember)?|Dec(?:ember)?`

// dateRe matches a calendar date written any of the common ways a
// document names one: ISO (2026-12-02), numeric (12/2/2026), "December
// 2, 2026", or "2 December 2026".
var dateRe = regexp.MustCompile(`(?i)\b\d{4}-\d{2}-\d{2}\b` +
	`|\b\d{1,2}/\d{1,2}/\d{2,4}\b` +
	`|\b(?:` + monthNameAlt + `)\.?\s+\d{1,2},?\s+\d{4}\b` +
	`|\b\d{1,2}\s+(?:` + monthNameAlt + `)\.?\s+\d{4}\b`)

// dateCheck is advisory check (e): the document names a calendar date
// somewhere, so a reader can tell how current it is. Not company-specific,
// so the pattern lives here rather than in genres.json. [design's
// settled call, added for the 1.2.0 review checklist]
func dateCheck(body string) Check {
	if dateRe.MatchString(body) {
		return Check{Name: "a date", Pass: true, Detail: []string{"a date is named"}, Advisory: true}
	}
	return Check{Name: "a date", Pass: false, Detail: []string{"no date found; add the date this version was written or last updated"}, Advisory: true}
}

// confidentialityMarkingCheck is advisory check (f): the document carries
// one of this copy's own confidentiality markings somewhere in its text.
// The marking strings themselves are company-specific wording
// (set.ConfidentialityMarkings, read from genres.json), never hardcoded
// here, so the public copy -- which ships no genres file -- never runs
// this check at all (checkDocument returns before reaching it when
// set.Genres is empty). A copy with none configured passes outright:
// there's nothing to check for. [design's settled call, added for the
// 1.2.0 review checklist]
func confidentialityMarkingCheck(body string, set *genres.Set) Check {
	if len(set.ConfidentialityMarkings) == 0 {
		return Check{Name: "a confidentiality marking", Pass: true, Detail: []string{"no confidentiality marking is configured for this copy"}, Advisory: true}
	}
	for _, m := range set.ConfidentialityMarkings {
		if m == "" {
			continue
		}
		if markingMatcher(m).MatchString(body) {
			return Check{Name: "a confidentiality marking", Pass: true, Detail: []string{fmt.Sprintf("%q is marked", m)}, Advisory: true}
		}
	}
	return Check{Name: "a confidentiality marking", Pass: false,
		Detail:   []string{"no confidentiality marking found; add one, such as " + strings.Join(set.ConfidentialityMarkings, " or ")},
		Advisory: true}
}

// markingMatcher is wordMatcher for a multi-word marking, except any run
// of whitespace inside term matches any run of whitespace in the
// document -- a line wrap, a non-breaking space, or more than one space
// -- not only the single literal space term itself is written with
// (review finding).
func markingMatcher(term string) *regexp.Regexp {
	fields := strings.Fields(term)
	for i, f := range fields {
		fields[i] = regexp.QuoteMeta(f)
	}
	return regexp.MustCompile(`(?i)\b` + strings.Join(fields, `\s+`) + `\b`)
}
