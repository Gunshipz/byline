package mcp

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"byline/internal/lint"
	"byline/internal/paths"
	"byline/internal/rules"
	"byline/internal/state"
	"byline/internal/textutil"
)

// needThreeMessagesMsg is returned, before anything is written, when a
// calibration corpus holds fewer than 3 messages of 40 or more words
// (voice.Calibrate's minCalibrateWords rule).
const needThreeMessagesMsg = "Byline needs at least 3 of your messages of 40 words or more to measure your voice, separated by lines of ---. Add more and try again."

// minSetupWords is the floor byline_setup_save refuses to save a
// real-voice sample under, unless told accept_fewer_words: for someone who
// doesn't have that much writing yet, such as a new hire.
const minSetupWords = 1000

// underMinimumMsg is the one plain sentence for a real-voice sample under
// minSetupWords words: byline_setup_save's refusal (unless told
// accept_fewer_words), and byline_calibrate's preview note, which never
// refuses.
func underMinimumMsg(words int) string {
	return fmt.Sprintf("Byline found only %d words of real writing, fewer than the %d it needs to learn a voice well, so read more of the person's sent mail and Slack, or use messages they paste or a folder of saved messages.", words, minSetupWords)
}

// switchOff is one core rule's string a calibration corpus fires on: a
// candidate for byline_calibrate's preview, and for byline_setup_save to
// silence outright.
type switchOff struct {
	RuleID string `json:"rule_id"`
	String string `json:"string"`
	Count  int    `json:"count"`
}

// hit is one still-active personal rule a calibration corpus fires on,
// reported but never changed.
type hit struct {
	RuleID string `json:"rule_id"`
	Line   int    `json:"line"`
}

// mdStructureLineRe (the organic-sample filter) matches a line that opens
// with a markdown list or heading marker: "- ", "* ", "• ", "# " to
// "###### ", or a number followed by ". " or ") ". A heading needs the
// space, so a Slack "#channel" or "#1234" at the start of a line is kept.
var mdStructureLineRe = regexp.MustCompile(`(?m)^\s*(?:[-*][ \t]|•[ \t]|#{1,6}[ \t]|\d+[.)][ \t])`)

// mdBoldRe matches a markdown "**bold**" span anywhere in a message.
var mdBoldRe = regexp.MustCompile(`\*\*[^*\n]+\*\*`)

// looksDrafted (the organic-sample filter) reports whether msg reads like
// it was drafted by an assistant rather than typed by the person, so a
// calibration corpus should leave it out: markdown structure (a list or
// heading line, or any "**bold**"). It does not count how many general
// phrase rules a message trips: that is the evidence setup is measuring, so
// a writer's own message with two of their phrases in it would be left out
// and both phrases would stay banned. Setup step 7 asks the person about
// each phrase instead.
func looksDrafted(msg string) bool {
	return mdBoldRe.MatchString(msg) || mdStructureLineRe.MatchString(msg)
}

// splitCorpusMessages splits corpus into its messages, on lines holding
// only "---" after trimming (the same split voice.Calibrate measures
// against), each message trimmed; empty messages are dropped.
func splitCorpusMessages(corpus string) []string {
	var messages []string
	var cur []string
	flush := func() {
		msg := strings.TrimSpace(strings.Join(cur, "\n"))
		if msg != "" {
			messages = append(messages, msg)
		}
		cur = nil
	}
	for _, line := range strings.Split(textutil.Normalize(corpus), "\n") {
		if strings.TrimSpace(line) == "---" {
			flush()
			continue
		}
		cur = append(cur, line)
	}
	flush()
	return messages
}

// messageIndexByLine maps each 1-based line number of corpus, after
// textutil.Normalize (the same text lint.Run's own Line numbers count
// against), to the 0-based index of the message that line falls in, or -1
// for a "---" separator line.
func messageIndexByLine(corpus string) []int {
	lines := strings.Split(textutil.Normalize(corpus), "\n")
	idx := make([]int, len(lines))
	cur := 0
	for i, l := range lines {
		if strings.TrimSpace(l) == "---" {
			idx[i] = -1
			cur++
			continue
		}
		idx[i] = cur
	}
	return idx
}

// measure scores a calibration corpus, shared by byline_calibrate and
// byline_setup_save. It first leaves out any message looksDrafted flags;
// kept is what's left, rejoined with "\n---\n". The word count (the ---
// separators excluded), the voice_target baseline voice.Calibrate
// derives from it, and every core string-rule hit are all measured on
// kept alone, never on a left-out message. coreHits lists one entry per
// distinct core rule+string that hits at least 1 kept message (the
// standing rule: never ban a word the person writes; the person is asked about
// each phrase in setup step 7, which is what a second use used to guard
// against). personalHits lists every still-active
// personal rule kept hits, reported but never changed. err is the
// three-messages sentence when kept doesn't hold at least 3 messages of
// 40 or more words.
func measure(corpus string, set *rules.Set) (words int, target map[string]any, coreHits []switchOff, personalHits []hit, kept string, leftOut int, leftOutWords int, err error) {
	coreIDs := map[string]bool{}
	for _, r := range set.Core() {
		coreIDs[r.ID] = true
	}

	var keptMessages []string
	for _, msg := range splitCorpusMessages(corpus) {
		if looksDrafted(msg) {
			leftOut++
			leftOutWords += len(strings.Fields(msg))
			continue
		}
		keptMessages = append(keptMessages, msg)
	}
	kept = strings.Join(keptMessages, "\n---\n")

	target = runVoiceCalibrate(kept)
	if target == nil {
		return 0, nil, nil, nil, "", 0, 0, errors.New(needThreeMessagesMsg)
	}
	words = len(strings.Fields(messagesOnly(kept)))
	if words < minSetupWords {
		// Too little writing to say the person never uses a colon or a bracket.
		delete(target, rules.VoiceKeyColonsAndBrackets)
	}

	lintSet := withCoreBW36(set)
	violations := runLint(lintSet, kept)
	lineIdx := messageIndexByLine(kept)
	type key struct{ id, s string }
	var order []key
	msgSets := map[key]map[int]bool{}
	seenPersonal := map[string]bool{}
	for _, v := range violations {
		if v.String == "" {
			continue // a structural hit, not a banned string
		}
		// BW36 is pooled separately, below: unlike every
		// other core phrase rule, its strings are all one underlying
		// fact (this writer spells British), not independent habits, so
		// it isn't counted per literal string here.
		if v.RuleID == bw36RuleID {
			continue
		}
		if coreIDs[v.RuleID] {
			k := key{v.RuleID, v.String}
			if msgSets[k] == nil {
				msgSets[k] = map[int]bool{}
				order = append(order, k)
			}
			if v.Line-1 >= 0 && v.Line-1 < len(lineIdx) {
				if mi := lineIdx[v.Line-1]; mi >= 0 {
					msgSets[k][mi] = true
				}
			}
			continue
		}
		if !seenPersonal[v.RuleID] {
			personalHits = append(personalHits, hit{RuleID: v.RuleID, Line: v.Line})
			seenPersonal[v.RuleID] = true
		}
	}
	for _, k := range order {
		if n := len(msgSets[k]); n >= 1 {
			coreHits = append(coreHits, switchOff{RuleID: k.id, String: k.s, Count: n})
		}
	}
	british := bw36PooledSwitchOff(violations, strings.Split(textutil.Normalize(kept), "\n"), lineIdx, activeBW36(lintSet))
	if len(british) > 0 {
		target[rules.VoiceKeySpelling] = britishSpellingLine
		// only what is still on is a switch-off to report: an earlier setup's are done
		stillOn := activeBW36(set)
		for _, b := range british {
			if slices.Contains(stillOn, b.String) {
				coreHits = append(coreHits, b)
			}
		}
	}
	return words, target, coreHits, personalHits, kept, leftOut, leftOutWords, nil
}

// activeBW36 returns BW36's active strings, nil when the rule is off or retired.
func activeBW36(set *rules.Set) []string {
	for _, r := range set.Active() {
		if r.ID == bw36RuleID {
			return r.Strings
		}
	}
	return nil
}

// withCoreBW36 returns set with BW36's core strings added back to its active
// ones, so lint finds British spelling in a sample whatever an earlier setup
// switched off. Without it, a writer setup already switched BW36 off for has no
// active strings left to hit: a second setup reads them as American and drops
// their Spelling line.
func withCoreBW36(set *rules.Set) *rules.Set {
	cp := *set
	cp.Rules = slices.Clone(set.Rules)
	for i, r := range cp.Rules {
		if r.ID != bw36RuleID || r.Retired {
			continue
		}
		cp.Rules[i].Strings = slices.Clone(r.Strings)
		for _, c := range set.Core() {
			if c.ID != bw36RuleID {
				continue
			}
			for _, s := range c.Strings {
				if !slices.ContainsFunc(cp.Rules[i].Strings, func(x string) bool { return strings.EqualFold(x, s) }) {
					cp.Rules[i].Strings = append(cp.Rules[i].Strings, s)
				}
			}
		}
	}
	return &cp
}

// britishSpellingLine is the brief's line for a writer whose own messages spell
// British (research/voice-causes.md theme 3c): BW36 goes off for them, but a
// source's American "harbor" still reaches the draft unless the brief says to
// change it. A name or a quote keeps its source spelling. The example words are
// made up: none appears in a retest task, so the retest doesn't partly measure
// the example itself.
// The range advice is here because the release test counts "N through N"
// ranges in this writer's drafts and nothing else told the model to avoid them.
// Its numbers are made up too: a range a retest task holds would let the test
// measure the example, not the rule.
const britishSpellingLine = `Spell the British way, as the person's own messages do (organise, favour, neighbour). Change a source's American spelling of an ordinary word ("harbor" becomes "harbour"), never a name or a quote. Write a range as "67 to 79", not "67 through 79".`

// bw36RuleID is BW36, American spelling (the default):
// the one core rule whose strings are all evidence of a single fact
// about the writer -- they spell British -- rather than independent
// phrase habits.
const bw36RuleID = "W36"

// bw36PooledSwitchOff pools BW36 hits: the general switch-off loop
// above requires the *same* literal string to hit 2 or more kept
// messages before silencing it, which is the right bar for an
// independent phrase habit, but wrong for BW36 -- a British-spelling
// writer who writes "colour" in one message and "centre" in another has
// shown the same one fact twice, even though neither word repeats. This
// pools every BW36 hit by which kept message it's in, and, once 2 or
// more messages hit BW36 at all, switches the whole rule off: it returns
// a switchOff for every string in all (the rule's active strings), the
// ones that haven't turned up yet included, because the one fact is that
// the writer spells British, and a form left banned would contradict it.
//
// lines is the corpus split on newlines, the same lines lineIdx indexes. A
// hit that isn't the writer's own spelling is left out of the pool (see
// bw36HitIsNotTheWriters), because a name used twice would otherwise make
// every later reply British.
func bw36PooledSwitchOff(violations []lint.Violation, lines []string, lineIdx []int, all []string) []switchOff {
	msgs := map[int]bool{}
	quotes := newCorpusQuotes(lines)
	for _, v := range violations {
		if v.RuleID != bw36RuleID || v.String == "" || bw36HitIsNotTheWriters(v, lines, quotes) {
			continue
		}
		if v.Line-1 >= 0 && v.Line-1 < len(lineIdx) {
			if mi := lineIdx[v.Line-1]; mi >= 0 {
				msgs[mi] = true
			}
		}
	}
	if len(msgs) < 2 {
		return nil
	}
	out := make([]switchOff, len(all))
	for i, s := range all {
		out[i] = switchOff{RuleID: bw36RuleID, String: s, Count: len(msgs)}
	}
	return out
}

// singleQuotedRe finds a single-quoted span, which may run onto the next line
// (a quotation wrapped over a line break; a blank line ends it). The opening
// quote must follow a non-letter and the closing one precede a non-letter,
// and an apostrophe followed by a letter ("organisation's") stays inside the
// span, so the apostrophe in "don't" or "writers'" never opens or closes one.
// lint skips only double-quoted spans, so a quotation in single quotes reaches
// BW36.
const quoteBody = `(?:[^'\n]|'\p{L})+`

var singleQuotedRe = regexp.MustCompile(`(?m)(?:^|[^\p{L}\p{N}])'(` + quoteBody + `(?:\n` + quoteBody + `)?)'(?:[^\p{L}\p{N}]|$)`)

// curlySingleQuotes maps curly single quotes to straight ones, as lint does.
var curlySingleQuotes = strings.NewReplacer("\u2018", "'", "\u2019", "'")

// corpusQuotes is a corpus's single-quoted spans, found once for all of its
// BW36 hits (finding them per hit took 41 s on a 46,000-word corpus).
type corpusQuotes struct {
	text   string  // the corpus with curly single quotes made straight
	starts []int   // byte offset in text of each line
	spans  [][]int // singleQuotedRe's matches in text
}

func newCorpusQuotes(lines []string) corpusQuotes {
	q := corpusQuotes{text: curlySingleQuotes.Replace(strings.Join(lines, "\n")), starts: []int{0}}
	for i, c := range q.text {
		if c == '\n' {
			q.starts = append(q.starts, i+1)
		}
	}
	q.spans = singleQuotedRe.FindAllStringSubmatchIndex(q.text, -1)
	return q
}

// bw36HitIsNotTheWriters reports whether a BW36 hit is a name, or words from
// someone else, not the writer's own spelling: a match that starts with a
// capital letter (a name such as "Harlow Centre"; a British writer's
// sentence-opening "Colour" is lost too, which errs toward the American
// default), a line that starts with ">" (a quoted reply), or a match that
// sits only inside single quotes (pairing runs over the whole corpus, so a
// quotation wrapped onto the next line counts). The test writer's lower-case
// "colour" in their own sentence still counts.
// shortcut: a quotation wrapped over two or more line breaks still counts, and
// so does one with a plural possessive's apostrophe ("the teams' plan") inside
// it; the person's yes in setup step 7 is the backstop.
func bw36HitIsNotTheWriters(v lint.Violation, lines []string, q corpusQuotes) bool {
	if r, _ := utf8.DecodeRuneInString(v.Match); unicode.IsUpper(r) {
		return true
	}
	if v.Line-1 < 0 || v.Line-1 >= len(lines) {
		return false
	}
	if strings.HasPrefix(strings.TrimSpace(lines[v.Line-1]), ">") {
		return true
	}
	if v.Match == "" {
		return false
	}
	start, end := q.starts[v.Line-1], len(q.text)
	if v.Line < len(q.starts) {
		end = q.starts[v.Line] - 1
	}
	occurrences := foldIndexes(q.text[start:end], v.Match)
	for _, at := range occurrences {
		inside := false
		for _, sp := range q.spans {
			if start+at[0] >= sp[2] && start+at[1] <= sp[3] {
				inside = true
			}
		}
		if !inside {
			return false
		}
	}
	return len(occurrences) > 0
}

// foldIndexes is the [start, end) byte offsets of each non-overlapping
// occurrence of sub in s, ignoring case as a (?i) regexp does: two runes match
// when one is in the other's unicode.SimpleFold set. It reads s in place, so
// the offsets stay aligned with s (and with the quote spans found in it).
// Lowering s first would not: U+0130 changes length when lowered, and the
// Kelvin sign and the long s fold to k and s in a regexp but not under ToLower.
func foldIndexes(s, sub string) [][2]int {
	var out [][2]int
	for i := 0; i < len(s); {
		n := 0
		for _, r := range sub {
			sr, w := utf8.DecodeRuneInString(s[i+n:])
			if w == 0 || !foldEqual(sr, r) {
				n = 0
				break
			}
			n += w
		}
		if n > 0 {
			out = append(out, [2]int{i, i + n})
			i += n
			continue
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	return out
}

// foldEqual reports whether a and b are the same rune or case variants of it.
func foldEqual(a, b rune) bool {
	if a == b {
		return true
	}
	for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
		if r == b {
			return true
		}
	}
	return false
}

// messagesOnly strips the --- separator lines from a calibration corpus,
// for an accurate word count.
func messagesOnly(corpus string) string {
	var kept []string
	for _, l := range strings.Split(textutil.Normalize(corpus), "\n") {
		if strings.TrimSpace(l) == "---" {
			continue
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, "\n")
}

// refuseIfNewerFormat reports state.ErrNewerFormat (the lead ruling,
// 2026-11-10) as the same plain sentence state already uses elsewhere
// for it, before byline_calibrate or byline_setup_save ever calls
// currentRules -- which, like loadSet, treats a newer-format my-rules.json
// as just another broken file and quietly degrades to core rules only,
// losing the distinction a refusal needs. Any other error is nil here;
// the caller still goes on to currentRules for that.
func refuseIfNewerFormat() error {
	if _, err := state.LoadMyRules(); errors.Is(err, state.ErrNewerFormat) {
		return friendlyStateError(err)
	}
	return nil
}

// refuseIfRulesUnreadable reports any LoadMyRules error at all (gate
// finding I3), not just a newer format: byline_setup_save must check
// my-rules.json can be read before it writes a single file, unlike
// byline_calibrate's read-only preview (refuseIfNewerFormat above), which
// still falls back like every other checker tool for a plain unreadable
// file.
func refuseIfRulesUnreadable() error {
	if _, err := state.LoadMyRules(); err != nil {
		return friendlyStateError(err)
	}
	return nil
}

func calibrateTool() Tool {
	return Tool{
		Name:        "byline_calibrate",
		Description: "Previews what setup would learn from a sample of the person's own messages, without changing anything.",
		Args:        []Arg{{"corpus", "string", true}},
		Handler: func(args map[string]any) (any, error) {
			if err := refuseIfNewerFormat(); err != nil {
				return nil, err
			}
			set, warning, err := currentRules()
			if err != nil {
				return nil, friendlyStateError(err)
			}
			words, target, coreHits, _, _, leftOut, leftOutWords, err := measure(args["corpus"].(string), set)
			if err != nil {
				return nil, err
			}
			if coreHits == nil {
				coreHits = []switchOff{}
			}
			out := map[string]any{"words": words, "voice_target": target, "would_switch_off": coreHits, "left_out": leftOut, "left_out_words": leftOutWords}
			if words < minSetupWords {
				out["note"] = underMinimumMsg(words)
			}
			return withWarning(out, warning), nil
		},
	}
}

func setupSaveTool() Tool {
	return Tool{
		Name:        "byline_setup_save",
		Description: "Saves setup's writing profile, sample messages and real-voice sample, and silences any core rule the person's own messages trip.",
		Args: []Arg{
			{"profile", "string", true},
			{"exemplars", "string", true},
			{"real_voice", "string", true},
			{"signature_lines", "array", false},
			{"accept_fewer_words", "boolean", false},
		},
		Handler: handleSetupSave,
	}
}

func handleSetupSave(args map[string]any) (any, error) {
	if err := refuseIfRulesUnreadable(); err != nil {
		return nil, err
	}

	profile := args["profile"].(string)
	exemplars := args["exemplars"].(string)
	realVoice := args["real_voice"].(string)

	signatureLines, err := parseSignatureLines(args["signature_lines"])
	if err != nil {
		return nil, err
	}

	set, warning, err := currentRules()
	if err != nil {
		return nil, friendlyStateError(err)
	}
	words, target, coreHits, personalHits, kept, leftOut, leftOutWords, err := measure(realVoice, set)
	if err != nil {
		return nil, err
	}
	if words < minSetupWords {
		accept, _ := args["accept_fewer_words"].(bool)
		if !accept {
			return nil, errors.New(underMinimumMsg(words))
		}
	}

	var backups []string
	for _, wf := range []struct{ path, data string }{
		{paths.ProfilePath(), profile},
		{paths.ExemplarsPath(), exemplars},
		{paths.RealVoicePath(), kept},
	} {
		b, werr := state.WriteVoiceFile(wf.path, []byte(wf.data))
		if werr != nil {
			return nil, werr
		}
		if b != "" {
			backups = append(backups, b)
		}
	}

	var switchedOff []switchOffAdded
	rulesBackup, err := state.UpdateMyRules(func(doc map[string]any) error {
		switchedOff = applySetupSave(doc, target, coreHits, signatureLines)
		return nil
	})
	if err != nil {
		return nil, friendlyStateError(err)
	}
	if rulesBackup != "" {
		backups = append(backups, rulesBackup)
	}

	if _, err := rules.Generate(); err != nil {
		return nil, err
	}

	if personalHits == nil {
		personalHits = []hit{}
	}
	if backups == nil {
		backups = []string{}
	}
	if switchedOff == nil {
		switchedOff = []switchOffAdded{}
	}
	return withWarning(map[string]any{
		"words":              words,
		"voice_target":       target,
		"personal_rule_hits": personalHits,
		"backups":            backups,
		"saved":              []string{paths.ProfilePath(), paths.ExemplarsPath(), paths.RealVoicePath(), paths.MyRulesPath()},
		"switched_off":       switchedOff,
		"brief_stamp":        firstLineOf(paths.BriefPath()),
		"left_out":           leftOut,
		"left_out_words":     leftOutWords,
	}, warning), nil
}

// parseSignatureLines validates the optional signature_lines argument:
// absent means "leave it alone" (nil); present means a list of strings,
// each non-empty after trimming.
func parseSignatureLines(v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	if !isStringList(v) {
		return nil, errors.New(`"signature_lines" must be a list of strings.`)
	}
	list := v.([]any)
	out := make([]string, 0, len(list))
	for _, item := range list {
		s := item.(string)
		if strings.TrimSpace(s) == "" {
			return nil, errors.New(`"signature_lines" entries must not be blank.`)
		}
		out = append(out, s)
	}
	return out, nil
}

// switchOffAdded is one switch-off a setup save actually appended to
// my-rules.json, for the save result's switched_off (gate finding I4):
// every core hit the corpus trips, minus the ones already silenced from
// an earlier save.
type switchOffAdded struct {
	RuleID string `json:"rule_id"`
	String string `json:"string"`
}

// applySetupSave sets each key of target into doc's voice_target (other
// keys stay), switches off every core hit not already silenced (today's
// reason), and, when given, replaces doc's signature_lines. It returns
// the switch-offs it actually appended, so the save result (gate finding
// I4) never has to guess from calibrate's possibly-stale preview.
func applySetupSave(doc map[string]any, target map[string]any, coreHits []switchOff, signatureLines []string) []switchOffAdded {
	vt, _ := doc["voice_target"].(map[string]any)
	if vt == nil {
		vt = map[string]any{}
	}
	// Setup owns these lines: a later save on samples that do use a colon or a
	// bracket, or that don't spell British, must drop them, not keep the
	// earlier ones.
	delete(vt, rules.VoiceKeyColonsAndBrackets)
	delete(vt, rules.VoiceKeySpelling)
	for k, v := range target {
		vt[k] = v
	}
	doc["voice_target"] = vt

	off, _ := doc["switch_off"].(map[string]any)
	if off == nil {
		off = map[string]any{}
	}
	today := time.Now().Format("2006-01-02")
	var added []switchOffAdded
	for _, h := range coreHits {
		list, _ := off[h.RuleID].([]any)
		if switchOffHasString(list, h.String) {
			continue
		}
		reason := fmt.Sprintf("You write this yourself (found in your own messages at setup, %s).", today)
		if h.RuleID == bw36RuleID {
			// the whole rule goes, so most of its strings were never in the messages
			reason = fmt.Sprintf("You spell British yourself (two or more of your messages used British spelling at setup, %s).", today)
		}
		list = append(list, map[string]any{
			"string": h.String,
			"reason": reason,
		})
		off[h.RuleID] = list
		added = append(added, switchOffAdded{RuleID: h.RuleID, String: h.String})
	}
	doc["switch_off"] = off

	if signatureLines != nil {
		arr := make([]any, len(signatureLines))
		for i, s := range signatureLines {
			arr[i] = s
		}
		doc["signature_lines"] = arr
	}
	return added
}

func switchOffHasString(list []any, s string) bool {
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if str, _ := m["string"].(string); strings.EqualFold(str, s) {
			return true
		}
	}
	return false
}
