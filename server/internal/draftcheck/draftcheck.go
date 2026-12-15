// Package draftcheck is the structural pre-send check for a drafted comm:
// cut content returning (reworded or relocated), sections that answer no
// reader question, drafts over the agreed word budget, and persuasion
// architecture in a comm whose job is to inform. It is a port of today's
// draftcheck.mjs; see the task brief for the ported-verbatim decisions.
package draftcheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"byline/internal/genres"
	"byline/internal/rules"
	"byline/internal/textutil"
)

// Spec is the JSON spec a draft is checked against. Kind sorts the request
// into one of three kinds ("message", the default when empty; "reply"; or
// "document"); Genre, for a document, names which of Byline's document
// genres it is. Both are decoded leniently, the same as every other field.
type Spec struct {
	Reader     string        `json:"reader"`
	Intent     string        `json:"intent"`
	Kind       string        `json:"kind"`
	Genre      string        `json:"genre"`
	Questions  []string      `json:"questions"`
	Decision   string        `json:"decision"`
	Budget     float64       `json:"budget"`
	SectionMap *rules.Object `json:"sectionMap,omitempty"`
	KillList   []string      `json:"killList"`
	// NoHeadings is set only when the person's own request explicitly
	// asked for a document with no section headings (a genre's required
	// sections otherwise have no other way to be satisfied than the literal
	// heading the person just declined).
	// Self-declared and trusted the same way an empty SectionMap already
	// is for a headingless message: checkDocument still runs every other
	// hard check on the body text, it just stops requiring a genre's
	// required sections to show up as literal "#" headings.
	NoHeadings bool `json:"noHeadings"`
}

// specAux mirrors Spec's JSON shape, keeping "budget" and "sectionMap" as
// raw JSON so UnmarshalJSON can accept the looser types Node's untyped JS
// let through: a numeric string for budget, and an empty array for
// sectionMap (JS's Object.entries treats {} and [] alike).
type specAux struct {
	Reader     string          `json:"reader"`
	Intent     string          `json:"intent"`
	Kind       string          `json:"kind"`
	Genre      string          `json:"genre"`
	Questions  []string        `json:"questions"`
	Decision   string          `json:"decision"`
	Budget     json.RawMessage `json:"budget"`
	SectionMap json.RawMessage `json:"sectionMap"`
	KillList   []string        `json:"killList"`
	NoHeadings bool            `json:"noHeadings"`
}

// UnmarshalJSON decodes a draftcheck spec. Gate finding M3: Node accepted a
// numeric string for "budget" and an empty array for "sectionMap"; this
// does too. Any other type mismatch, on these fields or any other, gives a
// plain message naming the field instead of Go's raw JSON error.
func (s *Spec) UnmarshalJSON(data []byte) error {
	var aux specAux
	if err := json.Unmarshal(data, &aux); err != nil {
		return plainSpecError(err)
	}
	s.Reader, s.Intent, s.Kind, s.Genre, s.Questions, s.Decision, s.KillList, s.NoHeadings =
		aux.Reader, aux.Intent, aux.Kind, aux.Genre, aux.Questions, aux.Decision, aux.KillList, aux.NoHeadings

	if len(aux.Budget) > 0 && string(aux.Budget) != "null" {
		budget, err := parseBudget(aux.Budget)
		if err != nil {
			return err
		}
		s.Budget = budget
	}

	if len(aux.SectionMap) > 0 && string(aux.SectionMap) != "null" {
		sm, err := parseSectionMap(aux.SectionMap)
		if err != nil {
			return err
		}
		s.SectionMap = sm
	}
	return nil
}

// plainSpecError turns a json.Unmarshal error into a plain sentence naming
// spec.json and, where Go's error identifies one, the field — never Go's
// raw "cannot unmarshal ... into Go struct field" text.
func plainSpecError(err error) error {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) && te.Field != "" {
		return fmt.Errorf("spec.json's %q field has the wrong type", te.Field)
	}
	return fmt.Errorf("spec.json isn't valid JSON: %v", err)
}

// parseBudget decodes a spec's "budget" field: a JSON number, or — Node's
// untyped `spec.budget || Infinity` passed one through unchanged — a
// numeric string. Anything else gives a plain message naming the field.
func parseBudget(raw json.RawMessage) (float64, error) {
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		return n, nil
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		if n, err := strconv.ParseFloat(strings.TrimSpace(str), 64); err == nil {
			return n, nil
		}
	}
	return 0, fmt.Errorf(`spec.json's "budget" field must be a number`)
}

// parseSectionMap decodes a spec's "sectionMap" field: a JSON object (the
// ordinary case), or — Node's untyped Object.entries treats {} and []
// alike — an empty array, which becomes an empty Object. Anything else
// gives a plain message naming the field.
func parseSectionMap(raw json.RawMessage) (*rules.Object, error) {
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		var arr []json.RawMessage
		if json.Unmarshal(raw, &arr) == nil && len(arr) == 0 {
			empty := rules.Object{}
			return &empty, nil
		}
		return nil, fmt.Errorf(`spec.json's "sectionMap" field must be an object`)
	}
	obj, err := rules.DecodeObject(raw)
	if err != nil {
		return nil, fmt.Errorf(`spec.json's "sectionMap" field must be an object`)
	}
	return &obj, nil
}

// Check is one structural check. Advisory is true for a check that never
// fails Result.Pass; Pass still says whether it found anything to flag.
type Check struct {
	Name     string
	Pass     bool
	Detail   []string
	Advisory bool
}

// Result is the outcome of checking one draft against one spec.
type Result struct {
	Pass    bool
	Reader  string
	Text    string // the draft after Normalize and the Subject strip
	Words   int
	Checks  []Check
	Receipt string // the receipt path, or "" when the draft failed
}

// utf8BOM is the UTF-8 byte-order mark PowerShell's `-Encoding UTF8` writes
// at the start of a file.
var utf8BOM = []byte("\xef\xbb\xbf")

// stripBOM drops a leading UTF-8 BOM from b, so a spec.json PowerShell wrote
// still decodes.
func stripBOM(b []byte) []byte {
	return bytes.TrimPrefix(b, utf8BOM)
}

// Run parses spec, checks draft and, on a pass, writes the receipt through
// WriteReceipt("", "", result.Text, spec kind, time.Now()). It errors on bad spec JSON
// or a failed receipt write.
func Run(draft string, spec []byte) (Result, error) {
	return RunWith(draft, spec, RunOptions{})
}

// RunOptions changes how RunWith writes the pass record. Session is
// stored on the receipt, and Findings, the keys of phrase and fact
// findings still open, are recorded on it. Neither changes whether the
// receipt is written.
type RunOptions struct {
	Session  string
	Findings []string
}

// RunWith is Run with RunOptions.
func RunWith(draft string, spec []byte, opts RunOptions) (Result, error) {
	var s Spec
	if err := json.Unmarshal(stripBOM(spec), &s); err != nil {
		return Result{}, err
	}
	r := check(draft, s)
	if r.Pass {
		p, err := WriteSessionReceipt("", "", r.Text, s.Kind, opts.Session, opts.Findings, time.Now())
		if err != nil {
			return r, err
		}
		r.Receipt = p
	}
	return r, nil
}

// Render prints a draftcheck run's header and every check, the way
// draftcheck.mjs's run() does from "\ndraftcheck: " through the last
// detail line. The caller (the CLI) prints the pass/fail summary after.
func Render(w io.Writer, draftPath string, r Result) {
	fmt.Fprintf(w, "\ndraftcheck: %s\n", draftPath)
	reader := r.Reader
	if reader == "" {
		reader = "(unspecified)"
	}
	fmt.Fprintf(w, "reader: %s\n\n", reader)
	for _, c := range r.Checks {
		status := "FAIL"
		switch {
		case c.Pass:
			status = "PASS"
		case c.Advisory:
			status = "ADVICE"
		}
		fmt.Fprintf(w, "  %s  %s\n", status, c.Name)
		for _, d := range c.Detail {
			fmt.Fprintf(w, "        %s\n", d)
		}
	}
}

var wordRe = regexp.MustCompile(`[a-z0-9']+`)

// words mirrors draftcheck.mjs's words(): every run of ASCII letters,
// digits or apostrophes, lowercased, including stop words.
func words(s string) []string {
	return wordRe.FindAllString(strings.ToLower(s), -1)
}

// ContentWords, used throughout this file, now lives in textutil (round 4
// change 2), so factlint can share it without importing draftcheck.
var ContentWords = textutil.ContentWords

// persuasion mirrors draftcheck.mjs's PERSUASION list verbatim, copied into
// RE2 syntax (none of them need a lookaround).
var persuasion = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bwhat convinced\b`),
	regexp.MustCompile(`(?i)\bi'?m convinced\b`),
	regexp.MustCompile(`(?i)\bwhat sold me\b`),
	regexp.MustCompile(`(?i)\bthe case for\b`),
	regexp.MustCompile(`(?i)\bwhy this matters\b`),
	regexp.MustCompile(`(?i)\bmakes the case\b`),
	regexp.MustCompile(`(?i)\bi'?d argue\b`),
	regexp.MustCompile(`(?i)\bthe upside\b`),
	regexp.MustCompile(`(?i)\bworth noting\b`),
	regexp.MustCompile(`(?i)\bon the one hand\b`),
	regexp.MustCompile(`(?i)\bin some (places|ways|respects) and\b`),
	regexp.MustCompile(`(?i)\bfurther along than\b`),
	regexp.MustCompile(`(?i)\bhonest read is that this is (further|more|less)\b`),
	regexp.MustCompile(`(?i)\bsome of it we get for\b`),
	regexp.MustCompile(`(?i)\bthe good news\b`),
	regexp.MustCompile(`(?i)\bthe bad news\b`),
}

var paraSplitRe = regexp.MustCompile(`\n\s*\n`)

// paragraphs mirrors draftcheck.mjs's paragraphs().
func paragraphs(text string) []string {
	var out []string
	for _, p := range paraSplitRe.Split(text, -1) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

var subjectLineRe = regexp.MustCompile(`(?im)^\s*Subject:.*$`)

// stripMeta mirrors draftcheck.mjs's stripMeta(): drop the first leading
// "Subject:" line (only the first match, as the old script's non-global
// regex did), then trim the whole result.
func stripMeta(text string) string {
	if loc := subjectLineRe.FindStringIndex(text); loc != nil {
		text = text[:loc[0]] + text[loc[1]:]
	}
	return strings.TrimSpace(text)
}

type killFail struct {
	item      string
	paragraph int
	matched   []string
	excerpt   string
}

// checkKillList mirrors draftcheck.mjs's checkKillList(): a windowSize of
// 30, needing 80% of an entry's content words (at least 3) inside one
// 30-word sliding window of a paragraph. A one- or two-word entry (a cut
// name on its own) instead fails any paragraph holding all of its words,
// since a sliding window needs nothing to find in that case; a zero-word
// entry (all stopwords) is skipped, or it would fail every paragraph.
func checkKillList(paras []string, killList []string) []killFail {
	const windowSize = 30
	var fails []killFail
	for _, item := range killList {
		terms := uniqueStrings(ContentWords(item))
		if len(terms) == 0 {
			continue
		}
		if len(terms) < 3 {
			for i, p := range paras {
				present := map[string]bool{}
				for _, w := range ContentWords(p) {
					present[w] = true
				}
				var hits []string
				for _, t := range terms {
					if !present[t] {
						hits = nil
						break
					}
					hits = append(hits, t)
				}
				if len(hits) == len(terms) {
					fails = append(fails, killFail{item: item, paragraph: i + 1, matched: hits, excerpt: textutil.Slice16(p, 0, 110)})
				}
			}
			continue
		}
		need := int(math.Ceil(float64(len(terms)) * 0.8))
		if need < 3 {
			need = 3
		}
		for i, p := range paras {
			pw := ContentWords(p)
			limit := len(pw) - windowSize + 1
			if limit < 1 {
				limit = 1
			}
			var best []string
			for s := 0; s < limit; s++ {
				end := s + windowSize
				if end > len(pw) {
					end = len(pw)
				}
				win := map[string]bool{}
				for _, w := range pw[s:end] {
					win[w] = true
				}
				var hits []string
				for _, t := range terms {
					if win[t] {
						hits = append(hits, t)
					}
				}
				if len(hits) > len(best) {
					best = hits
				}
			}
			if len(best) >= need {
				fails = append(fails, killFail{item: item, paragraph: i + 1, matched: best, excerpt: textutil.Slice16(p, 0, 110)})
			}
		}
	}
	return fails
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

var headerRe = regexp.MustCompile(`(?m)^\s*(?:\*\*(.+?)\*\*|\*(.+?)\*|#{1,4}\s*(.+?))\s*$`)
var subjectHeaderRe = regexp.MustCompile(`(?i)^subject:`)

type sectionResult struct {
	headers   []string
	problems  []string
	shortForm bool
}

func sectionMapValue(sm *rules.Object, key string) (json.RawMessage, bool) {
	for _, kv := range *sm {
		if kv.Key == key {
			return kv.Value, true
		}
	}
	return nil, false
}

func sectionMapNumber(sm *rules.Object, key string) (float64, bool) {
	raw, ok := sectionMapValue(sm, key)
	if !ok {
		return 0, false
	}
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	return n, true
}

// sectionMapDisplay renders a sectionMap value the way a JS template
// literal would, for the one message that prints it when it is not a
// number.
// shortcut: an array or object value prints as Go's %v, not JS's
// comma-join or "[object Object]"; upgrade if a real spec ever maps a
// section to a non-number, non-string, non-bool value.
func sectionMapDisplay(sm *rules.Object, key string) string {
	raw, ok := sectionMapValue(sm, key)
	if !ok {
		return "undefined"
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return textutil.FormatNum(t)
	case nil:
		return "null"
	default:
		return fmt.Sprintf("%v", t)
	}
}

// extractHeaders finds every message-style header in text: a one-line
// Markdown-bold, single-asterisk-italic or "#"-"####" heading, in the
// order they appear, dropping any "Subject:" line.
func extractHeaders(text string) []string {
	var headers []string
	for _, m := range headerRe.FindAllStringSubmatch(text, -1) {
		h := m[1]
		if h == "" {
			h = m[2]
		}
		if h == "" {
			h = m[3]
		}
		h = strings.TrimSpace(h)
		if h == "" || subjectHeaderRe.MatchString(h) {
			continue
		}
		headers = append(headers, h)
	}
	return headers
}

// checkSectionMap mirrors draftcheck.mjs's checkSectionMap() verbatim,
// including every message, except that headers is now supplied by the
// caller instead of being found here: message and reply kinds pass
// extractHeaders(text)'s result, and the document kind passes its own
// top-level, non-appendix Markdown headings.
func checkSectionMap(headers []string, questions []string, sectionMap *rules.Object) sectionResult {
	if sectionMap == nil {
		return sectionResult{headers: headers,
			problems: []string{"spec has no sectionMap; declare which question each section answers, or set it to {} for a short unsectioned message"}}
	}
	var mapped []string
	for _, kv := range *sectionMap {
		mapped = append(mapped, kv.Key)
	}

	if len(headers) == 0 && len(mapped) == 0 {
		return sectionResult{headers: headers, shortForm: true}
	}
	if len(headers) == 0 && len(mapped) > 0 {
		return sectionResult{headers: headers, problems: []string{fmt.Sprintf("spec declares %d section(s) but the draft has no headers", len(mapped))}}
	}

	var problems []string
	for _, h := range headers {
		found := false
		for _, m := range mapped {
			if strings.EqualFold(m, h) {
				found = true
				break
			}
		}
		if !found {
			problems = append(problems, fmt.Sprintf(`section "%s" is in the draft but not declared in sectionMap — it may be content the user did not ask for`, h))
		}
	}
	for _, m := range mapped {
		found := false
		for _, h := range headers {
			if strings.EqualFold(h, m) {
				found = true
				break
			}
		}
		if !found {
			problems = append(problems, fmt.Sprintf(`declared section "%s" is missing from the draft`, m))
		}
		qi, ok := sectionMapNumber(sectionMap, m)
		if !ok || qi < 1 || qi > float64(len(questions)) {
			problems = append(problems, fmt.Sprintf("section \"%s\" maps to question %s, which is not one of the %d declared", m, sectionMapDisplay(sectionMap, m), len(questions)))
		}
	}
	// Keyed on the exact float, not int(qi): Node's Set holds the raw
	// values from Object.values(sectionMap) and answered.has(i+1) is an
	// exact match, so a non-integer index like 2.5 answers no question.
	answered := map[float64]bool{}
	for _, m := range mapped {
		if qi, ok := sectionMapNumber(sectionMap, m); ok {
			answered[qi] = true
		}
	}
	for i, q := range questions {
		if !answered[float64(i+1)] {
			problems = append(problems, fmt.Sprintf(`question %d ("%s") has no section answering it`, i+1, q))
		}
	}
	return sectionResult{headers: headers, problems: problems}
}

// killListCheck is the "cut content did not return" check, shared by
// every kind.
func killListCheck(paras []string, killList []string) Check {
	fails := checkKillList(paras, killList)
	var detail []string
	if len(fails) == 0 {
		detail = []string{"no killed content found"}
	} else {
		for _, f := range fails {
			detail = append(detail, fmt.Sprintf("para %d revives \"%s\" (matched %s)\n      > %s",
				f.paragraph, f.item, strings.Join(f.matched, ", "), f.excerpt))
		}
	}
	return Check{Name: "cut content did not return", Pass: len(fails) == 0, Detail: detail}
}

// budgetCheck is the word-budget ceiling check, shared by every kind.
// wordsLabel names what wc counts ("words" for message and reply, "body
// words" for a document, whose budget counts body words only).
func budgetCheck(wc int, budget float64, wordsLabel string) Check {
	b := budget
	if b == 0 {
		b = math.Inf(1)
	}
	within := float64(wc) <= b
	detail := fmt.Sprintf("%d %s", wc, wordsLabel)
	if !within {
		detail += fmt.Sprintf(", over by %s", textutil.FormatNum(float64(wc)-b))
	}
	label := "Infinity"
	if budget != 0 {
		label = textutil.FormatNum(budget)
	}
	name := fmt.Sprintf("within word budget (%s)", label)
	if wordsLabel != "words" {
		name = fmt.Sprintf("within word budget (%s, %s)", label, wordsLabel)
	}
	return Check{Name: name, Pass: within, Detail: []string{detail}}
}

// readerQuestionsCheck is the "reader questions declared" check: qMin and
// qMax give the allowed count, 2-6 for a message, 1-6 for a reply, 2-10
// for a document.
func readerQuestionsCheck(qs []string, qMin, qMax int) Check {
	pass := len(qs) >= qMin && len(qs) <= qMax
	var detail []string
	if len(qs) == 0 {
		detail = []string{"NONE DECLARED — do not draft without these"}
	} else {
		for i, q := range qs {
			detail = append(detail, fmt.Sprintf("%d. %s", i+1, q))
		}
	}
	return Check{Name: fmt.Sprintf("reader questions declared (%d-%d)", qMin, qMax), Pass: pass, Detail: detail}
}

// answeringPiece finds the first sentence (in order) that answers q: it
// holds at least half of q's ContentWords (at least one, however short q
// is). It returns the whole Piece, so a caller that needs the sentence's
// position in the text (decisionCheck's "starts after word 125") has it.
func answeringPiece(sentences []textutil.Piece, q string) (textutil.Piece, bool) {
	terms := ContentWords(q)
	need := 1
	if n := len(terms); n > 0 {
		if h := int(math.Ceil(float64(n) / 2)); h > need {
			need = h
		}
	}
	for _, p := range sentences {
		seen := map[string]bool{}
		for _, w := range ContentWords(p.Text) {
			seen[w] = true
		}
		hits := 0
		for _, t := range terms {
			if seen[t] {
				hits++
			}
		}
		if hits >= need {
			return p, true
		}
	}
	return textutil.Piece{}, false
}

// answeringSentence is answeringPiece without the position, for the
// callers (questionsAnsweredCheck and answersStatedPlainlyCheck) that only
// need the matched text, so both agree with decisionCheck on which
// sentence is "the answer".
func answeringSentence(sentences []textutil.Piece, q string) (string, bool) {
	p, ok := answeringPiece(sentences, q)
	return p.Text, ok
}

// questionsAnsweredCheck is the "every question answered" check: for a
// reply, or a message with no sectionMap declared, a question has no
// section to carry its answer, so each one needs its own answering
// sentence in the draft instead. A question with no answering sentence
// fails outright, since there's nothing in it to find.
func questionsAnsweredCheck(text string, questions []string) Check {
	sentences := textutil.SplitSentences(text)

	var unanswered []string
	for i, q := range questions {
		if _, ok := answeringSentence(sentences, q); !ok {
			unanswered = append(unanswered, fmt.Sprintf("%d. %s", i+1, q))
		}
	}

	if len(unanswered) == 0 {
		return Check{Name: "every question answered", Pass: true,
			Detail: []string{fmt.Sprintf("%d question(s), each answered in a sentence", len(questions))}}
	}
	detail := append([]string{"not answered in any sentence:"}, unanswered...)
	return Check{Name: "every question answered", Pass: false, Detail: detail}
}

// hedgeWords are round 4 change 5's softeners: a settled answer stated
// with one of these reads as open when the sources have already settled
// it. The person's own "I think" or "I would rather" belongs on the
// reasoning or the suggestion, not the answer itself. Round 5 change 2
// drops "hold off": it's the person's call on the decision, not a
// softener on a settled answer.
var hedgeWords = []string{
	"i think", "probably", "possibly", "perhaps", "maybe", "might",
	"not sure", "hard to say", "it depends",
}

// answersStatedPlainlyCheck is round 4 change 5's advisory check: if the
// first sentence answering a question (the same sentence
// questionsAnsweredCheck credits) holds a hedge word, it's flagged by name
// -- advisory only, since a genuinely open answer should stay open.
func answersStatedPlainlyCheck(text string, questions []string) Check {
	sentences := textutil.SplitSentences(text)

	var hedged []string
	for i, q := range questions {
		sentence, ok := answeringSentence(sentences, q)
		if !ok {
			continue
		}
		for _, w := range hedgeWords {
			if wordMatcher(w).MatchString(sentence) {
				hedged = append(hedged, fmt.Sprintf("%d. %s -- hedged with %q: %q", i+1, q, w, strings.TrimSpace(sentence)))
				break
			}
		}
	}

	if len(hedged) == 0 {
		return Check{Name: "answers stated plainly", Pass: true, Advisory: true,
			Detail: []string{"no hedged answers found"}}
	}
	detail := append([]string{"keep the softener on the reasoning, state the answer plainly:"}, hedged...)
	return Check{Name: "answers stated plainly", Pass: false, Advisory: true, Detail: detail}
}

// decisionConditionalWords flags a decision sentence hedged behind an
// if-then-unless chain instead of stated as the person's own call.
var decisionConditionalWords = []string{
	"if", "unless", "assuming", "depending on", "provided", "once",
}

// decisionLeadWords is how close to the lead round 5 change 2 wants the
// decision sentence: one that only shows up after this many words no
// longer reads as "right after the lead".
const decisionLeadWords = 125

// decisionCheck is round 5 change 2's check: when the plan names a pending
// decision, the draft needs a sentence answering it (the same match
// answeringPiece uses for a reader question). No decision declared is
// nothing to check. A decision with no answering sentence fails outright;
// one that's answered but hedged behind a conditional, or that starts too
// late to read as right after the lead, is advisory rather than a hard
// fail, since it did get an answer -- just not the shape the reader wants.
func decisionCheck(text, decision string) Check {
	const name = "decision given its own sentence"
	if strings.TrimSpace(decision) == "" {
		return Check{Name: name, Pass: true, Detail: []string{"no decision declared"}}
	}

	sentences := textutil.SplitSentences(text)
	p, ok := answeringPiece(sentences, decision)
	if !ok {
		return Check{Name: name, Pass: false,
			Detail: []string{fmt.Sprintf("no sentence answers the decision: %s", decision)}}
	}
	sentence := strings.TrimSpace(p.Text)

	for _, w := range decisionConditionalWords {
		if wordMatcher(w).MatchString(p.Text) {
			return Check{Name: name, Pass: false, Advisory: true,
				Detail: []string{fmt.Sprintf("reads as an if-then-unless chain (%q), not the person's call: %q", w, sentence)}}
		}
	}
	if before := len(words(text[:p.Start])); before > decisionLeadWords {
		return Check{Name: name, Pass: false, Advisory: true,
			Detail: []string{fmt.Sprintf("starts after word %d, not right after the lead: %q", before, sentence)}}
	}
	return Check{Name: name, Pass: true, Detail: []string{fmt.Sprintf("answered: %q", sentence)}}
}

// answeringSentenceIndex is answeringPiece's sentence number, for
// leadCheck (round 5 change 3), so it agrees with every other check on
// which sentence is "the answer" and can say where that sentence sits.
func answeringSentenceIndex(sentences []textutil.Piece, q string) (int, bool) {
	p, ok := answeringPiece(sentences, q)
	if !ok {
		return -1, false
	}
	for i, s := range sentences {
		if s.Start == p.Start {
			return i, true
		}
	}
	return -1, false
}

// skipLeadGreeting drops a leading greeting line from text -- four words
// or fewer, ending in a comma (such as "Hi," or "Harriet,") -- so
// leadCheck judges the first sentence that actually says something, not
// the salutation. A greeting folded into the first sentence ("Hi Dana,
// here's the update.") isn't on its own line, so it's left alone; the
// sentence split handles that case on its own.
func skipLeadGreeting(text string) string {
	rest := strings.TrimLeft(text, "\n")
	line, tail, found := strings.Cut(rest, "\n")
	if !found {
		line = rest
	}
	fields := strings.Fields(line)
	if n := len(fields); n == 0 || n > 4 || !strings.HasSuffix(fields[n-1], ",") {
		return text
	}
	return tail
}

// leadCheck is round 5 change 3's "leads with what the reader needs
// first" check: the answer to question 1 -- the item the sender or the
// person's request says is needed first, or else the sender's first
// question -- must land in the first two sentences after the greeting, on
// its own, instead of waiting behind a preamble or a different figure.
// It runs for a reply and for a message with no sectionMap declared;
// documents and sectioned messages carry no such ordering promise.
func leadCheck(text string, questions []string) Check {
	const name = "leads with what the reader needs first"
	if len(questions) == 0 {
		return Check{Name: name, Pass: true, Detail: []string{"no questions declared"}}
	}
	body := skipLeadGreeting(cutSignature(text, savedSignatureLines()))
	sentences := textutil.SplitSentences(body)
	i, ok := answeringSentenceIndex(sentences, questions[0])
	if !ok {
		return Check{Name: name, Pass: false,
			Detail: []string{"question 1 isn't answered in any sentence: " + questions[0]}}
	}
	if i < 2 {
		return Check{Name: name, Pass: true,
			Detail: []string{fmt.Sprintf("question 1 answered in sentence %d: %q", i+1, strings.TrimSpace(sentences[i].Text))}}
	}
	return Check{Name: name, Pass: false,
		Detail: []string{fmt.Sprintf("question 1 isn't answered until sentence %d, not the first two: %q", i+1, strings.TrimSpace(sentences[i].Text))}}
}

// sectionsCheck is the "sections map 1:1 to reader questions" check:
// headers is the caller's own header list (extractHeaders for a message
// or reply, the document kind's top-level non-appendix headings for a
// document), so checkSectionMap itself no longer finds headers on its own.
func sectionsCheck(headers []string, qs []string, sectionMap *rules.Object) Check {
	sres := checkSectionMap(headers, qs, sectionMap)
	var detail []string
	switch {
	case len(sres.problems) > 0:
		detail = sres.problems
	case sres.shortForm:
		detail = []string{"short form, no sections — structure check not applicable"}
	default:
		detail = []string{fmt.Sprintf("%d section(s), all declared: %s", len(sres.headers), strings.Join(sres.headers, " / "))}
	}
	return Check{Name: "sections map 1:1 to reader questions", Pass: len(sres.problems) == 0, Detail: detail}
}

// persuasionCheck is the "no persuasion architecture" check: intent
// defaults to "inform" when empty, same as today.
func persuasionCheck(text string, intent string) Check {
	if intent == "" {
		intent = "inform"
	}
	var hits []string
	if intent == "inform" {
		for _, re := range persuasion {
			if m := re.FindString(text); m != "" {
				hits = append(hits, m)
			}
		}
	}
	var detail []string
	if len(hits) == 0 {
		detail = []string{"reads as a report"}
	} else {
		for _, h := range hits {
			detail = append(detail, fmt.Sprintf("\"%s\" argues instead of reporting", h))
		}
	}
	return Check{Name: fmt.Sprintf("no persuasion architecture (intent: %s)", intent), Pass: len(hits) == 0, Detail: detail}
}

// endingBannedLastWords leaves a line reading as cut off even behind a
// stray full stop: a preposition, conjunction or article has no sentence
// left to finish.
var endingBannedLastWords = map[string]bool{
	"and": true, "or": true, "but": true, "the": true, "a": true, "to": true,
	"of": true, "for": true, "with": true, "so": true, "which": true, "that": true,
}

// endingPunctRe matches a line ending that reads as finished: '.', '?' or
// '!', optionally followed by a closing quote, bracket or up to two '*'
// (Markdown's italic or bold closer).
var endingPunctRe = regexp.MustCompile(`[.?!]["'’”)\]]*\*{0,2}$`)

// endingListItemRe matches a line that is a bullet or numbered list item,
// which has no sentence-ending full stop to give.
var endingListItemRe = regexp.MustCompile(`^\s*(?:[-*•+]|\d+[.)])\s+\S`)

// endingURLRe matches a line ending in a bare URL, the natural way a
// reply ends when it's just handing over a link.
var endingURLRe = regexp.MustCompile(`https?://\S+$`)

// endingEmojiRe matches a line ending in a Unicode emoji or a Slack
// ":name:" emoji shortcode.
var endingEmojiRe = regexp.MustCompile(`(?:[\x{1F300}-\x{1FAFF}\x{2600}-\x{27BF}]|:[a-z0-9_+-]+:)\s*$`)

// endingTableRowRe matches a Markdown table row, which has no
// sentence-ending full stop to give (review finding).
var endingTableRowRe = regexp.MustCompile(`^\s*\|.*\|\s*$`)

// endingHeadingRe matches a Markdown ATX heading line, which likewise
// never ends in sentence punctuation (review finding).
var endingHeadingRe = regexp.MustCompile(`^\s*#{1,6}\s+\S`)

// lastNonBlankLine returns the last non-blank line of text, or "" when
// text is entirely blank.
func lastNonBlankLine(text string) string {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			return lines[i]
		}
	}
	return ""
}

// isShortSingleSentenceBody reports whether text, after the sign-off is
// cut, is one sentence under 15 words -- the one shape a one-line reply
// is allowed to leave without a closing full stop.
func isShortSingleSentenceBody(text string) bool {
	n := 0
	for _, p := range textutil.SplitSentences(text) {
		if strings.TrimSpace(p.Text) != "" {
			n++
		}
	}
	return n == 1 && len(words(text)) < 15
}

// endingCheck is the "ends on a finished sentence" check for a message or
// reply (never a document): after cutting the sign-off, the draft's last
// non-blank line must end in '.', '?' or '!' (a closing quote, bracket or
// '*' may follow), and its last word must not be one that leaves the
// sentence reading as cut off. A list item, a line ending in a URL or an
// emoji, a table row, a heading, and a one-sentence body under 15 words
// are exempt, since a short reply, a bare link or a reaction naturally
// has no closing full stop.
func endingCheck(text string) Check {
	const name = "ends on a finished sentence"
	body := cutSignature(text, savedSignatureLines())
	line := lastNonBlankLine(body)
	switch {
	case line == "":
		return Check{Name: name, Pass: true, Detail: []string{"nothing to check"}}
	case endingListItemRe.MatchString(line), endingURLRe.MatchString(strings.TrimRight(line, " \t")),
		endingEmojiRe.MatchString(line), endingTableRowRe.MatchString(line), endingHeadingRe.MatchString(line):
		return Check{Name: name, Pass: true, Detail: []string{"ends in a list item, a link, an emoji, a table row or a heading"}}
	case isShortSingleSentenceBody(body):
		return Check{Name: name, Pass: true, Detail: []string{"a one-line reply keeps the sample messages' habit of dropping the full stop"}}
	}
	trimmed := strings.TrimRight(line, " \t")
	ws := words(trimmed)
	lastWord := ""
	if len(ws) > 0 {
		lastWord = ws[len(ws)-1]
	}
	if endingPunctRe.MatchString(trimmed) && !endingBannedLastWords[lastWord] {
		return Check{Name: name, Pass: true, Detail: []string{"ends on a finished sentence"}}
	}
	return Check{Name: name, Pass: false, Detail: []string{"the reply ends without a full stop, so a reader takes it as cut off."}}
}

// finishResult builds a Result from checks: Pass is true only when every
// non-advisory check passed.
func finishResult(reader, text string, wc int, checks []Check) Result {
	pass := true
	for _, c := range checks {
		if !c.Advisory && !c.Pass {
			pass = false
		}
	}
	return Result{Pass: pass, Reader: reader, Text: text, Words: wc, Checks: checks}
}

// messageSentenceCap is the long-sentence advice's cap for a reply or a
// message, which have no genre to set one. The test writer's own sentences
// run to 50 words (7% over 40, 3% over 45); a release test allows at most 1
// sentence over 50 across 39 drafts, and this leaves room under that.
const messageSentenceCap = 45

// checkMessage is kind "message" (and the default when kind is empty):
// today's five checks, plus questionsAnsweredCheck, answersStatedPlainlyCheck
// and leadCheck when spec.SectionMap is empty (an unsectioned message has no
// section to carry a question's answer, or its ordering, instead).
func checkMessage(text string, spec Spec) Result {
	text = textutil.Normalize(text)
	text = stripMeta(text)
	paras := paragraphs(text)
	wc := len(words(text))
	headers := extractHeaders(text)

	checks := []Check{
		killListCheck(paras, spec.KillList),
		budgetCheck(wc, spec.Budget, "words"),
		readerQuestionsCheck(spec.Questions, 2, 6),
		sectionsCheck(headers, spec.Questions, spec.SectionMap),
	}
	if spec.SectionMap == nil || len(*spec.SectionMap) == 0 {
		checks = append(checks, questionsAnsweredCheck(text, spec.Questions))
		checks = append(checks, answersStatedPlainlyCheck(text, spec.Questions))
		checks = append(checks, decisionCheck(text, spec.Decision))
		checks = append(checks, leadCheck(text, spec.Questions))
	}
	checks = append(checks, persuasionCheck(text, spec.Intent), endingCheck(text), longSentencesCheck(text, messageSentenceCap))
	return finishResult(spec.Reader, text, wc, checks)
}

// checkReply is kind "reply": any heading fails, reader questions may be
// 1 to 6 instead of 2 to 6, and -- a reply never has a section to carry an
// answer or its ordering -- questionsAnsweredCheck, answersStatedPlainlyCheck
// and leadCheck always run.
func checkReply(text string, spec Spec) Result {
	text = textutil.Normalize(text)
	text = stripMeta(text)
	paras := paragraphs(text)
	wc := len(words(text))
	headers := extractHeaders(text)

	var headingCheck Check
	if len(headers) == 0 {
		headingCheck = Check{Name: "no headings in a reply", Pass: true, Detail: []string{"no headings — reads as a reply"}}
	} else {
		headingCheck = Check{Name: "no headings in a reply", Pass: false,
			Detail: []string{fmt.Sprintf("a reply has no headings; found: %s", strings.Join(headers, " / "))}}
	}

	checks := []Check{
		killListCheck(paras, spec.KillList),
		budgetCheck(wc, spec.Budget, "words"),
		readerQuestionsCheck(spec.Questions, 1, 6),
		headingCheck,
		questionsAnsweredCheck(text, spec.Questions),
		answersStatedPlainlyCheck(text, spec.Questions),
		decisionCheck(text, spec.Decision),
		leadCheck(text, spec.Questions),
		persuasionCheck(text, spec.Intent),
		endingCheck(text),
		longSentencesCheck(text, messageSentenceCap),
	}
	return finishResult(spec.Reader, text, wc, checks)
}

// defaultGenresOnce and defaultGenresSet cache genres.Default()'s result:
// the embedded genres.json, read once per process, or an empty Set on
// any error (treated the same as "no genres file").
var (
	defaultGenresOnce sync.Once
	defaultGenresSet  *genres.Set
)

func defaultGenres() *genres.Set {
	defaultGenresOnce.Do(func() {
		set, err := genres.Default()
		if err != nil {
			set = &genres.Set{}
		}
		defaultGenresSet = set
	})
	return defaultGenresSet
}

// check is the pure, unexported port of draftcheck.mjs's run(), minus the
// file I/O, printing and receipt write, using Byline's embedded genre
// set. Run, the CLI and Selftest all use it.
func check(text string, spec Spec) Result {
	return checkWith(text, spec, defaultGenres())
}

// checkWith is check's testable core: set lets a test feed a fixture
// genre set instead of the embedded one. It dispatches on spec.Kind:
// "" and "message" keep today's exact behavior, "reply" and "document"
// add their own rules, and any other value fails naming the three kinds.
func checkWith(text string, spec Spec, set *genres.Set) Result {
	switch spec.Kind {
	case "", "message":
		return checkMessage(text, spec)
	case "reply":
		return checkReply(text, spec)
	case "document":
		return checkDocument(text, spec, set)
	default:
		return Result{Reader: spec.Reader, Checks: []Check{unknownKindCheck(spec.Kind)}}
	}
}

// validKind reports whether kind is one checkWith dispatches on: "" (the
// default, same as "message"), "message", "reply" or "document". PlanCheck
// shares this so a kind it would reject is exactly the one checkWith would.
func validKind(kind string) bool {
	switch kind {
	case "", "message", "reply", "document":
		return true
	}
	return false
}

// unknownKindCheck is the "kind" check for a kind validKind rejects,
// shared by checkWith's default case and PlanCheck.
func unknownKindCheck(kind string) Check {
	return Check{Name: "kind", Detail: []string{fmt.Sprintf("%q is not a known kind; kind must be message, reply or document", kind)}}
}
