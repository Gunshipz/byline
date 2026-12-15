package voice

import (
	"sort"
	"strings"
	"testing"

	"byline/internal/rules"
)

// I2: a single short reply used to drag every metric's lo to 0 and set hi
// from one long email (gate-p12-p5-review.md). The fix: only messages of
// 40 or more words count, and percentile() is the 10th/90th-percentile
// building block Calibrate uses instead of min/max.
func TestPercentile_TenAndNinety(t *testing.T) {
	// Linear interpolation over 5 sorted values 10,20,30,40,50: p10 is at
	// rank 0.4 (10% of 4 steps), p90 is at rank 3.6.
	vals := []float64{10, 20, 30, 40, 50}
	if got := percentile(vals, 10); got != 14 {
		t.Fatalf("p10 = %v, want 14", got)
	}
	if got := percentile(vals, 90); got != 46 {
		t.Fatalf("p90 = %v, want 46", got)
	}
	if got := percentile([]float64{7}, 10); got != 7 {
		t.Fatalf("single value = %v, want 7", got)
	}
	if got := percentile([]float64{7, 9}, 50); got != 8 {
		t.Fatalf("midpoint = %v, want 8", got)
	}
}

// I2: calibrate over messages of 40 or more words only. These three
// messages (30, 33 and 37 words) are each under that floor, so none
// qualify and Calibrate must say so with nil, the same as too few
// messages altogether.
func TestCalibrate_SkipsMessagesUnder40Words(t *testing.T) {
	corpus := "I'm sending the draft today, so you can review it before Wed. I think the numbers hold up, and I checked them twice. Let me know if anything looks off.\n---\n" +
		"We moved the review to Thursday. I don't have the final cost yet, but you'll have it by noon. My guess is it lands close to the estimate, so we should be fine.\n---\n" +
		"Thanks for the notes. I agree with most of them, and I'll fold them in tonight. Your point about the timeline is fair, so I pushed the launch a week. We can talk Monday if you want.\n"
	if Calibrate(corpus) != nil {
		t.Fatal("three sub-40-word messages must give nil, not a baseline")
	}
}

// I2: each range is the 10th to 90th percentile across qualifying
// messages, lo x 0.9 and hi x 1.1 -- not the old min/max. Built from the
// same measure() and percentile() building blocks those functions already
// have their own tests for, so this checks Calibrate wires them together
// correctly, not that the arithmetic itself is right.
func TestCalibrate_PercentileRangeFromQualifyingMessages(t *testing.T) {
	msgA := "I'm sending the complete draft to the whole team today, so everyone can review it closely before Wednesday afternoon. I think the numbers hold up well under scrutiny, and I checked each line twice against the source data we collected. Let me know if anything here looks off to you, because I'd rather fix it now than later."
	msgB := "We moved the full review to Thursday morning instead, since the room was already booked for something else. I don't have the final cost yet, but you'll have the complete number by noon tomorrow at the latest. My guess is it lands close to the estimate, so we should plan around that for now."
	msgC := "Thanks for all the detailed notes on the proposal, they were really thorough. I agree with most of them, and I'll fold the easy ones in tonight before the next draft goes out. Your point about the timeline is fair, so I pushed the launch back a full week to be safe."
	corpus := msgA + "\n---\n" + msgB + "\n---\n" + msgC + "\n"

	got := Calibrate(corpus)
	if got == nil {
		t.Fatal("three 40+ word messages must give a baseline, not nil")
	}
	baseline := got["baseline"].(map[string]any)

	for _, sm := range ScoredMetrics {
		var vals []float64
		for _, msg := range []string{msgA, msgB, msgC} {
			vals = append(vals, metricValue(measure(nil, msg), sm.Key))
		}
		sort.Float64s(vals)
		wantLo := round2(percentile(vals, 10) * 0.9)
		wantHi := round2(percentile(vals, 90) * 1.1)
		r := baseline[sm.Key].(map[string]any)
		if r["lo"] != wantLo || r["hi"] != wantHi {
			t.Errorf("%s: got lo=%v hi=%v, want lo=%v hi=%v", sm.Key, r["lo"], r["hi"], wantLo, wantHi)
		}
	}
}

func round2(f float64) float64 {
	return float64(int(f*100+0.5)) / 100
}

// Three plain messages of 40 or more words each, with no colon and no
// bracket in them, so Calibrate returns a baseline for them.
const (
	plainMsgA = "I'm sending the complete draft to the whole team today, so everyone can review it closely before Wednesday afternoon. I think the numbers hold up well under scrutiny, and I checked each line twice against the source data we collected. Let me know if anything here looks off to you, because I'd rather fix it now than later."
	plainMsgB = "We moved the full review to Thursday morning instead, since the room was already booked for something else. I don't have the final cost yet, but you'll have the complete number by noon tomorrow at the latest. My guess is it lands close to the estimate, so we should plan around that for now."
	plainMsgC = "Thanks for all the detailed notes on the proposal, they were really thorough. I agree with most of them, and I'll fold the easy ones in tonight before the next draft goes out. Your point about the timeline is fair, so I pushed the launch back a full week to be safe."
)

// research/voice-causes.md theme 3b: when none of the person's own messages
// holds a colon or a bracket, setup's measurement adds the brief line that says
// so; any one colon or bracket, in any message, keeps it out.
func TestCalibrate_NoColonsOrBracketsLineOnlyWhenBothAreZero(t *testing.T) {
	corpus := func(c string) string { return plainMsgA + "\n---\n" + plainMsgB + "\n---\n" + c }
	line := func(c string) (string, bool) {
		got := Calibrate(corpus(c))
		if got == nil {
			t.Fatal("three 40+ word messages must give a baseline, not nil")
		}
		v, ok := got[rules.VoiceKeyColonsAndBrackets].(string)
		return v, ok
	}

	v, ok := line(plainMsgC)
	if !ok || !strings.Contains(v, "No colons and no brackets in a reply body") || !strings.Contains(v, "caveat as a clause") {
		t.Fatalf("a writer with no colon and no bracket should get the line, got %q (present %v)", v, ok)
	}

	for name, c := range map[string]string{
		"colon before a word":       plainMsgC + " One correction on October: the figure moved.",
		"colon before a digit":      plainMsgC + " The total: 5 sites.",
		"colon ending a line":       plainMsgC + "\nHere is the list:\nthe two sites",
		"round bracket":             plainMsgC + " The Hours of Service (HOS) rule applies.",
		"square bracket":            plainMsgC + " See the note [1] for the source.",
		"only a lone close bracket": plainMsgC + " Item 1) is done.",
		// Lines the sentence metrics drop (bullets, headings, tables) still
		// show the writer uses a colon or a bracket, and so do a bold or
		// italic label and a colon before a closing quote.
		"colon in a bullet":         plainMsgC + "\n- Reno: 34 trailers",
		"bracket in a bullet":       plainMsgC + "\n- Reno (west) is fine",
		"colon in a heading":        plainMsgC + "\n# Plan: Q3",
		"bracket in a table row":    plainMsgC + "\n| Reno | 34 (est) |",
		"markdown bold label":       plainMsgC + "\n**Update:** the plan moved.",
		"markdown italic label":     plainMsgC + "\n*Update:* the plan moved.",
		"slack italic label":        plainMsgC + "\n_Note:_ the plan moved.",
		"colon before a quote mark": plainMsgC + ` She wrote "the plan is this:" and left.`,
		"colon before a curly mark": plainMsgC + " She wrote \u201cthe plan is this:\u201d and left.",
	} {
		if v, ok := line(c); ok {
			t.Errorf("%s: a colon or bracket in the samples should keep the line out, got %q", name, v)
		}
	}

	// A message under 40 words isn't measured for the baseline, but a colon in
	// it still shows the writer uses colons.
	if _, ok := Calibrate(corpus(plainMsgC) + "\n---\nQuick note: done.\n")["colons_and_brackets"]; ok {
		t.Error("a colon in a short message should keep the line out")
	}

	// Things that look like a colon but aren't one the writer typed as punctuation.
	for name, c := range map[string]string{
		"a time":        plainMsgC + " The call is at 10:30 tomorrow.",
		"a link":        plainMsgC + " The plan is at https://example.com/plan today.",
		"a Slack emoji": plainMsgC + " Done :thumbsup: and :white_check_mark: for now.",
		"a header line": "Subject: Re the plan\n" + plainMsgC,
	} {
		if _, ok := line(c); !ok {
			t.Errorf("%s: shouldn't count as a colon, but the line was left out", name)
		}
	}
}

// A link's own brackets and parentheses are not the writer's: a markdown link,
// a reference link or footnote, and a URL with parentheses in it all keep the
// no-colons-or-brackets line, while a real aside, even beside a link, does not.
func TestCalibrate_LinkBracketsAreNotTheWriters(t *testing.T) {
	corpus := func(c string) string { return plainMsgA + "\n---\n" + plainMsgB + "\n---\n" + c }
	has := func(c string) bool {
		got := Calibrate(corpus(c))
		if got == nil {
			t.Fatal("three 40+ word messages must give a baseline, not nil")
		}
		_, ok := got[rules.VoiceKeyColonsAndBrackets].(string)
		return ok
	}

	for name, c := range map[string]string{
		"markdown link":               plainMsgC + " The plan is in [the shared plan](https://example.com/plan) for now.",
		"markdown link, parens in it": plainMsgC + " Background is at [the port page](https://example.com/wiki/Harbour_(port)) if useful.",
		"bare url with parens":        plainMsgC + " Background is at https://example.com/wiki/Harbour_(port) if useful.",
		"slack link, parens in it":    plainMsgC + " Background is at <https://example.com/wiki/Harbour_(port)|the port page> if useful.",
		"html link, parens in it":     plainMsgC + ` Background is at <a href="https://example.com/wiki/Harbour_(port)">the port page</a> if useful.`,
		"reference footnote":          plainMsgC + " The figures come from the quarterly sheet [1].\n\n[1]: https://example.com/sheet",
		"reference link":              plainMsgC + " The notes are in [the folder][docs] now.\n\n[docs]: https://example.com/notes",
		"reference link, other case":  plainMsgC + " The notes are in [the folder][Docs] now.\n\n[docs]: https://example.com/notes",
		"markdown mail link":          plainMsgC + " Write to [the desk](mailto:desk@example.com) with questions.",
	} {
		if !has(c) {
			t.Errorf("%s: a link's own brackets shouldn't count as the writer's, but the line was left out", name)
		}
	}

	for name, c := range map[string]string{
		"aside":                     plainMsgC + " The old plan (like this one) is gone.",
		"aside beside a link":       plainMsgC + " See [the plan](https://example.com/plan) (the old one) for now.",
		"aside wrapping a url":      plainMsgC + " The plan is up (see https://example.com/plan) for now.",
		"square aside beside a url": plainMsgC + " The plan is at https://example.com/plan [draft] for now.",
		"footnote with no source":   plainMsgC + " See the note [1] for the source.",
		// Forms that look like link syntax but aren't: a Slack tag or HTML after
		// "[label]:", two bracket groups with no definition, a "(v2)" that isn't an address.
		"label colon, slack channel tag": plainMsgC + "\n[Reminder]: <!channel> the rota changes on Friday.",
		"label colon, slack user tag":    plainMsgC + "\n[FYI]: <@U12345> can you check the rota?",
		"label colon, html":              plainMsgC + "\n[Update]: <b>the rota is final</b>",
		"two groups, no definition":      plainMsgC + "\n[WIP][Q3] the rota is ready for Friday.",
		"two footnote marks":             plainMsgC + " The plan has two notes [1][2] in the margin.",
		"bracket then a version":         plainMsgC + "\n[draft](v2) is attached for the team.",
	} {
		if has(c) {
			t.Errorf("%s: a real bracket the writer typed should keep the line out, but it was added", name)
		}
	}
}
