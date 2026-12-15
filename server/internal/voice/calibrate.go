package voice

import (
	"math"
	"regexp"
	"sort"
	"strings"

	"byline/internal/rules"
	"byline/internal/textutil"
)

// minCalibrateWords is I2's floor (gate-p12-p5-review.md): a message under
// this many words is too short to calibrate from, since one short reply
// ("Thanks, will do.") could otherwise drag a whole metric's range to 0.
const minCalibrateWords = 40

// Calibrate derives baseline ranges from a corpus of a person's own
// messages, separated by lines that are exactly "---". It measures with no
// signature lines (Requests, R4), since a calibration corpus has none to
// cut. Only messages of 40 or more words count (minCalibrateWords); it
// returns nil when fewer than 3 of those qualify.
func Calibrate(corpus string) map[string]any {
	measured := qualifyingMessages(corpus)
	if len(measured) < 3 {
		return nil
	}

	baseline := map[string]any{}
	for _, sm := range ScoredMetrics {
		vals := make([]float64, len(measured))
		for i, m := range measured {
			vals[i] = metricValue(m, sm.Key)
		}
		sort.Float64s(vals)
		lo := textutil.ToFixed(percentile(vals, 10)*0.9, 2)
		hi := textutil.ToFixed(percentile(vals, 90)*1.1, 2)
		baseline[sm.Key] = map[string]any{"lo": lo, "hi": hi}
	}
	target := map[string]any{"baseline": baseline}
	if !usesColonOrBracket(corpus) {
		target[rules.VoiceKeyColonsAndBrackets] = noColonsOrBracketsLine
	}
	return target
}

// noColonsOrBracketsLine is the brief's line for a writer whose own messages
// hold no colon and no bracket (research/voice-causes.md theme 3b): the
// brief's generic punctuation defaults let a colon or a bracketed aside
// through, and copying a source's bracket or labelling a line with a colon is
// a tell for this writer. The caveat goes in a clause so it stays next to its
// figure.
const noColonsOrBracketsLine = `No colons and no brackets in a reply body, because none of the person's own messages has one. Give a caveat as a clause ("but that covers the first month only"), never in brackets.`

var (
	// emojiCodeRe is a Slack ":emoji:" code, dropped before colons are counted.
	emojiCodeRe = regexp.MustCompile(`:[A-Za-z0-9_+\-]+:`)
	// colonRe is a colon used as punctuation: followed by a space, the end of
	// a line, a markdown or Slack label mark ("**Update:**", "_Note:_") or a
	// closing quote, so a time ("10:30") or a link ("https://") isn't one.
	colonRe   = regexp.MustCompile(`(?m):(?:[ \t*_"'\x{201D}\x{2019}]|$)`)
	bracketRe = regexp.MustCompile(`[()\[\]]`)
	// refDefRe is a markdown reference definition, "[1]: https://example.com":
	// link plumbing like a header line, so its colon and brackets don't count.
	// The target is a web or mail address only, so "[FYI]: <@U12345> ..." (a
	// Slack tag) is still the writer's own bracket and colon.
	refDefRe = regexp.MustCompile(`(?m)^[ \t]*\[([^\]\n]+)\]:[ \t]*<?(?:https?://|mailto:)\S*\n?`)
	// mdLinkRe is "[label](address)", the address a web or mail one, allowed one
	// level of parentheses ("Harbour_(port)"). The label stays: "[label]" is
	// the link's brackets, not the writer's. "[draft](v2)" is not a link.
	mdLinkRe = regexp.MustCompile(`\[([^\]\n]*)\]\((?:https?://|mailto:)[^\s()]*(?:\([^\s()]*\)[^\s()]*)*\)`)
	// refMarkRe is "[label]" or "[label][ref]", read only against the message's own definitions.
	refMarkRe = regexp.MustCompile(`\[([^\]\n]*)\](?:\[([^\]\n]*)\])?`)
	urlRe     = regexp.MustCompile(`https?://\S+`)
)

// withoutLinks drops the brackets and parentheses a link carries, so only the
// ones the writer typed as punctuation are left: a "[label](url)" keeps its
// label; "[ref]" and "[label][ref]" count as a link only when the message
// defines ref (defs, matched without regard to case, as markdown does); and a
// URL goes whole, parentheses in it included (that also takes the url of a
// Slack "<url|label>" or an HTML anchor).
// shortcut: a link with a quoted title, a link to a relative path or an anchor,
// or a footnote whose definition isn't a web or mail address, still counts as
// brackets; the writer's own "(like this)" must still count.
func withoutLinks(t string, defs [][]string) string {
	defined := map[string]bool{}
	for _, d := range defs {
		defined[strings.ToLower(d[1])] = true
	}
	t = mdLinkRe.ReplaceAllString(t, "$1")
	t = refMarkRe.ReplaceAllStringFunc(t, func(m string) string {
		sm := refMarkRe.FindStringSubmatch(m)
		switch {
		case sm[2] != "" && defined[strings.ToLower(sm[2])]:
			return sm[1]
		case defined[strings.ToLower(sm[1])]:
			return sm[1] + strings.TrimPrefix(m, "["+sm[1]+"]")
		}
		return m
	})
	return urlRe.ReplaceAllString(t, "")
}

// usesColonOrBracket reports whether any message in corpus holds a colon used
// as punctuation or a round or square bracket, not counting a link's own (see
// withoutLinks). It looks at every message, not only the 40-word ones Calibrate
// measures, so one short message that uses either keeps the line out. Only the
// header lines, the signature and reference-link definitions are cut:
// stripPlumbing's bullets, headings and table rows are text the writer typed,
// so a colon or bracket there counts.
func usesColonOrBracket(corpus string) bool {
	for _, msg := range splitMessages(corpus) {
		t := emojiCodeRe.ReplaceAllString(cutSignature(nil, headerRe.ReplaceAllString(msg, "")), "")
		defs := refDefRe.FindAllStringSubmatch(t, -1)
		t = refDefRe.ReplaceAllString(t, "")
		if colonRe.MatchString(t) || bracketRe.MatchString(withoutLinks(t, defs)) {
			return true
		}
	}
	return false
}

// qualifyingMessages splits corpus into its messages and measures the ones
// with minCalibrateWords or more words; the rest are too short to
// calibrate from.
func qualifyingMessages(corpus string) []Metrics {
	var out []Metrics
	for _, msg := range splitMessages(corpus) {
		m := measure(nil, msg)
		if m.Words >= minCalibrateWords {
			out = append(out, m)
		}
	}
	return out
}

// percentile returns the p-th percentile (0-100) of sorted, a slice
// already in ascending order, by linear interpolation between the two
// nearest ranks.
func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 1 {
		return sorted[0]
	}
	rank := p / 100 * float64(len(sorted)-1)
	lo := int(math.Floor(rank))
	hi := int(math.Ceil(rank))
	if lo == hi {
		return sorted[lo]
	}
	frac := rank - float64(lo)
	return sorted[lo] + frac*(sorted[hi]-sorted[lo])
}

// splitMessages splits corpus into trimmed, non-empty messages on lines
// that are exactly "---" after trimming.
func splitMessages(corpus string) []string {
	normalized := textutil.Normalize(corpus)
	var messages []string
	var cur []string
	flush := func() {
		msg := strings.TrimSpace(strings.Join(cur, "\n"))
		if msg != "" {
			messages = append(messages, msg)
		}
		cur = nil
	}
	for _, line := range strings.Split(normalized, "\n") {
		if strings.TrimSpace(line) == "---" {
			flush()
			continue
		}
		cur = append(cur, line)
	}
	flush()
	return messages
}
