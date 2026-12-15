// Package factlint is a deterministic source-tracing linter: it extracts
// checkable claims from a draft and verifies each appears in the source
// brief. It catches invented numbers, counts, quoted strings, proper
// nouns, and attributed opinions with zero model calls. It is a port of
// factlint.mjs:26-74.
//
// Scope: this catches only claims with a literal signature. Paraphrase-
// level fabrication is invisible to it.
package factlint

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"byline/internal/rules"
	"byline/internal/textutil"
)

// Flag is one source-fidelity finding: a claim in the draft that factlint
// could not verify against the source.
type Flag struct {
	Type string `json:"type"`
	Val  string `json:"val"`
}

// headerRe strips the first email-plumbing header block (To:/Cc:/Subject:
// etc.) only; factlint.mjs:29.
var headerRe = regexp.MustCompile(`(?m)^(?:[ \t]*(?:To|Cc|CC|Bcc|Subject|From)[ \t]*:.*(?:\r?\n)?)+`)

// wholeIntPattern is a whole integer written as a thousands-grouped
// number (1-3 leading digits, then one or more ",ddd" groups) or as a
// plain run of 2+ digits -- never a prefix or suffix of a longer run.
// The comma-grouped alternative runs first so "1,472" matches whole
// starting at its leading "1", not starting at "472" after the comma
// (the bug a bare `\d{2,}(?:,\d{3})*` alternative let through: with no
// floor on the leading group, it only ever matched starting from a
// position with 2+ digits before the next comma, so the "1" in "1,472"
// never started a match and the number read as if it began at "472").
const wholeIntPattern = `\d{1,3}(?:,\d{3})+|\d{2,}`

// numberRe finds numbers, percentages and money figures; factlint.mjs:40.
var numberRe = regexp.MustCompile(`\b\d+(?:\.\d+)?\s?%|\$\s?\d[\d,.]*[KMB]?|\b(?:` + wholeIntPattern + `)\b`)

// countNounRe finds "<number> <word>" in the source: every count the
// source itself gives a noun, for singleDigitCountRe to check a draft's
// single-digit count against. Unlike numberRe's own whole-number check,
// this also catches a single-digit source count (`\d+`, no 2-digit
// floor), since the source legitimately pairs a noun with a small count
// too.
var countNounRe = regexp.MustCompile(`\b(` + wholeIntPattern + `|\d+)\s+([a-z]+)\b`)

// singleDigitCountRe finds a single digit immediately before a word in
// the draft: the shape a dropped leading digit leaves behind ("3 sites"
// where the source says "37 sites"). numberRe's own 2-digit floor never
// even makes a bare single digit a checkable claim, so this is a
// separate check, not an alternative inside numberRe. A word boundary
// right after one digit can't also sit inside a longer run of digits, so
// "37 sites" itself never matches here.
//
// shortcut: matches only "<digit> <word>", so a hyphenated count ("a
// 3-site rollout") or a singular/plural mismatch ("3 site" against
// "37 sites") isn't caught. Widen the pattern if that turns out to
// matter.
var singleDigitCountRe = regexp.MustCompile(`\b([0-9])\s+([a-z]+)\b`)

// srcCountsRe finds enumeration counts asserted by the source;
// factlint.mjs:46.
var srcCountsRe = regexp.MustCompile(`(?:only\s+)?(one|two|three|four|five|six|seven|eight|nine|ten)\s+(?:actually\s+)?(?:land|of)`)

// wrongCountRe finds "<n> of <m>" counts in the draft; factlint.mjs:47.
var wrongCountRe = regexp.MustCompile(`(?i)\b(one|two|three|four|five|six|seven|eight|nine|ten)\s+of\s+(?:your\s+|the\s+)?(one|two|three|four|five|six|seven|eight|nine|ten|\d+)\b`)

// quoteRe finds quoted strings 6-80 characters long; factlint.mjs:55.
var quoteRe = regexp.MustCompile(`"([^"]{6,80})"`)

// properRe finds capitalized multiword phrases; factlint.mjs:62.
var properRe = regexp.MustCompile(`\b([A-Z][a-zA-Z]+(?:[ \t]+[A-Z][a-zA-Z]+){1,4})\b`)

// reactionRe finds attributed feeling/opinion/preference phrases;
// factlint.mjs:68.
var reactionRe = regexp.MustCompile(`(?i)\b(?:you|he|she|they)\s+(?:leaned toward|preferred|favored|felt|feel|may be feeling|is likely to|will likely|probably (?:thinks|feels)|would rather|seemed?)\b`)

// relativeDayPhrases name a specific day relative to whoever is writing,
// so they mean the source's own day, not necessarily today. Check 7
// (COPIED_RELATIVE_DATE) flags a draft sentence that copies one of them
// verbatim from a matching source sentence (the sign the draft never
// re-dated it).
var relativeDayPhrases = []string{"today", "tonight", "tomorrow", "yesterday", "this morning",
	"this week", "this weekend", "next week", "last week"}

// currencyPhrases claim an open-ended "still true as of now" state. Check 7
// flags one of these in a draft sentence only when no matching source
// sentence backs that currency.
var currencyPhrases = []string{"still", "currently", "right now", "as of now"}

// phraseRe builds a case-insensitive, word-bounded matcher for a literal
// phrase; multiple words in phrase may be separated by any run of
// whitespace in the text.
func phraseRe(phrase string) *regexp.Regexp {
	words := strings.Split(phrase, " ")
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	return regexp.MustCompile(`(?i)\b` + strings.Join(words, `\s+`) + `\b`)
}

func compilePhraseRes(phrases []string) map[string]*regexp.Regexp {
	m := make(map[string]*regexp.Regexp, len(phrases))
	for _, p := range phrases {
		m[p] = phraseRe(p)
	}
	return m
}

var (
	relativeDayRes = compilePhraseRes(relativeDayPhrases)
	currencyRes    = compilePhraseRes(currencyPhrases)
)

// dateStopWords is a minimal stop-word set for check 7's "shares at least
// 2 content words" sentence-matching test.
//
// shortcut: duplicates draftcheck's own stopWords/ContentWords instead of
// sharing them, because moving that pair into textutil is change 2's job,
// not this one. Upgrade to the shared textutil version once change 2
// lands.
var dateStopWords = map[string]bool{}

func init() {
	for _, w := range []string{"the", "a", "an", "and", "or", "but", "of", "to", "in", "on", "at", "for", "with", "is", "are", "was",
		"were", "be", "been", "it", "its", "this", "that", "these", "those", "we", "our", "i", "my", "you", "your", "he", "she", "they",
		"as", "by", "from", "not", "no", "do", "does", "did", "has", "have", "had", "will", "would", "can", "could", "so", "if", "then",
		"than", "there", "their", "what", "which", "who", "when", "how", "all", "any", "also", "about", "into", "out", "up", "down",
		"over", "under", "more", "most", "some", "one", "two"} {
		dateStopWords[w] = true
	}
}

var dateWordRe = regexp.MustCompile(`[a-z0-9']+`)

// dateContentWords is sentence s's words, lowercased, minus stop words and
// anything two characters or shorter.
func dateContentWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range dateWordRe.FindAllString(strings.ToLower(s), -1) {
		if len(w) > 2 && !dateStopWords[w] {
			out[w] = true
		}
	}
	return out
}

// sharedContentWordCount counts words dateContentWords(a) and b hold in
// common.
func sharedContentWordCount(a map[string]bool, b map[string]bool) int {
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return n
}

// hasMatchingSourceSentence reports whether any piece of srcSentences
// matches re and shares at least 2 content words with draftWords (the
// draft sentence's own content words) -- a source sentence on the same
// topic that holds the same phrase, not just any sentence anywhere that
// happens to contain it.
func hasMatchingSourceSentence(re *regexp.Regexp, srcSentences []textutil.Piece, draftWords map[string]bool) bool {
	for _, p := range srcSentences {
		if !re.MatchString(p.Text) {
			continue
		}
		if sharedContentWordCount(dateContentWords(p.Text), draftWords) >= 2 {
			return true
		}
	}
	return false
}

// linkMarkers is check 6's (UNSOURCED_LINK, round 4 change 2) list of
// whole-phrase causal and absolute claims: a draft sentence making one of
// these needs a source sentence making the same claim, not just true
// facts nearby. "since" and "so" are left out -- the person uses them
// constantly for other things.
var linkMarkers = []string{
	"because", "due to", "caused by", "driven by", "as a result",
	"which means", "that means", "which is why", "backs", "supports",
	"points the same way", "cannot", "can't", "impossible", "unable to",
	"no way to", "must", "guaranteed", "won't change", "doesn't change",
	"no impact", "won't affect", "on track",
	// Round 5 change 1: comparison and endorsement verbs are the same kind
	// of claim-about-the-source as the causal markers above.
	"compares", "compared", "shows", "confirms", "proves", "recommends",
}

// linkMarkerRe matches any linkMarkers phrase, whole-phrase, any case.
var linkMarkerRe = buildAltRe(linkMarkers)

func buildAltRe(phrases []string) *regexp.Regexp {
	alts := make([]string, len(phrases))
	for i, p := range phrases {
		alts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile(`(?i)\b(?:` + strings.Join(alts, "|") + `)\b`)
}

// capWordRe finds a single capitalized word (round 5 change 1,
// UNSOURCED_PAIRING) -- unlike properRe, one word is enough, since the
// problem here is a name joined to the wrong fact, not an invented name.
var capWordRe = regexp.MustCompile(`\b[A-Z][a-zA-Z]*\b`)

// monthWeekdayNames are calendar words: capitalized every time, so they'd
// otherwise look like a name the source also capitalizes.
var monthWeekdayNames = []string{
	"January", "February", "March", "April", "May", "June", "July", "August",
	"September", "October", "November", "December",
	"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday",
}

// greetingLineRe matches a greeting line alone ("Hi Taylor," or "Dear
// Taylor Example,") or a bare "Name," opener.
var greetingLineRe = regexp.MustCompile(`^(?:(?:Hi|Hey|Dear)[ \t]+)?[A-Z][a-zA-Z'-]*(?:[ \t]+[A-Z][a-zA-Z'-]*)?,[ \t]*$`)

// pairingStop is the words UNSOURCED_PAIRING never checks on their own:
// factlint's usual stop set (baseStop plus this person's known_names) plus
// calendar words, since all three are capitalized for reasons that have
// nothing to do with being joined to the wrong fact.
func pairingStop(knownNames []string) map[string]bool {
	m := stopSet(knownNames)
	for _, w := range monthWeekdayNames {
		m[w] = true
	}
	return m
}

// decidedWords are closed-decision words and phrases (UNSOURCED_PAIRING's
// companion check, DECIDED_VS_OPEN); openWords are the source's own words
// for a decision still pending. A draft sentence using one of decidedWords
// needs no source sentence saying the same thing is still open.
var (
	decidedWords = []string{"confirmed", "approved", "agreed", "decided", "locked",
		"final", "going ahead", "the plan", "remains"}
	openWords = []string{"pending", "open", "not yet", "to confirm", "proposed", "waiting"}
)

var (
	decidedRe = buildAltRe(decidedWords)
	openRe    = buildAltRe(openWords)
)

// negationRe finds a simple negation cue anywhere in a sentence.
//
// shortcut: whole-sentence, not scope-aware, so "it isn't open, it's
// confirmed" is skipped too even though "confirmed" is the part that's
// true. Narrow this to the words right before the decided phrase if that
// turns out to over-skip in practice.
var negationRe = regexp.MustCompile(`(?i)\b(not|isn't|wasn't|aren't|weren't|never|no longer)\b`)

// headingLineRe matches a markdown `#` heading or a line that is only bold
// text; setextUnderlineRe matches a setext heading's underline (the title
// itself is the non-blank line right above it). Product-owner-approved
// finding: a heading word or product/team name in title case reads like a
// person's name, so these lines are skipped before the proper-noun check
// (and only that check) runs.
var (
	headingLineRe     = regexp.MustCompile(`^#`)
	boldOnlyLineRe    = regexp.MustCompile(`^\*\*[^*]+\*\*$`)
	setextUnderlineRe = regexp.MustCompile(`^(?:=+|-+)$`)
)

var (
	curlyReplacer   = strings.NewReplacer("‘", "'", "’", "'", "“", "\"", "”", "\"")
	wsRe            = regexp.MustCompile(`\s+`)
	loosePunctRe    = regexp.MustCompile(`[.,;:!?]`)
	bareStripRe     = regexp.MustCompile(`[\s,$]`)
	percentSuffixRe = regexp.MustCompile(`%$`)
	trailingPunctRe = regexp.MustCompile(`[.,;:!?]+$`)
	splitWSRe       = regexp.MustCompile(`[ \t]+`)
)

// normalizedNumberToken reduces tok (a numberRe match) to the form two
// numbers compare equal by: $ and commas and surrounding space stripped,
// a trailing % dropped, lowercased. It does not strip trailing sentence
// punctuation a money match can still carry ("$4,500."), by design: that
// stays a distinct token from "$4,500", so a figure glued to a full stop
// still needs the source to write it the same way.
func normalizedNumberToken(tok string) string {
	return strings.ToLower(percentSuffixRe.ReplaceAllString(bareStripRe.ReplaceAllString(tok, ""), ""))
}

// sourceNumberTokenSets extracts every numberRe match in normalized
// source S into two token sets: bare (normalizedNumberToken, so "2,472"
// and "2472" are the same token) and exact (norm, keeping punctuation,
// so a percent or decimal form must match the source's own spelling). A
// draft number must equal one of the source's own whole tokens by one of
// these two readings, or be a derivation of them (derivedFromSource) --
// never merely share digits with a longer source number: that substring
// bug let "41" pass against a source that only ever wrote "412", and
// "472" pass against one that only ever wrote "2,472" (failure mode 6).
//
// numberRe's money alternative can swallow a sentence's own closing
// punctuation along with the digits ("$4,500." when the source's
// sentence ends there); that trailing punctuation is the sentence's,
// not the figure's, so it's dropped here the same way parseDerivedNum
// already does, or a source figure written at a sentence's end would
// never match the same figure a draft restates mid-sentence (review
// finding). The draft's own number keeps whatever trailing punctuation
// it was written with -- a figure the draft itself glues to a full
// stop still needs the source to write it the same way.
func sourceNumberTokenSets(S string) (bare, exact map[string]bool) {
	bare, exact = map[string]bool{}, map[string]bool{}
	for _, m := range numberRe.FindAllString(S, -1) {
		m = trailingPunctRe.ReplaceAllString(m, "")
		bare[normalizedNumberToken(m)] = true
		exact[norm(m)] = true
	}
	return bare, exact
}

// wordNum is factlint.mjs:37's W: spelled-out counts one through ten.
var wordNum = map[string]int{"one": 1, "two": 2, "three": 3, "four": 4, "five": 5,
	"six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10}

// baseStop is factlint.mjs:61's stop set, minus its two hard-coded people's
// names (the person's own known_names replace them).
var baseStop = []string{"I", "The", "This", "That", "We", "You", "If", "On", "In", "At", "For", "And", "But", "So",
	"It", "There", "Here", "What", "When", "Below", "Hi", "Hey", "Team", "Thanks", "My", "One", "Two", "Three",
	"Four", "No", "None", "Their", "His", "Her", "Our", "Both", "Those", "These", "Cc", "CC", "To", "Bcc",
	"Subject", "From", "Re", "Fwd", "Either"}

// norm is factlint.mjs:32's norm: lowercase, curly quotes to straight,
// whitespace runs to a single space.
func norm(s string) string {
	s = strings.ToLower(s)
	s = curlyReplacer.Replace(s)
	return wsRe.ReplaceAllString(s, " ")
}

// sigPattern builds the regexp for the lines that can open this person's
// signature region (Run keeps only a match that is a closing block), from
// their signature lines plus the two generic "Manager," lines
// factlint.mjs:30 always recognizes.
func sigPattern(signatureLines []string) *regexp.Regexp {
	alts := make([]string, 0, len(signatureLines)+2)
	for _, l := range signatureLines {
		if l != "" {
			alts = append(alts, regexp.QuoteMeta(l))
		}
	}
	alts = append(alts, `Manager,[ \t]`, `Sr\.? Manager,[ \t]`)
	return regexp.MustCompile(`\n[ \t]*(?:` + strings.Join(alts, "|") + `)`)
}

// stripHeadingLines blanks out every markdown `#` heading, bold-only line,
// and setext-underlined title line (the underline plus the text line above
// it) in s, so the proper-noun check never reads a heading as a name. It
// leaves s otherwise unchanged, including line count, since only the
// proper-noun check ever sees this version.
func stripHeadingLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if headingLineRe.MatchString(t) || boldOnlyLineRe.MatchString(t) {
			lines[i] = ""
			continue
		}
		if setextUnderlineRe.MatchString(t) && i > 0 && strings.TrimSpace(lines[i-1]) != "" {
			lines[i] = ""
			lines[i-1] = ""
		}
	}
	return strings.Join(lines, "\n")
}

// stopSet is baseStop plus the person's known_names.
func stopSet(knownNames []string) map[string]bool {
	m := make(map[string]bool, len(baseStop)+len(knownNames))
	for _, w := range baseStop {
		m[w] = true
	}
	for _, w := range knownNames {
		m[w] = true
	}
	return m
}

func containsInt(list []int, n int) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}

// joinUniqueInts formats nums as Node's [...new Set(nums)].join("/") does:
// each unique value once, in first-occurrence order.
func joinUniqueInts(nums []int) string {
	seen := map[int]bool{}
	var parts []string
	for _, n := range nums {
		if seen[n] {
			continue
		}
		seen[n] = true
		parts = append(parts, strconv.Itoa(n))
	}
	return strings.Join(parts, "/")
}

// derivedNum is a number token reduced to a value comparable across
// formats: $ and % stripped, K/M/B suffixes scaled out, trailing sentence
// punctuation dropped, at the precision (decimal places) the token itself
// showed.
type derivedNum struct {
	val      float64
	percent  bool
	suffixed bool
	decimals int
}

func parseDerivedNum(tok string) (derivedNum, bool) {
	// numberRe's `[\d,.]*` swallows a sentence's closing period or comma
	// along with the digits (e.g. "$4,500." or "$45,760,"); that trailing
	// punctuation is not part of the value, so drop it the same way
	// trailingPunctRe already does for quotes.
	t := trailingPunctRe.ReplaceAllString(strings.TrimSpace(tok), "")
	var n derivedNum
	if strings.HasSuffix(t, "%") {
		n.percent = true
		t = strings.TrimSpace(t[:len(t)-1])
	} else if strings.HasPrefix(t, "$") {
		t = strings.TrimSpace(t[1:])
	}
	if t == "" {
		return derivedNum{}, false
	}
	scale := 1.0
	switch t[len(t)-1] {
	case 'K':
		scale, n.suffixed = 1e3, true
	case 'M':
		scale, n.suffixed = 1e6, true
	case 'B':
		scale, n.suffixed = 1e9, true
	}
	if n.suffixed {
		t = t[:len(t)-1]
	}
	if i := strings.IndexByte(t, '.'); i >= 0 {
		n.decimals = len(t) - i - 1
	}
	t = strings.ReplaceAll(t, ",", "")
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return derivedNum{}, false
	}
	n.val = v * scale
	return n, true
}

// srcTerm is one numberRe match in the source, reduced the same way, plus
// its byte span (needed to bound how far apart two terms may be and to
// recognize clock-time and date fragments).
type srcTerm struct {
	start, end int
	derivedNum
}

// sourceTerms extracts every numberRe match in src as a srcTerm, skipping
// any match immediately touching ':' or '-' - a clock time ("07:36") or a
// date ("2026-09-02") split into digit runs by those separators, not a
// figure the writer could have worked a total out of.
func sourceTerms(src string) []srcTerm {
	var out []srcTerm
	for _, loc := range numberRe.FindAllStringIndex(src, -1) {
		start, end := loc[0], loc[1]
		if start > 0 && (src[start-1] == ':' || src[start-1] == '-') {
			continue
		}
		if end < len(src) && (src[end] == ':' || src[end] == '-') {
			continue
		}
		if n, ok := parseDerivedNum(src[start:end]); ok {
			out = append(out, srcTerm{start, end, n})
		}
	}
	return out
}

// derivationGapMax bounds how far apart (in source characters) two terms
// may sit and still be tried as a pair: close enough to be the two sides of
// one "from X to Y" or "X+Y=Z" statement, not two unrelated figures
// elsewhere in a long source that would coincidentally combine to the
// draft's number.
const derivationGapMax = 20

// derivedFromSource reports whether tok is a total, difference, percentage
// change, or ratio-as-percent the writer could have worked out from numbers
// already in src, matched at tok's own precision and units ($, %, K/M/B,
// decimal places shown) - never from an arbitrary pair anywhere in the
// document. It allows two shapes:
//   - tok has a K/M/B suffix and, once scaled, is a number already present
//     in src (e.g. "$554K" against source "554000");
//   - tok equals the sum (of two or three terms) or difference of two
//     terms that sit within derivationGapMax of each other in src, or, for
//     a percent tok, their percentage change or ratio-as-percent.
func derivedFromSource(tok, src string) bool {
	target, ok := parseDerivedNum(tok)
	if !ok {
		return false
	}
	terms := sourceTerms(src)

	if target.suffixed {
		for _, t := range terms {
			if !t.percent && textutil.ToFixed(t.val, target.decimals) == textutil.ToFixed(target.val, target.decimals) {
				return true
			}
		}
	}

	usable := func(t srcTerm) bool {
		return !t.percent && t.val != 0 && t.val != target.val
	}
	eq := func(a, b float64) bool {
		return textutil.ToFixed(a, target.decimals) == textutil.ToFixed(b, target.decimals)
	}

	for i, a := range terms {
		if !usable(a) || i+1 >= len(terms) {
			continue
		}
		b := terms[i+1]
		if !usable(b) || b.start-a.end > derivationGapMax {
			continue
		}
		if target.percent {
			if b.val != 0 && eq(math.Abs((a.val-b.val)/b.val*100), target.val) {
				return true
			}
			if a.val != 0 && eq(math.Abs((b.val-a.val)/a.val*100), target.val) {
				return true
			}
			if b.val != 0 && eq(math.Abs(a.val/b.val*100), target.val) {
				return true
			}
			if a.val != 0 && eq(math.Abs(b.val/a.val*100), target.val) {
				return true
			}
			continue
		}
		if eq(a.val+b.val, target.val) || eq(a.val-b.val, target.val) || eq(b.val-a.val, target.val) {
			return true
		}
		if i+2 < len(terms) {
			c := terms[i+2]
			if usable(c) && c.start-b.end <= derivationGapMax && eq(a.val+b.val+c.val, target.val) {
				return true
			}
		}
	}
	return false
}

// figureLabelWordRe splits the text after a source number into tokens (any
// run of non-space characters), for figureLabelRun to scan.
var figureLabelWordRe = regexp.MustCompile(`\S+`)

// figureLabelLetterRe reports whether a token holds at least one letter --
// the test that rules out another number, a money figure, or a stray mark
// as a label word.
var figureLabelLetterRe = regexp.MustCompile(`[A-Za-z]`)

// trailingSRe strips one trailing "s" from a label word, so it matches the
// draft's singular or plural form either way.
var trailingSRe = regexp.MustCompile(`s$`)

// figureLabelRun takes the up to 3 words that follow a source number ending
// at byte position pos in s (UNLABELLED_FIGURE, round 5 change 4): the
// label the source itself gives that count. It stops before a word with no
// letter (another number, a money figure, a stray mark) or a stop word,
// and stops right after a word carrying trailing punctuation (keeping that
// word, stripped of the punctuation). "31 doors converted," yields
// ["doors", "converted"]; "31 of the doors" yields nil ("of" stops it
// before any word is kept).
func figureLabelRun(s string, pos int) []string {
	var run []string
	for _, tok := range figureLabelWordRe.FindAllString(s[pos:], 3) {
		clean := trailingPunctRe.ReplaceAllString(tok, "")
		if clean == "" || !figureLabelLetterRe.MatchString(clean) || dateStopWords[strings.ToLower(clean)] {
			break
		}
		run = append(run, strings.ToLower(clean))
		if clean != tok {
			break // trailing punctuation on this token ends the run here.
		}
	}
	return run
}

// sourceLabelRuns collects every distinct non-empty label figureLabelRun
// finds after each occurrence in S of a number matching bare or exact (the
// same two readings check 1 uses to decide a draft number is sourced).
// numberRe's money alternative can swallow a sentence's own closing
// punctuation along with the digits ("$4,500."), the same gap
// sourceNumberTokenSets strips before comparing; stripped here too, or a
// source figure written at a sentence's end never matches bare/exact and
// silently drops its own label (review finding).
func sourceLabelRuns(S, bare, exact string) [][]string {
	var runs [][]string
	seen := map[string]bool{}
	for _, loc := range numberRe.FindAllStringIndex(S, -1) {
		m := trailingPunctRe.ReplaceAllString(S[loc[0]:loc[1]], "")
		if normalizedNumberToken(m) != bare && norm(m) != exact {
			continue
		}
		run := figureLabelRun(S, loc[1])
		if len(run) == 0 {
			continue
		}
		key := strings.Join(run, " ")
		if seen[key] {
			continue
		}
		seen[key] = true
		runs = append(runs, run)
	}
	return runs
}

// hasWordIgnoringTrailingS reports whether lowerText holds word as a whole
// word, treating word's singular and trailing-"s" plural form as the same
// word either way. A plain hasWholeWord scan, not a compiled regexp:
// sentenceHasAnyRun calls this per run word inside check 8's loop over
// every draft number, each re-scanning the whole source
// (sourceLabelRuns) -- the same O(draftNums x sourceNums x labelWords)
// regex-compile shape hasWholeWord was already introduced to avoid
// elsewhere in this file (review finding).
func hasWordIgnoringTrailingS(lowerText, word string) bool {
	base := trailingSRe.ReplaceAllString(word, "")
	if base == "" {
		base = word
	}
	return hasWholeWord(base, lowerText) || hasWholeWord(base+"s", lowerText)
}

// britishSpellingRes fold the usual British endings to their American form
// (labour/labor, organise/organize, analyse/analyze, centre/center), so a
// label the writer spells British still matches the source's American one,
// and the other way round. Both sides are folded the same way. Two different
// words can rarely fold to one (prise and prize), which can only hide a label
// difference (a missed UNLABELLED_FIGURE note), never add a false one; that is
// accepted rather than listing every British stem.
// shortcut: these four endings only, add one when a real label needs it.
var britishSpellingRes = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`([a-z]{2})our(s|ed)?\b`), "${1}or${2}"},
	{regexp.MustCompile(`([a-z]{2})is(e|es|ed|ing|ation|ations)\b`), "${1}iz${2}"},
	{regexp.MustCompile(`([a-z])ys(e|es|ed|ing)\b`), "${1}yz${2}"},
	{regexp.MustCompile(`tre(s)?\b`), "ter${1}"},
}

// foldSpelling returns s with every britishSpellingRes ending folded to its
// American form. s must already be lower case.
func foldSpelling(s string) string {
	for _, f := range britishSpellingRes {
		s = f.re.ReplaceAllString(s, f.to)
	}
	return s
}

// sentenceHasAnyRun reports whether sentence holds every word of at least
// one of runs, ignoring each word's trailing "s" and its British or
// American spelling.
func sentenceHasAnyRun(sentence string, runs [][]string) bool {
	lower := foldSpelling(strings.ToLower(sentence))
	for _, run := range runs {
		ok := true
		for _, w := range run {
			if !hasWordIgnoringTrailingS(lower, foldSpelling(w)) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// joinRuns formats runs for a flag's Val: each run space-joined, multiple
// runs joined by "/" (joinUniqueInts's convention for showing alternatives).
func joinRuns(runs [][]string) string {
	parts := make([]string, len(runs))
	for i, r := range runs {
		parts[i] = strings.Join(r, " ")
	}
	return strings.Join(parts, "/")
}

// sentenceContaining returns the text of whichever piece in pieces spans
// byte position pos, or the last piece if pos falls past the end.
func sentenceContaining(pieces []textutil.Piece, pos int) string {
	for _, p := range pieces {
		if pos >= p.Start && pos < p.Start+len(p.Text) {
			return p.Text
		}
	}
	if len(pieces) > 0 {
		return pieces[len(pieces)-1].Text
	}
	return ""
}

// Run checks draft against source and returns every source-fidelity flag
// it finds, in the order factlint.mjs's five checks run. set supplies this
// person's signature_lines (where the signature region starts) and
// known_names (added to the proper-noun stop list); nothing here is
// hard-coded to one person.
func Run(set *rules.Set, draft, source string) []Flag {
	d := textutil.Normalize(draft)
	src := textutil.Normalize(source)

	// Strip email plumbing, then the signature block to the end.
	if loc := headerRe.FindStringIndex(d); loc != nil {
		d = d[:loc[0]] + d[loc[1]:]
	}
	cut := len(d)
	// Only a real sign-off (textutil.ClosingBlock) starts the signature
	// region. A byline under a title, or a sentence that starts with the
	// writer's name, is body text and must not hide the fact checks after it.
	for _, loc := range sigPattern(set.SignatureLines).FindAllStringIndex(d, -1) {
		if textutil.ClosingBlock(d[loc[0]:], set.SignatureLines, set.Document) {
			cut = loc[0]
			break
		}
	}
	// Gate finding I4: nothing but `dev split` produces signature_lines for
	// anyone but the owner, so with none configured, also fall back to a
	// generic closing-line cut. When signature_lines is set, this is
	// unchanged (owner parity).
	if len(set.SignatureLines) == 0 {
		if i := textutil.CutClosingSignature(d); i >= 0 && i < cut {
			cut = i
		}
	}
	uncut := d
	d = d[:cut]

	S := norm(src)
	Sloose := wsRe.ReplaceAllString(loosePunctRe.ReplaceAllString(S, " "), " ")

	var findings []Flag

	// 1. Numbers, percentages, money figures must equal one of the
	// source's own whole tokens (bare or exact), or be derivable from
	// them -- never merely share digits with a longer one.
	bareSrcNums, exactSrcNums := sourceNumberTokenSets(S)
	seenNum := map[string]bool{}
	for _, n := range numberRe.FindAllString(d, -1) {
		if seenNum[n] {
			continue
		}
		seenNum[n] = true
		bare := normalizedNumberToken(n)
		if !bareSrcNums[bare] && !exactSrcNums[norm(n)] && !derivedFromSource(n, src) {
			findings = append(findings, Flag{"UNSOURCED_NUMBER", n})
		}
	}

	// 1b. A single digit next to a noun the source also gives a count
	// for, but a different one, is a dropped-digit distortion numberRe's
	// 2-digit floor never makes a checkable claim on its own ("3 sites"
	// where the source says "37 sites"). Needs the noun to repeat; two
	// counts of different nouns never collide. A stop word right after a
	// number ("5 of", "12 to") is never the noun being counted, so it's
	// dropped here too, or an unrelated "<n> of ..." elsewhere in the
	// source or draft would collide on "of" itself (review finding).
	srcCountByNoun := map[string]map[string]bool{}
	for _, idx := range countNounRe.FindAllStringSubmatchIndex(S, -1) {
		// A preceding '.', ',' or '$' means this number's own leading
		// digits are the tail of a decimal, a grouped number or a
		// money figure in the source, not a standalone count the
		// source gives this noun -- the same guard singleDigitCountRe
		// applies to the draft below (review finding).
		if idx[2] > 0 {
			switch S[idx[2]-1] {
			case '.', ',', '$':
				continue
			}
		}
		noun := S[idx[4]:idx[5]]
		if dateStopWords[noun] {
			continue
		}
		if srcCountByNoun[noun] == nil {
			srcCountByNoun[noun] = map[string]bool{}
		}
		srcCountByNoun[noun][normalizedNumberToken(S[idx[2]:idx[3]])] = true
	}
	lowerD := strings.ToLower(d)
	seenDigitNoun := map[string]bool{}
	for _, idx := range singleDigitCountRe.FindAllStringSubmatchIndex(lowerD, -1) {
		// idx[0] is the match start, which is also the digit's position
		// ([0-9] is one byte). A preceding '.', ',' or '$' means the
		// digit is the tail of a decimal ("3.5"), a grouped number
		// ("1,500"), or a money figure ("$5"), not a standalone count
		// (review finding).
		if idx[0] > 0 {
			switch lowerD[idx[0]-1] {
			case '.', ',', '$':
				continue
			}
		}
		digit, noun := lowerD[idx[2]:idx[3]], lowerD[idx[4]:idx[5]]
		if dateStopWords[noun] {
			continue
		}
		key := digit + " " + noun
		if seenDigitNoun[key] {
			continue
		}
		seenDigitNoun[key] = true
		nums, ok := srcCountByNoun[noun]
		if !ok || nums[digit] {
			continue
		}
		var against []string
		for k := range nums {
			against = append(against, k)
		}
		sort.Strings(against)
		findings = append(findings, Flag{"WRONG_COUNT", fmt.Sprintf("%s %s (source asserts %s)", digit, noun, strings.Join(against, "/"))})
	}

	// 2. Counting words tied to enumerations - flag when they contradict the source.
	var srcCounts []int
	for _, m := range srcCountsRe.FindAllStringSubmatch(S, -1) {
		srcCounts = append(srcCounts, wordNum[m[1]])
	}
	srcCountsByTotal := map[string][]int{}
	for _, m := range wrongCountRe.FindAllStringSubmatch(S, -1) {
		k := totalKey(m[2])
		srcCountsByTotal[k] = append(srcCountsByTotal[k], wordNum[strings.ToLower(m[1])])
	}
	for _, m := range wrongCountRe.FindAllStringSubmatch(d, -1) {
		n := wordNum[strings.ToLower(m[1])]
		// "Six of the 11": when the source counts against the same total
		// ("two of the 11"), compare with those counts only. When it never
		// does but gives the total itself, the count is a share of a source
		// number, not a contradiction of unrelated enumerations.
		if ks, ok := srcCountsByTotal[totalKey(m[2])]; ok {
			if !containsInt(ks, n) {
				findings = append(findings, Flag{"WRONG_COUNT", fmt.Sprintf("%s (source asserts %s)", m[0], joinUniqueInts(ks))})
			}
			continue
		}
		if totalInSource(m[2], S) {
			continue
		}
		if len(srcCounts) > 0 && !containsInt(srcCounts, n) {
			findings = append(findings, Flag{"WRONG_COUNT", fmt.Sprintf("%s (source asserts %s)", m[0], joinUniqueInts(srcCounts))})
		}
	}

	// 3. Quoted strings must appear in the source (punctuation-tolerant).
	for _, m := range quoteRe.FindAllStringSubmatch(d, -1) {
		capture := m[1]
		q := strings.TrimSpace(trailingPunctRe.ReplaceAllString(norm(capture), ""))
		if !strings.Contains(Sloose, q) {
			findings = append(findings, Flag{"UNSOURCED_QUOTE", textutil.Slice16(capture, 0, 50)})
		}
	}

	// 4. Capitalized multiword proper nouns (orgs, studies, people) must
	// appear in the source. Headings are skipped first: a heading word or
	// a product/team name in title case reads like a person's name.
	// A sentence's first word is capitalized anyway, so "Before Lookout"
	// is not one name: when an ordinary word (one the draft or source also
	// writes in lower case) starts a sentence, only the words after it are
	// checked, and a single word left over isn't checked at all.
	stop := stopSet(set.KnownNames)
	seenProper := map[string]bool{}
	body := stripHeadingLines(d)
	for _, loc := range properRe.FindAllStringIndex(body, -1) {
		p := body[loc[0]:loc[1]]
		if seenProper[p] {
			continue
		}
		seenProper[p] = true
		first := splitWSRe.Split(p, 2)[0]
		if stop[first] {
			continue
		}
		if strings.Contains(S, norm(p)) {
			continue
		}
		if atSentenceStart(body, loc[0]) && writtenLowercase(first, d, src) {
			rest := strings.TrimSpace(p[len(first):])
			if len(splitWSRe.Split(rest, -1)) < 2 || strings.Contains(S, norm(rest)) {
				continue
			}
			p = rest
		}
		findings = append(findings, Flag{"UNSOURCED_PROPER_NOUN", p})
	}

	// 5. Attributing feeling/opinion/preference to another person = assumed reaction.
	for _, m := range reactionRe.FindAllString(d, -1) {
		if !strings.Contains(S, norm(m)) {
			findings = append(findings, Flag{"ASSUMED_REACTION", m})
		}
	}

	// 6. A causal or absolute claim (UNSOURCED_LINK, round 4 change 2):
	// a draft sentence using one of linkMarkers needs a source sentence
	// using the same marker and sharing at least 2 content words with it
	// -- not just true facts nearby. One flag per draft sentence.
	srcSentences := textutil.SplitSentences(src)
	for _, p := range textutil.SplitSentences(d) {
		if !linkMarkerRe.MatchString(p.Text) {
			continue
		}
		if linkSourced(p.Text, srcSentences) {
			continue
		}
		findings = append(findings, Flag{"UNSOURCED_LINK", textutil.Slice16(strings.TrimSpace(p.Text), 0, 60)})
	}

	// 7. A relative-day word the draft copies verbatim from a matching
	// source sentence is probably still dated to the source's own day, not
	// today; a currency word with no matching source sentence behind it is
	// likewise an unsupported claim that the status still holds. One flag
	// per draft sentence: the emitted Val is only the sentence excerpt, so
	// deduping on phrase+sentence (review finding) let a sentence tripping
	// two different phrases (a relative day and a currency word) come back
	// as two identical-looking findings.
	seenDate := map[string]bool{}
	for _, ds := range textutil.SplitSentences(d) {
		sentence := strings.TrimSpace(ds.Text)
		if sentence == "" {
			continue
		}
		draftWords := dateContentWords(sentence)
		flagOnce := func() {
			if seenDate[sentence] {
				return
			}
			seenDate[sentence] = true
			findings = append(findings, Flag{"COPIED_RELATIVE_DATE", textutil.Slice16(sentence, 0, 60)})
		}
		for _, phrase := range relativeDayPhrases {
			re := relativeDayRes[phrase]
			if re.MatchString(sentence) && hasMatchingSourceSentence(re, srcSentences, draftWords) {
				flagOnce()
			}
		}
		for _, phrase := range currencyPhrases {
			re := currencyRes[phrase]
			if re.MatchString(sentence) && !hasMatchingSourceSentence(re, srcSentences, draftWords) {
				flagOnce()
			}
		}
	}

	// 8. UNLABELLED_FIGURE (round 5 change 4): a draft number that matches
	// a source number must keep the source's own words for what it counts.
	// A number the source never literally writes (an unsourced figure, or
	// one only derivable from the source's own arithmetic) has no label to
	// compare against and is skipped here.
	draftSentences := textutil.SplitSentences(d)
	seenFigure := map[string]bool{}
	for _, loc := range numberRe.FindAllStringIndex(d, -1) {
		n := d[loc[0]:loc[1]]
		bare, exact := normalizedNumberToken(n), norm(n)
		if !bareSrcNums[bare] && !exactSrcNums[exact] {
			continue
		}
		sentence := sentenceContaining(draftSentences, loc[0])
		key := n + "\x00" + sentence
		if seenFigure[key] {
			continue
		}
		seenFigure[key] = true
		runs := sourceLabelRuns(S, bare, exact)
		if len(runs) == 0 || sentenceHasAnyRun(sentence, runs) {
			continue
		}
		findings = append(findings, Flag{"UNLABELLED_FIGURE", fmt.Sprintf("%s (source: %s)", n, joinRuns(runs))})
	}

	// 8. UNSOURCED_PAIRING (round 5 change 1): a capitalized word the
	// source also capitalizes, joined in a draft sentence to facts no
	// single source sentence joins it to -- the shape behind the
	// critique's own example, a small unsourced detail about the sign-up
	// sheet's recipients. Sentence-initial words, the stop set (plus
	// calendar words), and a greeting line or bare "Name," opener are
	// skipped: they're capitalized for reasons that have nothing to do
	// with being paired with a claim.
	pStop := pairingStop(set.KnownNames)
	seenPairing := map[string]bool{}
	for i, ds := range textutil.SplitSentences(d) {
		sentence := strings.TrimSpace(ds.Text)
		if sentence == "" {
			continue
		}
		if i == 0 && greetingLineRe.MatchString(sentence) {
			continue
		}
		others := textutil.ContentWords(sentence)
		for mi, word := range capWordRe.FindAllString(sentence, -1) {
			if mi == 0 || pStop[word] {
				continue
			}
			key := word + "\x00" + sentence
			if seenPairing[key] {
				continue
			}
			seenPairing[key] = true
			if !hasCapWord(word, src) {
				continue // the source never capitalizes this word either
			}
			if pairingSourced(word, removeWord(others, strings.ToLower(word)), srcSentences) {
				continue
			}
			findings = append(findings, Flag{"UNSOURCED_PAIRING",
				fmt.Sprintf("%s: %s", word, textutil.Slice16(sentence, 0, 60))})
		}
	}

	// 9. DECIDED_VS_OPEN (round 5 change 1): a draft sentence calls a
	// decision closed when a source sentence on the same topic calls it
	// still open, and no source sentence uses the same decided word for
	// it. One flag per draft sentence.
	for _, ds := range textutil.SplitSentences(d) {
		sentence := strings.TrimSpace(ds.Text)
		if sentence == "" || negationRe.MatchString(sentence) {
			continue
		}
		draftWords := textutil.ContentWords(sentence)
		for _, dm := range decidedRe.FindAllString(sentence, -1) {
			if !decidedContradicted(dm, draftWords, srcSentences) {
				continue
			}
			findings = append(findings, Flag{"DECIDED_VS_OPEN", textutil.Slice16(sentence, 0, 60)})
			break
		}
	}

	// 10. UNSOURCED_TASK (1.4 Task 8): a sentence giving a named person a
	// dated task ("Morgan Ashby owns ... before December 15", "Owner:
	// Morgan Ashby, before ...") that no source sentence gives them: none
	// holds the name's last word plus 2 or more of the task's own words.
	// Header and roster lines name everyone without giving anyone a task,
	// so they don't count as source sentences here. It reads the draft
	// before the signature cut, because a signature line like "Morgan"
	// also starts "Morgan Ashby owns ..." and would cut the task off.
	var taskSrc []textutil.Piece
	for _, ln := range strings.Split(src, "\n") {
		if !peopleLineRe.MatchString(ln) {
			taskSrc = append(taskSrc, textutil.SplitSentences(ln)...)
		}
	}
	for _, line := range strings.Split(uncut, "\n") {
		for _, p := range textutil.SplitSentences(line) {
			s := strings.TrimSpace(p.Text)
			m := taskRe.FindStringSubmatch(s)
			if m == nil {
				continue
			}
			name, scope := m[2], s
			if m[1] != "" {
				// An Owner field's task and date are its whole list item
				// ("Owner: <role>. Due: before ...").
				name, scope = m[1], line
			}
			if !taskDateRe.MatchString(scope) {
				continue
			}
			words := textutil.ContentWords(scope)
			for _, w := range strings.Fields(strings.ToLower(name)) {
				words = removeWord(words, w)
			}
			if pairingSourced(name[strings.LastIndexAny(name, " \t")+1:], words, taskSrc) {
				continue
			}
			findings = append(findings, Flag{UnsourcedTask, fmt.Sprintf("%s: %s", name, textutil.Slice16(s, 0, 60))})
		}
	}

	return findings
}

// UnsourcedTask is check 10's flag type. It is a note on documents only
// (the mcp package drops it on replies and messages).
const UnsourcedTask = "UNSOURCED_TASK"

// taskRe finds a named person given a task: an Owner field, or a
// two-word name followed by an owner verb. taskDateRe is the date cue the
// same sentence must also carry. peopleLineRe is an email header line
// that lists people, or a table row with no digit in it (a roster row).
// shortcut: both patterns are loose on purpose. A bare "by" ("by email")
// passes the date cue, and two capitalized words before an owner verb can be
// a role or team ("Network Operations owns"). A loose match costs a note the
// writer reads once on a document (never on a reply, never a failed check),
// and the pairing test must still find no source; tuned on the release's 18
// tasks and held out on 34 with 0 flags on 21 clean ones. Tighten to a real
// date token and person names if saved drafts show these notes misfiring.
var (
	taskRe       = regexp.MustCompile(`\bOwners?\**:\**\s*([A-Z][a-zA-Z'-]+[ \t]+[A-Z][a-zA-Z'-]+)|\b([A-Z][a-zA-Z'-]+[ \t]+[A-Z][a-zA-Z'-]+)(?:,\s+who)?\s+(?:owns|will|obtains|works\s+with|asks|confirms|requests|is\s+to|is\s+going\s+to|to\s+[a-z])`)
	taskDateRe   = regexp.MustCompile(`(?i)\b(?:by|before|due)\b`)
	peopleLineRe = regexp.MustCompile(`^[ \t]*(?:(?:To|From|Cc|CC|Bcc|Attendees)[ \t]*:|\|[^0-9]*$)`)
)

// isWordByte reports whether b is one of \b's own word-boundary bytes
// (RE2's \b is ASCII-only: [0-9A-Za-z_]).
func isWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// hasWholeWord reports whether word appears in text as a whole word
// (the same boundary `\b`+word+`\b` would match), case-sensitive. A
// plain scan, not a compiled regexp: hasCapWord and writtenLowercase
// call this once per candidate word against every source sentence
// (review finding: O(draftCapWords x sourceSentences) regex
// compilations otherwise), and a scan needs no compile step at all.
func hasWholeWord(word, text string) bool {
	if word == "" {
		return false
	}
	for i := 0; i+len(word) <= len(text); {
		idx := strings.Index(text[i:], word)
		if idx < 0 {
			return false
		}
		start, end := i+idx, i+idx+len(word)
		if (start == 0 || !isWordByte(text[start-1])) && (end == len(text) || !isWordByte(text[end])) {
			return true
		}
		i = start + 1
	}
	return false
}

// hasCapWord reports whether word (kept at its own case) appears as a
// whole word in text.
func hasCapWord(word, text string) bool {
	return hasWholeWord(word, text)
}

// removeWord returns words with every occurrence of w (lowercased) left out.
func removeWord(words []string, w string) []string {
	out := make([]string, 0, len(words))
	for _, x := range words {
		if x != w {
			out = append(out, x)
		}
	}
	return out
}

// pairingSourced reports whether some source sentence holds word (same
// case) plus 2 or more of others, the draft sentence's other content
// words.
func pairingSourced(word string, others []string, srcSentences []textutil.Piece) bool {
	for _, sp := range srcSentences {
		if hasCapWord(word, sp.Text) && sharedWordCount(others, textutil.ContentWords(sp.Text)) >= 2 {
			return true
		}
	}
	return false
}

// decidedContradicted reports whether some source sentence shares 2 or
// more content words with the draft sentence, holds one of openWords, and
// does not itself hold decidedWord -- a status the source still calls
// open, with nothing in that same source sentence calling it decided too.
func decidedContradicted(decidedWord string, draftWords []string, srcSentences []textutil.Piece) bool {
	dmRe := buildAltRe([]string{decidedWord})
	for _, sp := range srcSentences {
		if !openRe.MatchString(sp.Text) {
			continue
		}
		if sharedWordCount(draftWords, textutil.ContentWords(sp.Text)) < 2 {
			continue
		}
		if dmRe.MatchString(sp.Text) {
			continue // the source calls it decided here too: not a clean contradiction
		}
		return true
	}
	return false
}

// linkSourced reports whether sentence's causal/absolute claim is backed:
// some source sentence also holds a linkMarkers phrase and shares at
// least 2 content words with sentence.
func linkSourced(sentence string, srcSentences []textutil.Piece) bool {
	draftWords := textutil.ContentWords(sentence)
	for _, sp := range srcSentences {
		if !linkMarkerRe.MatchString(sp.Text) {
			continue
		}
		if sharedWordCount(draftWords, textutil.ContentWords(sp.Text)) >= 2 {
			return true
		}
	}
	return false
}

// sharedWordCount is the number of distinct words a and b have in common.
func sharedWordCount(a, b []string) int {
	set := make(map[string]bool, len(b))
	for _, w := range b {
		set[w] = true
	}
	seen := map[string]bool{}
	n := 0
	for _, w := range a {
		if seen[w] {
			continue
		}
		seen[w] = true
		if set[w] {
			n++
		}
	}
	return n
}

// SourcedFlag is a Flag the combined check also knows the provenance of:
// ModelSupplied is true only when realSource alone can't support the
// claim and modelNotes can, by a plain match rather than the arithmetic
// derivedFromSource allows.
type SourcedFlag struct {
	Flag
	ModelSupplied bool `json:"model_supplied,omitempty"`
}

// flagKey identifies a Flag by its type and value, for comparing two Run
// results regardless of which source produced them.
func flagKey(f Flag) string { return f.Type + "\x00" + f.Val }

// RunWithSource is Run, but checks draft against two sources with
// different trust: realSource (source files, and the person's own
// request Byline recorded itself) and modelNotes (source_text, written
// by the model). A claim realSource alone can't support but modelNotes
// can is still flagged, tagged ModelSupplied, so the model's own notes
// can never silently stand in for a real source (W3, the fact check's
// own laundering problem). The one exception is a number modelNotes
// supports only through derivedFromSource (a sum, difference, percentage
// or ratio of two nearby figures): SKILL.md already requires that
// arithmetic run in a tool, so a derivation modelNotes shows is treated
// the same as one realSource shows, and passes clean.
func RunWithSource(set *rules.Set, draft, realSource, modelNotes string) []SourcedFlag {
	real := Run(set, draft, realSource)
	if strings.TrimSpace(modelNotes) == "" {
		out := make([]SourcedFlag, len(real))
		for i, f := range real {
			out[i] = SourcedFlag{Flag: f}
		}
		return out
	}

	combinedSrc := realSource
	if strings.TrimSpace(combinedSrc) != "" {
		combinedSrc += "\n\n"
	}
	combinedSrc += modelNotes
	combined := Run(set, draft, combinedSrc)
	stillUnsupported := map[string]bool{}
	for _, f := range combined {
		stillUnsupported[flagKey(f)] = true
	}

	var out []SourcedFlag
	for _, f := range real {
		if stillUnsupported[flagKey(f)] {
			// Unsupported even with modelNotes added: not a model-notes
			// claim, just plain unsourced.
			out = append(out, SourcedFlag{Flag: f})
			continue
		}
		if f.Type == "UNSOURCED_NUMBER" && derivedFromSource(f.Val, modelNotes) {
			continue // a tool-computed figure (SKILL.md Step 3): passes clean.
		}
		out = append(out, SourcedFlag{Flag: f, ModelSupplied: true})
	}
	return out
}

// listMarkerRe matches a line's leading list marker and spaces only.
var listMarkerRe = regexp.MustCompile(`^[ \t]*(?:[-*+\x{2022}]|\d+[.)])?[ \t]*$`)

// atSentenceStart reports whether position i in text starts a sentence:
// the start of a line (after any list marker), or after ". ", "! ", "? "
// or ": ".
func atSentenceStart(text string, i int) bool {
	lineStart := strings.LastIndex(text[:i], "\n") + 1
	if listMarkerRe.MatchString(text[lineStart:i]) {
		return true
	}
	before := strings.TrimRight(text[:i], " \t")
	return before != "" && strings.ContainsAny(before[len(before)-1:], ".!?:")
}

// writtenLowercase reports whether word also appears in lower case, as a
// whole word, in the draft or the source: the sign it's an ordinary word
// rather than part of a name.
func writtenLowercase(word, draft, source string) bool {
	lw := strings.ToLower(word)
	if lw == word {
		return false
	}
	return hasWholeWord(lw, draft) || hasWholeWord(lw, source)
}

// totalInSource reports whether total (a digit string or a number word,
// as wrongCountRe captures it) appears in the normalized source as a whole
// number, in digits or in words.
func totalInSource(total, normSource string) bool {
	t := strings.ToLower(total)
	digits, words := "", []string{}
	if v, ok := wordNum[t]; ok {
		digits, words = strconv.Itoa(v), []string{t}
	} else if v, err := strconv.Atoi(t); err == nil {
		digits = t
		for w, n := range wordNum {
			if n == v {
				words = append(words, w)
			}
		}
	}
	if digits != "" && regexp.MustCompile(`(?:^|[^0-9.,])`+digits+`(?:$|[^0-9.,]|[.,](?:$|[^0-9]))`).MatchString(normSource) {
		return true
	}
	for _, w := range words {
		if regexp.MustCompile(`\b` + w + `\b`).MatchString(normSource) {
			return true
		}
	}
	return false
}

// totalKey is a count's total as digits, so "five" and "5" compare equal.
func totalKey(total string) string {
	t := strings.ToLower(total)
	if v, ok := wordNum[t]; ok {
		return strconv.Itoa(v)
	}
	return t
}
