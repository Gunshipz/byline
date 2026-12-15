package mcp

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"byline/internal/lint"
	"byline/internal/paths"
	"byline/internal/state"
	"byline/internal/version"
	"byline/internal/voice"
)

// corpusOf joins msgs into a calibration corpus, each separated by its
// own line of "---".
func corpusOf(msgs ...string) string {
	return strings.Join(msgs, "\n---\n")
}

// filler returns a string of exactly n space-separated words, so a test
// can build a calibration corpus that reaches minSetupWords without
// hand-typing thousands of words.
func filler(n int) string {
	return strings.Repeat("word ", n-1) + "word"
}

// underMinCorpus is 3 real messages (each over voice.Calibrate's 3-of-40
// floor) that together hold well under minSetupWords.
var underMinCorpus = corpusOf(
	"Thanks for the quick update on where things stand with the rollout this week. The pilot sites are still on track for next month, the training materials are nearly finished, and I expect to have the final budget numbers ready before Thursday's planning review so everyone can see the full picture at once.",
	"Sounds good, I'll move our sync to Thursday afternoon so it doesn't conflict with the budget review, and I'll send a short agenda ahead of time covering the open questions from last week along with the two items the vendor still owes us answers on before the renewal date.",
	"Done today with the updated deck and the summary notes from this week's reviews. I moved the remaining open items into next week's agenda, confirmed the room booking for Thursday, and let the vendor know we would follow up once finance finishes checking the latest numbers.",
)

// atOrAboveMinCorpus is 3 qualifying messages whose total is comfortably
// at or above minSetupWords (1000), without hand-typing that much text.
var atOrAboveMinCorpus = corpusOf(filler(1400), filler(1400), filler(1400))

// assertContainsSwitchOff fails unless v (a decoded would_switch_off or
// switch_off list) holds an entry for ruleID and str.
func assertContainsSwitchOff(t *testing.T, v any, ruleID, str string) {
	t.Helper()
	list, _ := v.([]any)
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m["rule_id"] == ruleID && m["string"] == str {
			return
		}
	}
	t.Fatalf("no switch-off entry for %s/%q in %v", ruleID, str, v)
}

// assertNoSwitchOff fails if v (a decoded would_switch_off or switch_off
// list) holds an entry for ruleID and str.
func assertNoSwitchOff(t *testing.T, v any, ruleID, str string) {
	t.Helper()
	list, _ := v.([]any)
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m["rule_id"] == ruleID && m["string"] == str {
			t.Fatalf("unexpected switch-off entry for %s/%q in %v", ruleID, str, v)
		}
	}
}

// assertNoViolationFor fails if lintOut's violations include one for
// ruleID.
func assertNoViolationFor(t *testing.T, lintOut map[string]any, ruleID string) {
	t.Helper()
	list, _ := lintOut["violations"].([]any)
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m["rule_id"] == ruleID {
			t.Fatalf("unexpected violation for %q in %v", ruleID, lintOut["violations"])
		}
	}
}

func TestCalibrate_IsAReadOnlyPreview(t *testing.T) {
	home := setupHome(t)
	r := firstCoreStringRule(t)
	before := snapshot(t, home)
	msgs := []string{
		"Hi team, quick note before tomorrow's sync. I " + r.Strings[0] + " when it comes to how the rollout is tracking: the vendor contract for the new scheduling tool is signed, the two pilot sites have confirmed their dates, and the training materials are nearly finished, so unless something changes overnight we're on track for next week's launch without any slip in the plan we agreed on last month.",
		"Thanks, that works for me. I " + r.Strings[0] + " too on this one, and I moved our planning review to Thursday afternoon so the whole group can join without conflicting with the budget meeting, and I'll send a short agenda beforehand covering the open questions from last week along with the two items the vendor still owes us answers on.",
		"See you Friday. I'll bring the updated slide deck and the latest numbers from the pilot sites so we can walk through what changed since the last review, and if anyone has feedback on the rollout plan before then, just reply here and I'll fold it in before the meeting starts.",
	}
	corpus := corpusOf(msgs...)
	out, isErr, _ := callTool(t, NewServer(), "byline_calibrate", map[string]any{"corpus": corpus})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["words"], json.Number(fmt.Sprint(len(strings.Fields(strings.Join(msgs, " "))))))
	want(t, out["voice_target"], jsonRoundTrip(t, voice.Calibrate(corpus)))
	assertContainsSwitchOff(t, out["would_switch_off"], r.ID, r.Strings[0])
	want(t, snapshot(t, home), before)
}

func TestCalibrate_NeedsThreeMessages(t *testing.T) {
	setupHome(t)
	s := NewServer()
	for tool, args := range map[string]map[string]any{
		"byline_calibrate":  {"corpus": corpusOf("One.", "Two.")},
		"byline_setup_save": {"profile": "p", "exemplars": "e", "real_voice": corpusOf("One.", "Two.")},
	} {
		_, isErr, text := callTool(t, s, tool, args)
		if !isErr || text != "Byline needs at least 3 of your messages of 40 words or more to measure your voice, separated by lines of ---. Add more and try again." {
			t.Errorf("%s: %q", tool, text)
		}
	}
	assertNoFile(t, paths.RealVoicePath()) // setup save wrote nothing
}

// TestCalibrateAndSetupSave_NewerFormatRefusesWithPlainSentence covers
// the lead ruling (2026-11-10): a my-rules.json saved by a newer version
// of Byline must show the same plain sentence state already uses
// elsewhere for this (friendlyStateError on state.ErrNewerFormat), never
// rules.ParseMyRules' raw "my-rules.json format N is newer..." text.
func TestCalibrateAndSetupSave_NewerFormatRefusesWithPlainSentence(t *testing.T) {
	setupHome(t)
	writeFile(t, paths.MyRulesPath(), `{"format": 2}`)
	want := friendlyStateError(state.ErrNewerFormat).Error()
	s := NewServer()
	for tool, args := range map[string]map[string]any{
		"byline_calibrate":  {"corpus": "short"},
		"byline_setup_save": {"profile": "p", "exemplars": "e", "real_voice": "short"},
	} {
		_, isErr, text := callTool(t, s, tool, args)
		if !isErr || text != want {
			t.Errorf("%s: got %q, want %q", tool, text, want)
		}
	}
	assertNoFile(t, paths.RealVoicePath()) // setup save wrote nothing
}

// Gate finding I3: byline_setup_save must check my-rules.json is readable
// before it writes anything. refuseIfNewerFormat only caught
// ErrNewerFormat; a plain unreadable file (hand-edited, truncated JSON)
// slipped through it and currentRules' silent core-only fallback, so the
// three voice files and the real-voice fixture got written, then
// UpdateMyRules refused -- leaving the person looking set up with no
// voice numbers or switch-offs actually saved.
func TestSetupSave_RefusesWhenPersonalRulesUnreadable(t *testing.T) {
	home := setupHome(t)
	writeFile(t, paths.MyRulesPath(), `{"format":1, "add_rules": [`)
	before := snapshot(t, home)
	_, isErr, text := callTool(t, NewServer(), "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e",
		"real_voice": corpusOf(
			"Thanks for the quick update on where things stand with the rollout this week. The pilot sites are still on track for next month, the training materials are nearly finished, and I expect to have the final budget numbers ready before Thursday's planning review so everyone can see the full picture at once.",
			"Sounds good, I'll move our sync to Thursday afternoon so it doesn't conflict with the budget review, and I'll send a short agenda ahead of time covering the open questions from last week along with the two items the vendor still owes us answers on before the renewal date.",
			"Done today with the updated deck and the summary notes from this week's reviews. I moved the remaining open items into next week's agenda, confirmed the room booking for Thursday, and let the vendor know we would follow up once finance finishes checking the latest numbers.",
		),
	})
	if !isErr || !strings.Contains(text, "can't read your personal rules") {
		t.Fatalf("%q", text)
	}
	want(t, snapshot(t, home), before) // profile, exemplars and real-voice all untouched
}

func TestSetupSave_WritesFilesAndSwitchesOffOwnWords(t *testing.T) {
	setupHome(t)
	r := firstCoreStringRule(t)
	s := NewServer()
	real := corpusOf(
		"Thanks all for the quick turnaround on this. I "+r.Strings[0]+" when I'm in a hurry, and today was one of those days: the pilot review ran long, the vendor call moved twice, and I still owe the team notes from Tuesday's planning session before anyone can sign off on the rollout.",
		"Sure, Friday works for me on the room booking and the updated numbers. I "+r.Strings[0]+" on this too, and I'll bring the latest pilot results and the open questions from last week's review so we can close out the budget discussion before the next planning cycle starts, and I'll loop in the vendor if anything still needs a follow-up.",
		"Done, see attached for the updated deck and the summary notes from this week's reviews. I moved the open items into next week's agenda so nothing gets lost, and I flagged the two questions the vendor still owes us answers on before we can close out the pilot phase of the rollout.",
	)
	out, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{"profile": "# Me\nShort and direct.\n", "exemplars": "## One\nThanks, done.\n", "real_voice": real, "accept_fewer_words": true})
	if isErr {
		t.Fatal(out)
	}
	want(t, readFile(t, paths.ProfilePath()), "# Me\nShort and direct.\n")
	want(t, readFile(t, paths.ExemplarsPath()), "## One\nThanks, done.\n")
	want(t, readFile(t, paths.RealVoicePath()), real)
	doc := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))
	off := doc["switch_off"].(map[string]any)[r.ID].([]any)[0].(map[string]any)
	want(t, off["string"], r.Strings[0])
	if !strings.HasPrefix(off["reason"].(string), "You write this yourself") {
		t.Fatal(off)
	}
	want(t, doc["voice_target"], jsonRoundTrip(t, voice.Calibrate(real)))
	want(t, len(toSlice(out["backups"])), 3) // profile.md, exemplars.md and my-rules.json existed; the real-voice file didn't
	lintOut, _, _ := callTool(t, s, "byline_lint", map[string]any{"text": real})
	assertNoViolationFor(t, lintOut, r.ID)
	st, _, _ := callTool(t, s, "byline_status", map[string]any{})
	want(t, st["setup_done"], true)
	if strings.Contains(st["brief_stamp"].(string), "personal rules saved never") {
		t.Fatal("brief not regenerated")
	}
}

// Gate finding I4: the save result must say what it saved and switched
// off, so the model can report it (SKILL.md step 7) without carrying a
// possibly-stale calibrate preview forward.
func TestSetupSave_ResultReportsSavedPathsSwitchedOffAndBriefStamp(t *testing.T) {
	setupHome(t)
	r := firstCoreStringRule(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_setup_save", map[string]any{"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": corpusOf(
		"Thanks all for the quick turnaround on this. I "+r.Strings[0]+" when I'm in a hurry, and today was one of those days: the pilot review ran long, the vendor call moved twice, and I still owe the team notes from Tuesday's planning session before anyone can sign off on the rollout.",
		"Sure, Friday works for me on the room booking and the updated numbers. I "+r.Strings[0]+" on this too, and I'll bring the latest pilot results and the open questions from last week's review so we can close out the budget discussion before the next planning cycle starts, and I'll loop in the vendor if anything still needs a follow-up.",
		"Done, see attached for the updated deck and the summary notes from this week's reviews. I moved the open items into next week's agenda so nothing gets lost, and I flagged the two questions the vendor still owes us answers on before we can close out the pilot phase of the rollout.",
	)})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["saved"], []any{paths.ProfilePath(), paths.ExemplarsPath(), paths.RealVoicePath(), paths.MyRulesPath()})
	want(t, out["switched_off"], []any{map[string]any{"rule_id": r.ID, "string": r.Strings[0]}})
	if !strings.HasPrefix(out["brief_stamp"].(string), "<!-- byline "+version.Version()+" |") {
		t.Fatalf("brief_stamp missing or stale: %v", out["brief_stamp"])
	}
}

// Gate finding I4: switched_off lists only the switch-offs this save
// actually appended, not every core hit the corpus would still trip --
// a repeat save of the same corpus has nothing new to add.
func TestSetupSave_SwitchedOffOnlyListsNewlyAddedEntries(t *testing.T) {
	setupHome(t)
	r := firstCoreStringRule(t)
	s := NewServer()
	args := map[string]any{"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": corpusOf(
		"Thanks all for the quick turnaround on this. I "+r.Strings[0]+" when I'm in a hurry, and today was one of those days: the pilot review ran long, the vendor call moved twice, and I still owe the team notes from Tuesday's planning session before anyone can sign off on the rollout.",
		"Sure, Friday works for me on the room booking and the updated numbers. I "+r.Strings[0]+" on this too, and I'll bring the latest pilot results and the open questions from last week's review so we can close out the budget discussion before the next planning cycle starts, and I'll loop in the vendor if anything still needs a follow-up.",
		"Done, see attached for the updated deck and the summary notes from this week's reviews. I moved the open items into next week's agenda so nothing gets lost, and I flagged the two questions the vendor still owes us answers on before we can close out the pilot phase of the rollout.",
	)}
	out1, isErr, _ := callTool(t, s, "byline_setup_save", args)
	if isErr {
		t.Fatal(out1)
	}
	want(t, out1["switched_off"], []any{map[string]any{"rule_id": r.ID, "string": r.Strings[0]}})
	out2, isErr, _ := callTool(t, s, "byline_setup_save", args) // same corpus again: nothing new to switch off
	if isErr {
		t.Fatal(out2)
	}
	want(t, out2["switched_off"], []any{})
}

func TestSetupSave_KeepsExistingPersonalRulesAndUnknownKeys(t *testing.T) {
	setupHome(t)
	writeFile(t, paths.MyRulesPath(), `{"format":1,"add_rules":[`+ruleJSON("U1", false)+`],"later_key":{"a":1}}`)
	callTool(t, NewServer(), "byline_setup_save", map[string]any{"profile": "p", "exemplars": "e", "real_voice": corpusOf("Plain words only.", "Thanks.", "Done today.")})
	doc := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))
	findRule(t, doc["add_rules"], "U1")
	want(t, doc["later_key"], map[string]any{"a": json.Number("1")})
}

func TestSetupSave_ReportsPersonalRuleHitsWithoutChangingThem(t *testing.T) {
	setupHome(t)
	s := NewServer()
	callTool(t, s, "byline_flag", map[string]any{"phrase": "deep dive", "bad": "A deep dive.", "good": "A look.", "family": 3})
	out, _, _ := callTool(t, s, "byline_setup_save", map[string]any{"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": corpusOf(
		"Line one covers the quick status update for the week.\nWe did a deep dive into the vendor's pricing model this week, walking through every line item in the proposal with finance so we understood exactly what was changing before the renewal date, and we flagged two questions that still need answers before anyone signs off on the new terms.",
		"Thanks for the quick turnaround on the budget numbers this week. I folded the updated figures into the planning deck and sent it to the wider group so everyone has the same view heading into Thursday's review, and I'll flag anything that shifts again before the meeting so nobody is caught off guard.",
		"Done with the review notes from this morning's planning session. I moved the open action items into next week's agenda, confirmed the room booking for Thursday, and let the vendor know we'd follow up once finance finishes checking the updated numbers against what was in the original proposal.",
	)})
	want(t, out["personal_rule_hits"], []any{map[string]any{"rule_id": "U1", "line": json.Number("2")}})
	findRule(t, decodeUseNumber(t, readFile(t, paths.MyRulesPath()))["add_rules"], "U1") // unchanged, still there
}

func TestSetupSave_RejectsBlank(t *testing.T) {
	setupHome(t)
	_, isErr, text := callTool(t, NewServer(), "byline_setup_save", map[string]any{"profile": "  ", "exemplars": "e", "real_voice": "r"})
	if !isErr || text != `"profile" is empty.` {
		t.Fatalf("%q", text)
	}
}

// TestSetupSave_SavesSignatureLines covers the lead ruling (2026-11-10):
// byline_setup_save takes an optional signature_lines argument, the
// person's own sign-off block, saved into my-rules.json signature_lines.
func TestSetupSave_SavesSignatureLines(t *testing.T) {
	setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true,
		"real_voice": corpusOf(
			"Thanks for the quick update on where things stand with the rollout this week. The pilot sites are still on track for next month, the training materials are nearly finished, and I expect to have the final budget numbers ready before Thursday's planning review so everyone can see the full picture at once.",
			"Sounds good, I'll move our sync to Thursday afternoon so it doesn't conflict with the budget review, and I'll send a short agenda ahead of time covering the open questions from last week along with the two items the vendor still owes us answers on before the renewal date.",
			"Done today with the updated deck and the summary notes from this week's reviews. I moved the remaining open items into next week's agenda, confirmed the room booking for Thursday, and let the vendor know we would follow up once finance finishes checking the latest numbers.",
		),
		"signature_lines": []any{"Thanks,", "Sam"},
	})
	if isErr {
		t.Fatal(out)
	}
	doc := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))
	want(t, doc["signature_lines"], []any{"Thanks,", "Sam"})
}

func TestSetupSave_RejectsBlankSignatureLine(t *testing.T) {
	setupHome(t)
	_, isErr, text := callTool(t, NewServer(), "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e",
		"real_voice":      corpusOf("Thanks.", "Sounds good.", "Done today."),
		"signature_lines": []any{"Thanks,", "  "},
	})
	if !isErr || text != `"signature_lines" entries must not be blank.` {
		t.Fatalf("%q", text)
	}
	assertNoFile(t, paths.RealVoicePath()) // validated before any write
}

func TestSetupSave_OmittedSignatureLinesLeavesExistingAlone(t *testing.T) {
	setupHome(t)
	writeFile(t, paths.MyRulesPath(), `{"format":1,"signature_lines":["Thanks,","Sam"]}`)
	callTool(t, NewServer(), "byline_setup_save", map[string]any{"profile": "p", "exemplars": "e", "real_voice": corpusOf("Plain words only.", "Thanks.", "Done today.")})
	doc := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))
	want(t, doc["signature_lines"], []any{"Thanks,", "Sam"})
}

// TestSetupSave_RefusesBelowMinimumWords: a real-voice sample under
// minSetupWords is refused, in one plain sentence, and nothing is written.
func TestSetupSave_RefusesBelowMinimumWords(t *testing.T) {
	home := setupHome(t)
	before := snapshot(t, home)
	_, isErr, text := callTool(t, NewServer(), "byline_setup_save", map[string]any{"profile": "p", "exemplars": "e", "real_voice": underMinCorpus})
	if !isErr || !strings.Contains(text, fmt.Sprintf("fewer than the %d", minSetupWords)) {
		t.Fatalf("got %q", text)
	}
	want(t, snapshot(t, home), before)
}

// TestSetupSave_SavesWithAcceptFewerWords: the same under-minimum sample
// saves once accept_fewer_words is true.
func TestSetupSave_SavesWithAcceptFewerWords(t *testing.T) {
	setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "real_voice": underMinCorpus, "accept_fewer_words": true,
	})
	if isErr {
		t.Fatal(out)
	}
	want(t, readFile(t, paths.RealVoicePath()), underMinCorpus)
}

// TestSetupSave_SavesAtOrAboveMinimumWords: a sample at or above
// minSetupWords saves with no accept_fewer_words needed.
func TestSetupSave_SavesAtOrAboveMinimumWords(t *testing.T) {
	setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_setup_save", map[string]any{"profile": "p", "exemplars": "e", "real_voice": atOrAboveMinCorpus})
	if isErr {
		t.Fatal(out)
	}
	words, _ := out["words"].(json.Number).Int64()
	if words < minSetupWords {
		t.Fatalf("got %d words, want at least %d", words, minSetupWords)
	}
	want(t, readFile(t, paths.RealVoicePath()), atOrAboveMinCorpus)
}

// TestCalibrate_NotesUnderMinimumWithoutRefusing: byline_calibrate never
// refuses for too few words; it adds a note only when the sample is under
// minSetupWords.
func TestCalibrate_NotesUnderMinimumWithoutRefusing(t *testing.T) {
	setupHome(t)
	s := NewServer()

	under, isErr, _ := callTool(t, s, "byline_calibrate", map[string]any{"corpus": underMinCorpus})
	if isErr {
		t.Fatal(under)
	}
	note, _ := under["note"].(string)
	if !strings.Contains(note, fmt.Sprintf("fewer than the %d", minSetupWords)) {
		t.Fatalf("want an under-minimum note, got %v", under)
	}

	atOrAbove, isErr, _ := callTool(t, s, "byline_calibrate", map[string]any{"corpus": atOrAboveMinCorpus})
	if isErr {
		t.Fatal(atOrAbove)
	}
	if _, ok := atOrAbove["note"]; ok {
		t.Fatalf("want no note at or above the minimum, got %v", atOrAbove)
	}
}

// TestCalibrate_LeavesOutAMarkdownMessage: a message with markdown
// structure (here, a bulleted list) is left out of the corpus entirely --
// it's not in "words", and it's reported through left_out/left_out_words.
func TestCalibrate_LeavesOutAMarkdownMessage(t *testing.T) {
	setupHome(t)
	md := "- Shipped the thing\n- Fixed a bug\n- Closed the ticket and let finance know the numbers were correct before the renewal date arrived next month for everyone involved in the review."
	plain := filler(50)
	corpus := corpusOf(plain, plain, plain, md)
	out, isErr, _ := callTool(t, NewServer(), "byline_calibrate", map[string]any{"corpus": corpus})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["left_out"], json.Number("1"))
	want(t, out["left_out_words"], json.Number(fmt.Sprint(len(strings.Fields(md)))))
	want(t, out["words"], json.Number(fmt.Sprint(3*len(strings.Fields(plain)))))
}

// TestCalibrate_HashHeadingNeedsASpace: "# Status" is a heading and is left
// out, but a Slack "#channel" or "#1234" at the start of a line is kept.
func TestCalibrate_HashHeadingNeedsASpace(t *testing.T) {
	setupHome(t)
	heading := "# Status\n" + filler(45)
	channel := "#general is down again, " + filler(45)
	plain := filler(50)
	out, isErr, _ := callTool(t, NewServer(), "byline_calibrate", map[string]any{"corpus": corpusOf(plain, plain, channel, heading)})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["left_out"], json.Number("1"))
	want(t, out["left_out_words"], json.Number(fmt.Sprint(len(strings.Fields(heading)))))
}

// TestCalibrate_KeepsAMessageWithTwoDistinctCoreHits: a message that trips 2
// distinct core phrase rules is the writer's own evidence for both, so it is
// kept and both phrases are switched off. It used to be left out as
// drafted, and both phrases then stayed banned for a writer who wrote them.
func TestCalibrate_KeepsAMessageWithTwoDistinctCoreHits(t *testing.T) {
	setupHome(t)
	rA, rB := firstTwoCoreStringRules(t)
	both := filler(30) + " " + rA.Strings[0] + " and " + rB.Strings[0] + " " + filler(10)
	plain := filler(50)
	corpus := corpusOf(plain, plain, plain, both)
	out, isErr, _ := callTool(t, NewServer(), "byline_calibrate", map[string]any{"corpus": corpus})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["left_out"], json.Number("0"))
	want(t, out["words"], json.Number(fmt.Sprint(3*len(strings.Fields(plain))+len(strings.Fields(both)))))
	assertContainsSwitchOff(t, out["would_switch_off"], rA.ID, rA.Strings[0])
	assertContainsSwitchOff(t, out["would_switch_off"], rB.ID, rB.Strings[0])
}

// Two phrases a probe showed still banned for a writer who wrote them:
// K1 and K6 sat in one message (which setup left out as drafted). Each is
// switched off for a writer who uses it, and stays
// banned, in the brief and in lint, for a writer who doesn't.
func TestSetupSave_SwitchesOffAWritersOwnPhrases(t *testing.T) {
	phrases := []struct{ id, str string }{{"K1", "honestly,"}, {"K6", "exactly the kind of"}}
	draft := "Honestly, that is exactly the kind of plan we need. We now count stock weekly instead of guessing.\n"

	setupHome(t)
	s := NewServer()
	own := corpusOf(
		filler(40)+" Honestly, the new rota is better, and it is exactly the kind of change the depot needed.",
		filler(40)+" We now count stock each week instead of guessing at the totals.",
		filler(50))
	out, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": own,
	})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["left_out"], json.Number("0"))
	brief := strings.Join(bannedLines(readFile(t, paths.BriefPath())), "\n")
	lintOut, _, _ := callTool(t, s, "byline_lint", map[string]any{"text": draft})
	for _, p := range phrases {
		assertContainsSwitchOff(t, out["switched_off"], p.id, p.str)
		if strings.Contains(brief, `"`+p.str+`"`) {
			t.Fatalf("%q is still under Banned in the brief", p.str)
		}
		assertNoViolationFor(t, lintOut, p.id)
	}

	setupHome(t)
	s = NewServer()
	out, isErr, _ = callTool(t, s, "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true,
		"real_voice": corpusOf(filler(45), filler(45), filler(50)),
	})
	if isErr {
		t.Fatal(out)
	}
	brief = strings.Join(bannedLines(readFile(t, paths.BriefPath())), "\n")
	lintOut, _, _ = callTool(t, s, "byline_lint", map[string]any{"text": draft})
	violations, _ := lintOut["violations"].([]any)
	for _, p := range phrases {
		assertNoSwitchOff(t, out["switched_off"], p.id, p.str)
		if !strings.Contains(brief, `"`+p.str+`"`) {
			t.Fatalf("%q should still be under Banned for a writer who doesn't use it", p.str)
		}
		found := false
		for _, v := range violations {
			if m, _ := v.(map[string]any); m["rule_id"] == p.id {
				found = true
			}
		}
		if !found {
			t.Fatalf("lint no longer flags %q for a writer who doesn't use it: %v", p.str, lintOut)
		}
	}
}

// TestCalibrate_MessageWithOneCoreHitIsKept: a message that trips only 1
// core phrase rule is kept, so its words still count.
func TestCalibrate_MessageWithOneCoreHitIsKept(t *testing.T) {
	setupHome(t)
	r := firstCoreStringRule(t)
	msg := filler(45) + " " + r.Strings[0]
	plain := filler(50)
	corpus := corpusOf(msg, plain, plain)
	out, isErr, _ := callTool(t, NewServer(), "byline_calibrate", map[string]any{"corpus": corpus})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["left_out"], json.Number("0"))
	want(t, out["words"], json.Number(fmt.Sprint(len(strings.Fields(msg))+2*len(strings.Fields(plain)))))
}

// TestCalibrate_SwitchesOffAPhraseUsedOnceInAKeptMessage: Decision 8 of the
// 1.4.0 plan (the standing rule: never ban a word the person writes). Setup used to
// wait for 2 kept messages using a phrase, which only guarded against an
// assistant's phrasing, and setup already leaves out messages with markdown
// structure. One use in a kept message now switches the phrase off, in the
// preview and in the save, and a message left out as drafted still doesn't.
func TestCalibrate_SwitchesOffAPhraseUsedOnceInAKeptMessage(t *testing.T) {
	setupHome(t)
	r := firstCoreStringRule(t)
	s := NewServer()
	msg1 := filler(45) + " " + r.Strings[0]
	msg2 := filler(50)
	msg3 := filler(50)

	once, isErr, _ := callTool(t, s, "byline_calibrate", map[string]any{"corpus": corpusOf(msg1, msg2, msg3)})
	if isErr {
		t.Fatal(once)
	}
	assertContainsSwitchOff(t, once["would_switch_off"], r.ID, r.Strings[0])

	// A message that reads as drafted (markdown bold) is left out, so its
	// phrase is still not switched off.
	drafted := "**Summary** " + filler(45) + " " + r.Strings[0]
	left, isErr, _ := callTool(t, s, "byline_calibrate", map[string]any{"corpus": corpusOf(drafted, msg2, msg3, msg2)})
	if isErr {
		t.Fatal(left)
	}
	want(t, left["left_out"], json.Number("1"))
	assertNoSwitchOff(t, left["would_switch_off"], r.ID, r.Strings[0])

	// The save runs after the drafted check: it switches the phrase off, and
	// the check above would then pass for the wrong reason.
	saved, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": corpusOf(msg1, msg2, msg3),
	})
	if isErr {
		t.Fatal(saved)
	}
	assertContainsSwitchOff(t, saved["switched_off"], r.ID, r.Strings[0])
	lintOut, _, _ := callTool(t, s, "byline_lint", map[string]any{"text": msg1})
	assertNoViolationFor(t, lintOut, r.ID)
}

// TestSetupSave_FloorCountsKeptWordsOnly: minSetupWords is checked against
// the kept words, not the raw corpus's word count. A corpus that only
// reaches minSetupWords because of a message that gets left out must
// still be refused.
func TestSetupSave_FloorCountsKeptWordsOnly(t *testing.T) {
	home := setupHome(t)
	plain := filler(50) // 3 of these qualify for the 3-of-40 rule, 150 words kept
	drafted := "- " + filler(5000)
	corpus := corpusOf(plain, plain, plain, drafted)
	if len(strings.Fields(messagesOnly(corpus))) < minSetupWords {
		t.Fatal("test corpus must reach minSetupWords before filtering, to prove the floor isn't checked against it")
	}
	before := snapshot(t, home)
	_, isErr, text := callTool(t, NewServer(), "byline_setup_save", map[string]any{"profile": "p", "exemplars": "e", "real_voice": corpus})
	if !isErr || !strings.Contains(text, fmt.Sprintf("found only %d words", 3*len(strings.Fields(plain)))) {
		t.Fatalf("got %q", text)
	}
	want(t, snapshot(t, home), before)
}

// TestSetupSave_ReportsLeftOutMessages: both byline_calibrate and
// byline_setup_save report left_out and left_out_words, with the same
// numbers for the same corpus, and the saved real-voice file holds only
// the kept messages, joined by "\n---\n".
func TestSetupSave_ReportsLeftOutMessages(t *testing.T) {
	setupHome(t)
	s := NewServer()
	md := "- Shipped the thing\n- Fixed a bug this week."
	plain := filler(50)
	corpus := corpusOf(plain, plain, plain, md)

	calibrated, isErr, _ := callTool(t, s, "byline_calibrate", map[string]any{"corpus": corpus})
	if isErr {
		t.Fatal(calibrated)
	}
	want(t, calibrated["left_out"], json.Number("1"))
	want(t, calibrated["left_out_words"], json.Number(fmt.Sprint(len(strings.Fields(md)))))

	saved, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": corpus})
	if isErr {
		t.Fatal(saved)
	}
	want(t, saved["left_out"], calibrated["left_out"])
	want(t, saved["left_out_words"], calibrated["left_out_words"])
	want(t, readFile(t, paths.RealVoicePath()), corpusOf(plain, plain, plain))
}

// bw36Strings returns W36's active strings, so a test can say "every one".
func bw36Strings(t *testing.T) []string {
	t.Helper()
	set, _, err := currentRules()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range set.Active() {
		if r.ID == "W36" {
			return r.Strings
		}
	}
	t.Fatal("no active W36")
	return nil
}

// W36 (American spelling is the default) is
// pooled across its whole strings list, not one
// literal string at a time (bw36PooledSwitchOff), so a writer who
// spells British shows it even by using two *different* British
// spellings across two kept messages, never having repeated the exact
// same one. The whole rule goes off, so lint flags no British form and
// the brief bans none.
func TestSetupSave_BW36SwitchesOffForABritishSpellingWriter(t *testing.T) {
	setupHome(t)
	s := NewServer()
	all := bw36Strings(t)
	real := corpusOf(
		filler(45)+" colour",
		filler(45)+" centre",
		filler(50),
	)
	out, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": real,
	})
	if isErr {
		t.Fatal(out)
	}
	// every W36 string, the ones the messages never used included
	for _, str := range all {
		assertContainsSwitchOff(t, out["switched_off"], "W36", str)
	}
	doc := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))
	off, _ := doc["switch_off"].(map[string]any)["W36"].([]any)
	if len(off) != len(all) {
		t.Fatalf("want all %d W36 strings switched off, got %v", len(all), off)
	}
	// the reason covers the rule, not each string: most were never in the messages
	for _, item := range off {
		reason, _ := item.(map[string]any)["reason"].(string)
		if !strings.HasPrefix(reason, "You spell British yourself") || strings.Contains(reason, "found in your own messages") {
			t.Fatalf("want a W36 reason that doesn't say each string was found, got %q", reason)
		}
	}

	lintOut, _, _ := callTool(t, s, "byline_lint", map[string]any{"text": "The programme, the licence and the colour of the centre building."})
	assertNoViolationFor(t, lintOut, "W36")

	brief := readFile(t, paths.BriefPath())
	for _, str := range all {
		if strings.Contains(brief, `"`+str+`"`) {
			t.Fatalf("want no British form banned in the brief, but it still lists %q", str)
		}
	}
	if strings.Contains(strings.ToLower(brief), "british spelling") {
		t.Fatal("want the brief to stop banning British spelling as a whole")
	}
}

// American spelling is the default for everyone else: a writer whose
// kept messages never use a British spelling leaves W36 switched on.
func TestSetupSave_BW36StaysOnForAnAmericanSpellingWriter(t *testing.T) {
	setupHome(t)
	s := NewServer()
	real := corpusOf(
		filler(45)+" color",
		filler(45)+" center",
		filler(50),
	)
	out, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": real,
	})
	if isErr {
		t.Fatal(out)
	}
	assertNoSwitchOff(t, out["switched_off"], "W36", "colour")
	assertNoSwitchOff(t, out["switched_off"], "W36", "centre")
	doc := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))
	if _, ok := doc["switch_off"].(map[string]any)["W36"]; ok {
		t.Fatalf("want W36 left alone for an American-spelling writer: %v", doc["switch_off"])
	}

	brief := readFile(t, paths.BriefPath())
	for _, str := range bw36Strings(t) {
		if !strings.Contains(brief, `"`+str+`"`) {
			t.Fatalf("want the brief to still ban %q for an American-spelling writer", str)
		}
	}

	lintOut, _, _ := callTool(t, s, "byline_lint", map[string]any{"text": "The colour of the centre building."})
	found := false
	for _, item := range lintOut["violations"].([]any) {
		if item.(map[string]any)["rule_id"] == "W36" {
			found = true
		}
	}
	if !found {
		t.Fatal("want W36 to still flag British spelling for an American-spelling writer")
	}
}

// A single, once-off British spelling (one word, in only one kept
// message) is the same bar every other core rule already applies: not
// enough evidence on its own to switch W36 off.
func TestCalibrate_BW36NotSwitchedOffByASingleHit(t *testing.T) {
	setupHome(t)
	msg1 := filler(45) + " colour"
	msg2 := filler(50)
	msg3 := filler(50)
	out, isErr, _ := callTool(t, NewServer(), "byline_calibrate", map[string]any{"corpus": corpusOf(msg1, msg2, msg3)})
	if isErr {
		t.Fatal(out)
	}
	assertNoSwitchOff(t, out["would_switch_off"], "W36", "colour")
}

// bannedLines returns the brief's "Banned:" lines, the ones that list strings
// the writer must not use.
func bannedLines(brief string) []string {
	var out []string
	for _, l := range strings.Split(brief, "\n") {
		if strings.HasPrefix(l, "Banned:") {
			out = append(out, l)
		}
	}
	return out
}

// briefLineStarting returns the brief line that starts with prefix, or "".
func briefLineStarting(brief, prefix string) string {
	for _, l := range strings.Split(brief, "\n") {
		if strings.HasPrefix(l, prefix) {
			return l
		}
	}
	return ""
}

// research/voice-causes.md theme 3c: a writer whose own messages spell British
// gets a brief line that tells the model to spell the British way (an
// ordinary word in a source's American spelling is changed, a name or a quote
// never), no British form is listed under "Banned:", and a later setup on
// samples with no British spelling takes the line out again.
func TestSetupSave_BritishSpellingWriterGetsTheSpellingLine(t *testing.T) {
	setupHome(t)
	s := NewServer()
	all := bw36Strings(t)
	save := func(real string) {
		out, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{
			"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": real,
		})
		if isErr {
			t.Fatal(out)
		}
	}

	save(corpusOf(filler(45)+" colour", filler(45)+" centre", filler(50)))
	vt := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))["voice_target"].(map[string]any)
	if line, _ := vt["spelling"].(string); !strings.Contains(line, "Spell the British way") {
		t.Fatalf("my-rules voice_target has no spelling line: %v", vt)
	}
	brief := readFile(t, paths.BriefPath())
	line := briefLineStarting(brief, "**Spelling:**")
	for _, w := range []string{"Spell the British way", `"harbor" becomes "harbour"`, "(organise, favour, neighbour)", "never a name or a quote"} {
		if !strings.Contains(line, w) {
			t.Fatalf("the brief's spelling line lacks %q: %q", w, line)
		}
	}
	for _, b := range bannedLines(brief) {
		for _, str := range all {
			if strings.Contains(b, `"`+str+`"`) {
				t.Fatalf("a British form is still under Banned: %q in %q", str, b)
			}
		}
	}

	save(corpusOf(filler(45)+" color", filler(45)+" center", filler(50)))
	vt = decodeUseNumber(t, readFile(t, paths.MyRulesPath()))["voice_target"].(map[string]any)
	if _, ok := vt["spelling"]; ok {
		t.Fatalf("a later setup with no British spelling kept the earlier spelling line: %v", vt)
	}
	if strings.Contains(readFile(t, paths.BriefPath()), "**Spelling:**") {
		t.Fatal("the regenerated brief still has the spelling line")
	}
}

// A writer who spells British runs setup a second time (the first save's rules
// are in place, so W36 has no active strings left): the spelling line and the
// whole-rule switch-off both survive, and nothing is switched off twice.
func TestSetupSave_BritishSpellingWriterKeepsTheSpellingLineOnASecondSetup(t *testing.T) {
	setupHome(t)
	s := NewServer()
	all := bw36Strings(t)
	save := func(real string) map[string]any {
		out, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{
			"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": real,
		})
		if isErr {
			t.Fatal(out)
		}
		return out
	}
	check := func(when string) {
		t.Helper()
		doc := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))
		if line, _ := doc["voice_target"].(map[string]any)["spelling"].(string); !strings.Contains(line, "Spell the British way") {
			t.Fatalf("%s: my-rules voice_target lost the spelling line: %v", when, doc["voice_target"])
		}
		if off, _ := doc["switch_off"].(map[string]any)["W36"].([]any); len(off) != len(all) {
			t.Fatalf("%s: want all %d W36 strings switched off once each, got %d", when, len(all), len(off))
		}
		if !strings.Contains(briefLineStarting(readFile(t, paths.BriefPath()), "**Spelling:**"), "Spell the British way") {
			t.Fatalf("%s: the brief lost the spelling line", when)
		}
	}

	save(corpusOf(filler(45)+" colour", filler(45)+" centre", filler(50)))
	check("first setup")
	second := corpusOf(filler(45)+" we organise the team", filler(45)+" their behaviour is fine", filler(50))
	preview, isErr, _ := callTool(t, s, "byline_calibrate", map[string]any{"corpus": second})
	if isErr {
		t.Fatal(preview)
	}
	if line, _ := preview["voice_target"].(map[string]any)["spelling"].(string); !strings.Contains(line, "Spell the British way") {
		t.Fatalf("the second preview has no spelling line: %v", preview["voice_target"])
	}
	out := save(second)
	check("second setup")
	// what the first setup switched off is neither offered again nor appended again
	for _, str := range all {
		assertNoSwitchOff(t, preview["would_switch_off"], "W36", str)
		assertNoSwitchOff(t, out["switched_off"], "W36", str)
	}
}

// The other way: a writer who spelled British at the first setup and writes
// American in the second sample loses the spelling line. So does one whose
// second sample holds British spelling only in a name and a quotation, which
// aren't the writer's own.
func TestSetupSave_SpellingLineDropsWhenTheSecondSetupSamplesAreAmerican(t *testing.T) {
	for name, second := range map[string]string{
		"american":         corpusOf(filler(45)+" color", filler(45)+" center", filler(50)),
		"names and quotes": corpusOf(filler(45)+" Harlow Centre", filler(45)+" she wrote 'the colour proofs are ready'", filler(50)),
	} {
		t.Run(name, func(t *testing.T) {
			setupHome(t)
			s := NewServer()
			for _, real := range []string{corpusOf(filler(45)+" colour", filler(45)+" centre", filler(50)), second} {
				out, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{
					"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": real,
				})
				if isErr {
					t.Fatal(out)
				}
			}
			vt := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))["voice_target"].(map[string]any)
			if _, ok := vt["spelling"]; ok {
				t.Fatalf("the spelling line stayed for a writer whose second sample is American: %v", vt)
			}
			if strings.Contains(readFile(t, paths.BriefPath()), "**Spelling:**") {
				t.Fatal("the regenerated brief still has the spelling line")
			}
		})
	}
}

// The spelling line also tells the model to write a range as "67 to 79", not
// "67 through 79": the release test counts "N through N" ranges in a British
// writer's drafts, and nothing else told the model to avoid them. An
// American-spelling writer's brief has no spelling line, so none of this.
func TestSetupSave_BritishSpellingLineSaysToWriteRangesWithTo(t *testing.T) {
	setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true,
		"real_voice": corpusOf(filler(45)+" colour", filler(45)+" centre", filler(50)),
	})
	if isErr {
		t.Fatal(out)
	}
	line := briefLineStarting(readFile(t, paths.BriefPath()), "**Spelling:**")
	for _, w := range []string{`"67 to 79"`, `not "67 through 79"`} {
		if !strings.Contains(line, w) {
			t.Fatalf("the brief's spelling line lacks %q: %q", w, line)
		}
	}
}

// assertAmericanDefaultKept fails unless the setup save for corpus left W36
// switched on and wrote no spelling line, so the brief still bans the British
// forms.
func assertAmericanDefaultKept(t *testing.T, corpus string) {
	t.Helper()
	setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": corpus,
	})
	if isErr {
		t.Fatal(out)
	}
	assertNoSwitchOff(t, out["switched_off"], "W36", "colour")
	assertNoSwitchOff(t, out["switched_off"], "W36", "centre")
	vt := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))["voice_target"].(map[string]any)
	if _, ok := vt["spelling"]; ok {
		t.Fatalf("an American-spelling writer got the spelling line: %v", vt)
	}
	brief := readFile(t, paths.BriefPath())
	if strings.Contains(brief, "**Spelling:**") {
		t.Fatal("the brief has a spelling line for an American-spelling writer")
	}
	if got := strings.Join(bannedLines(brief), "\n"); !strings.Contains(got, `"colour"`) {
		t.Fatal("the brief should still ban British forms for an American-spelling writer")
	}
}

// Review of Task 5, must-fix 2: a name that ends in "Centre", used in two
// kept messages, is not the writer spelling British, so W36 stays on and no
// spelling line is written. A name starts with a capital letter. A single
// lower-case "colour" in another message is still just one message.
func TestSetupSave_BW36IgnoresANameWithBritishSpelling(t *testing.T) {
	assertAmericanDefaultKept(t, corpusOf(filler(45)+" Harlow Centre", filler(45)+" Orchard Centre", filler(50)))
	assertAmericanDefaultKept(t, corpusOf(filler(45)+" Harlow Centre", filler(45)+" colour", filler(50)))
}

// A quoted reply line (">" at the start) holds the other person's spelling.
func TestSetupSave_BW36IgnoresAQuotedReplyLine(t *testing.T) {
	assertAmericanDefaultKept(t, corpusOf(
		filler(45)+"\n> the colour proofs are ready",
		filler(45)+"\n> the organisation chart is attached",
		filler(50)))
}

// A single-quoted quotation holds someone else's words too (lint skips only
// double-quoted spans), but an apostrophe in a contraction isn't a quote mark
// and the writer's own lower-case British spelling next to one still counts.
func TestSetupSave_BW36IgnoresASingleQuotedQuotation(t *testing.T) {
	assertAmericanDefaultKept(t, corpusOf(
		filler(45)+" she wrote 'the colour proofs are ready'",
		filler(45)+" he wrote 'the organisation chart is attached'",
		filler(50)))
	assertAmericanDefaultKept(t, corpusOf(
		filler(45)+" she wrote \u2018the colour proofs are ready\u2019",
		filler(45)+" he wrote \u2018the organisation chart is attached\u2019",
		filler(50)))

	setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true,
		"real_voice": corpusOf(filler(45)+" it's the colour I'd pick", filler(45)+" don't change the centre", filler(50)),
	})
	if isErr {
		t.Fatal(out)
	}
	assertContainsSwitchOff(t, out["switched_off"], "W36", "colour")

	// A hit is skipped only when every match of the word on its line is inside
	// quotes: the writer's own "colour" beside the same word in a quotation
	// still counts.
	setupHome(t)
	out, isErr, _ = callTool(t, NewServer(), "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true,
		"real_voice": corpusOf(filler(45)+" the colour is right, she wrote 'the colour proofs are ready'",
			filler(45)+" the colour is fine, he wrote 'the colour chart is attached'", filler(50)),
	})
	if isErr {
		t.Fatal(out)
	}
	assertContainsSwitchOff(t, out["switched_off"], "W36", "colour")
}

// A single-quoted quotation that holds an apostrophe ('the organisation's
// plan') is still a quotation: the apostrophe is not its closing mark.
func TestSetupSave_BW36IgnoresASingleQuotedQuotationWithAnApostrophe(t *testing.T) {
	assertAmericanDefaultKept(t, corpusOf(
		filler(45)+" she wrote 'the colour of the team's plan is final'",
		filler(45)+" he wrote 'the organisation's centre is shut'",
		filler(50)))
}

// A quotation split across two lines is still a quotation, single- or
// double-quoted, whichever line the British word is on.
func TestSetupSave_BW36IgnoresAQuotationSplitAcrossTwoLines(t *testing.T) {
	assertAmericanDefaultKept(t, corpusOf(
		filler(45)+" she wrote 'the proofs are ready in\nthe colour we agreed'",
		filler(45)+" he wrote 'the centre is shut and\nthe proofs are ready'",
		filler(50)))
	assertAmericanDefaultKept(t, corpusOf(
		filler(45)+" she wrote \"the proofs are ready in\nthe colour we agreed\"",
		filler(45)+" he wrote \"the centre is shut and\nthe proofs are ready\"",
		filler(50)))
}

// Apostrophes outside a quotation ("we're", "the team's", "the teams'") are
// not quote marks: a British spelling beside them is the writer's own text.
func TestSetupSave_BW36CountsTheWritersOwnTextBesideApostrophes(t *testing.T) {
	setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true,
		"real_voice": corpusOf(filler(45)+" we're keeping the colour, it's the team's call",
			filler(45)+" the teams' centre is shut, and we're glad\nit's the team's choice", filler(50)),
	})
	if isErr {
		t.Fatal(out)
	}
	assertContainsSwitchOff(t, out["switched_off"], "W36", "colour")
	assertContainsSwitchOff(t, out["switched_off"], "W36", "centre")
}

// The quotation spans are found once for the whole corpus and each hit is
// looked up on its own line: an unquoted "colour" in an earlier message must
// not make a later, quoted "colour" count, and a hit on the corpus's last line
// still counts when it isn't quoted. Only the first and last messages count
// below, so setup needs the last one to reach two.
func TestSetupSave_BW36LooksUpEachHitOnItsOwnLineInALongCorpus(t *testing.T) {
	ownColour := filler(45) + "\nthe colour is right"
	quotedColour := filler(20) + "\nshe wrote 'the colour proofs are\nready for the sign-off'\n" + filler(20)
	quotedCentre := filler(20) + "\n" + filler(20) + "\nhe wrote 'the centre is shut'\n" + filler(20)
	ownCentre := filler(45) + "\nthe centre is shut"
	assertAmericanDefaultKept(t, corpusOf(ownColour, quotedColour, quotedCentre))

	setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true,
		"real_voice": corpusOf(ownColour, quotedColour, quotedCentre, ownCentre),
	})
	if isErr {
		t.Fatal(out)
	}
	assertContainsSwitchOff(t, out["switched_off"], "W36", "colour")
}

// American spelling stays the default: a writer with no British spelling (or
// only one message with it) gets no spelling line, and the brief still bans
// the British forms.
func TestSetupSave_AmericanSpellingWriterGetsNoSpellingLine(t *testing.T) {
	setupHome(t)
	s := NewServer()
	for _, real := range []string{
		corpusOf(filler(45)+" color", filler(45)+" center", filler(50)),
		corpusOf(filler(45)+" colour", filler(50), filler(50)),
	} {
		out, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{
			"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": real,
		})
		if isErr {
			t.Fatal(out)
		}
		vt := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))["voice_target"].(map[string]any)
		if _, ok := vt["spelling"]; ok {
			t.Fatalf("want no spelling line for an American-spelling writer: %v", vt)
		}
		brief := readFile(t, paths.BriefPath())
		if strings.Contains(brief, "**Spelling:**") {
			t.Fatal("the brief has a spelling line for an American-spelling writer")
		}
		if got := strings.Join(bannedLines(brief), "\n"); !strings.Contains(got, `"colour"`) {
			t.Fatal("the brief should still ban British forms for an American-spelling writer")
		}
	}
}

// briefLineAfter returns the brief line right after the one starting with
// prefix, or "" when there's no such line.
func briefLineAfter(brief, prefix string) string {
	lines := strings.Split(brief, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, prefix) && i+1 < len(lines) {
			return lines[i+1]
		}
	}
	return ""
}

// research/voice-causes.md theme 3b: a writer whose own messages hold no colon
// and no bracket gets a brief line that says so, right after the generic
// punctuation line, and a later setup on messages that do use one takes the
// line out again instead of keeping the earlier one.
func TestSetupSave_NoColonsOrBracketsWriterGetsTheBriefLine(t *testing.T) {
	setupHome(t)
	s := NewServer()
	save := func(real string) map[string]any {
		out, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{
			"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": real,
		})
		if isErr {
			t.Fatal(out)
		}
		return out
	}

	// Over setup's 1,000-word floor: under it the evidence is too thin (below).
	save(corpusOf(filler(400), filler(400), filler(400)))
	vt := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))["voice_target"].(map[string]any)
	line, _ := vt["colons_and_brackets"].(string)
	if !strings.Contains(line, "No colons and no brackets in a reply body") {
		t.Fatalf("my-rules voice_target has no colons-and-brackets line: %v", vt)
	}
	after := briefLineAfter(readFile(t, paths.BriefPath()), "**Punctuation:**")
	if !strings.HasPrefix(after, "**Colons and brackets:** No colons and no brackets in a reply body") ||
		!strings.Contains(after, "Give a caveat as a clause") {
		t.Fatalf("the brief line after Punctuation is %q", after)
	}

	save(corpusOf(filler(400)+" one correction on October: done", filler(400), filler(400)))
	vt = decodeUseNumber(t, readFile(t, paths.MyRulesPath()))["voice_target"].(map[string]any)
	if _, ok := vt["colons_and_brackets"]; ok {
		t.Fatalf("a later setup on samples with a colon kept the earlier line: %v", vt)
	}
	if brief := readFile(t, paths.BriefPath()); strings.Contains(brief, "Colons and brackets") {
		t.Fatal("the regenerated brief still has the colons-and-brackets line")
	}
}

// Review of Task 6: with setup's 1,000-word floor waived (accept_fewer_words),
// 3 short messages with no colon say little about the writer, so the brief
// gets no no-colons line from them, in the preview or in the save.
func TestSetupSave_NoColonsLineIsLeftOutUnderTheWordFloor(t *testing.T) {
	setupHome(t)
	s := NewServer()
	short := corpusOf(filler(45), filler(45), filler(50))

	preview, isErr, _ := callTool(t, s, "byline_calibrate", map[string]any{"corpus": short})
	if isErr {
		t.Fatal(preview)
	}
	if vt, _ := preview["voice_target"].(map[string]any); vt["colons_and_brackets"] != nil {
		t.Fatalf("the preview adds a no-colons line under the word floor: %v", vt)
	}

	out, isErr, _ := callTool(t, s, "byline_setup_save", map[string]any{
		"profile": "p", "exemplars": "e", "accept_fewer_words": true, "real_voice": short,
	})
	if isErr {
		t.Fatal(out)
	}
	vt := decodeUseNumber(t, readFile(t, paths.MyRulesPath()))["voice_target"].(map[string]any)
	if _, ok := vt["colons_and_brackets"]; ok {
		t.Fatalf("the save adds a no-colons line under the word floor: %v", vt)
	}
	if strings.Contains(readFile(t, paths.BriefPath()), "Colons and brackets") {
		t.Fatal("the brief has a no-colons line under the word floor")
	}
}

// bw36HitIsNotTheWritersByRegexp is bw36HitIsNotTheWriters as it was before
// the per-hit regexp compile was taken out: the reference the scan is compared
// with.
func bw36HitIsNotTheWritersByRegexp(v lint.Violation, lines []string, q corpusQuotes) bool {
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
	occurrences := regexp.MustCompile(`(?i)`+regexp.QuoteMeta(v.Match)).FindAllStringIndex(q.text[start:end], -1)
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

// A hit's lookup must not compile a regexp: that undid the once-per-corpus
// speed fix (a corpus of thousands of hits paid thousands of compiles). A
// compile costs dozens of allocations; the scan costs at most the one slice of
// matches.
func TestBW36HitLookup_DoesNotCompileARegexpPerHit(t *testing.T) {
	lines := []string{"she wrote 'the colour proofs are ready' and the colour is right", "the centre is shut"}
	q := newCorpusQuotes(lines)
	v := lint.Violation{RuleID: "W36", Line: 1, Match: "colour", String: "colour"}
	if got := bw36HitIsNotTheWriters(v, lines, q); got {
		t.Fatal("the unquoted second colour should make the hit the writer's own")
	}
	if n := testing.AllocsPerRun(100, func() { bw36HitIsNotTheWriters(v, lines, q) }); n > 3 {
		t.Fatalf("a hit's lookup made %v allocations; a compiled regexp per hit made 21", n)
	}
}

// The scan that replaced the per-hit regexp finds the same occurrences the
// (?i) regexp did, whatever the case or Unicode: Kelvin sign and long s fold to
// k and s in a regexp but not under ToLower, and "\u0130" changes length when
// lowered, so lowering the text would shift every later offset.
func TestBW36HitLookup_SameAnswerAsTheRegexpOnRandomCorpora(t *testing.T) {
	words := []string{"colour", "Colour", "COLOUR", "centre", "organise", "organi\u017fe", "kilometre", "\u212Cilometre", "\u212Ailometre",
		"harbour", "stra\u00dfe", "STRA\u1e9eE", "\u03c3", "\u03c2", "\u03a3", "\u01c5", "\u01c4", "\u0130stanbul", "i\u0307", "the", "she", "wrote",
		"a", "of", "plan", "Harlow", "Centre", "\xff", "\ufffd"}
	seps := []string{" ", " ", " ", "  ", ", ", ". ", " '", "' ", " '", "' ", " \u2018", "\u2019 ", "'s ", "n't ", "\n", " \"", "\" "}
	rng := rand.New(rand.NewSource(20261204))
	differ := 0
	for trial := 0; trial < 400; trial++ {
		var lines []string
		for n := 1 + rng.Intn(8); n > 0; n-- {
			var b strings.Builder
			if rng.Intn(12) == 0 {
				b.WriteString("> ")
			}
			for k := 1 + rng.Intn(14); k > 0; k-- {
				b.WriteString(words[rng.Intn(len(words))])
				b.WriteString(seps[rng.Intn(len(seps))])
			}
			lines = append(lines, b.String())
		}
		q := newCorpusQuotes(lines)
		for li, line := range lines {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			for k := 0; k < 4; k++ {
				m := fields[rng.Intn(len(fields))]
				switch rng.Intn(4) {
				case 0:
					m = strings.ToUpper(m)
				case 1:
					m = strings.ToLower(m)
				}
				if !utf8.ValidString(m) {
					continue // a pattern with invalid UTF-8 makes the old regexp panic
				}
				v := lint.Violation{RuleID: "W36", Line: li + 1, Match: m, String: m}
				want, got := bw36HitIsNotTheWritersByRegexp(v, lines, q), bw36HitIsNotTheWriters(v, lines, q)
				if want != got {
					differ++
					t.Errorf("trial %d line %d match %q: regexp says %v, scan says %v; line %q", trial, li+1, m, want, got, line)
				}
			}
		}
		if differ > 5 {
			t.Fatal("too many differences")
		}
	}
}
