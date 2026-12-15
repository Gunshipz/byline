package gate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"byline/internal/paths"
)

func TestSessionSlug(t *testing.T) {
	for in, want := range map[string]string{"abc-1.2_x": "abc-1.2_x", `a/b\c d`: "a_b_c_d", "../../etc": ".._.._etc", "": ""} {
		if got := sessionSlug(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// TestSessionSlug_LongIDIsHashed is M8: a session id long enough that the
// slug alone wouldn't leave room for a ".read-exemplars" suffix on every
// filesystem gets hashed to a short, fixed, deterministic name instead of
// silently failing to arm.
func TestSessionSlug_LongIDIsHashed(t *testing.T) {
	newHome(t)
	long := strings.Repeat("a", 300)
	slug := sessionSlug(long)
	if len(slug) > slugMaxLen {
		t.Fatalf("slug is still %d characters: %q", len(slug), slug)
	}
	if slug == sessionSlug(strings.Repeat("b", 300)) {
		t.Fatal("two different long ids hashed to the same slug")
	}
	if slug != sessionSlug(long) {
		t.Fatal("hashing the same long id twice must be deterministic")
	}
	arm(slug)
	if !isArmed(slug) {
		t.Fatal("a hashed long-id slug must still be armable")
	}
}

func TestState_ArmReadReset(t *testing.T) {
	newHome(t)
	arm("s1")
	recordRead("s1", "brief")
	if !isArmed("s1") || isArmed("s2") || !hasRead("s1", "brief") || hasRead("s1", "profile") {
		t.Fatal("arm or read marks wrong")
	}
	if _, err := os.Stat(filepath.Join(paths.StateDir(), "s1.armed")); err != nil {
		t.Fatal("state must live under paths.StateDir()")
	}
	resetSession("s1")
	if isArmed("s1") || hasRead("s1", "brief") {
		t.Fatal("reset left marks behind")
	}
}

func TestState_PruneRemovesOnlyOldFiles(t *testing.T) {
	newHome(t)
	pruneState(stateMaxAge) // no state folder yet: must not panic
	arm("old")
	arm("new")
	when := time.Now().Add(-8 * 24 * time.Hour)
	os.Chtimes(filepath.Join(paths.StateDir(), "old.armed"), when, when)
	pruneState(stateMaxAge)
	if isArmed("old") || !isArmed("new") {
		t.Fatal("prune removed the wrong file")
	}
}

// Review finding (release 1.1.0 draft): isSessionMark wasn't
// updated for the two new per-session marks the Stop-gate outline-pause
// fix added, so pruneState would never remove them -- an old
// plan-attempt or outline-grace mark would accumulate forever for any
// session that ends without a /clear.
func TestState_PruneRemovesOldPlanAttemptAndOutlineGrace(t *testing.T) {
	newHome(t)
	markDocumentPlanAttempt("old")
	markOutlineGraceUsed("old")
	when := time.Now().Add(-8 * 24 * time.Hour)
	for _, f := range []string{documentPlanAttemptFile("old"), documentOutlineGraceFile("old")} {
		if err := os.Chtimes(f, when, when); err != nil {
			t.Fatal(err)
		}
	}
	pruneState(stateMaxAge)
	if _, planned := documentPlanAttemptAt("old"); planned {
		t.Fatal("prune must remove an old plan-attempt mark")
	}
	if outlineGraceUsed("old") {
		t.Fatal("prune must remove an old outline-grace mark")
	}
}

// TestState_PruneKeepsRulesSaved is M1: pruneState must remove only the
// gate's own session marks (an ".armed" or a ".read-" file), never another
// file something else in Byline put under state/, such as rules-saved.
func TestState_PruneKeepsRulesSaved(t *testing.T) {
	newHome(t)
	saved := paths.RulesSavedPath()
	if err := os.MkdirAll(filepath.Dir(saved), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(saved, []byte("2020-01-01T00:00:00Z"), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(saved, when, when); err != nil {
		t.Fatal(err)
	}
	pruneState(stateMaxAge)
	if _, err := os.Stat(saved); err != nil {
		t.Fatal("prune removed state/rules-saved, which the gate doesn't own")
	}
}

// TestPruneReceipts_RemovesOnlyOldOnes is M7: receipts outlive
// receiptLifetime forever unless something prunes them, and only the
// stale ones should go.
func TestPruneReceipts_RemovesOnlyOldOnes(t *testing.T) {
	newHome(t)
	addReceipt(t, bodyMD, receiptLifetime+time.Hour)
	addReceipt(t, bodyMD, 0)
	if entries, _ := os.ReadDir(paths.ReceiptsDir()); len(entries) != 2 {
		t.Fatalf("fixture must write 2 receipts, got %d", len(entries))
	}
	pruneReceipts(receiptLifetime)
	entries, err := os.ReadDir(paths.ReceiptsDir())
	if err != nil || len(entries) != 1 {
		t.Fatalf("want 1 receipt left, got %d (%v)", len(entries), err)
	}
}

// TestPersonRequestedNoHeadings_TableOfPhrasings: a drafting model can
// declare spec.noHeadings itself, but it
// only holds when the person's own recorded request -- never the
// model's retelling -- asks for no section headings, in a decline word
// followed by headings, headers, subheadings or subheads
// (noHeadingsRe).
func TestPersonRequestedNoHeadings_TableOfPhrasings(t *testing.T) {
	cases := []struct {
		name    string
		request string
		want    bool
	}{
		{"no headings", "Please write it with no headings.", true},
		{"no section headings", "Four paragraphs, with no section headings.", true},
		{"without headings", "Send it without headings, just prose.", true},
		{"without section headings", "Write it without section headings.", true},
		{"no subheadings", "No subheadings, please.", true},
		{"uppercase", "NO SECTION HEADINGS, got it?", true},
		{"without any headings", "Write it without any headings.", true},
		{"no headers", "Keep it short, no headers.", true},
		{"don't use headings", "Please don't use headings.", true},
		{"curly apostrophe", "Please don\u2019t use headings.", true},
		{"do not use section headers", "Do not use section headers in it.", true},
		{"skip the headings", "Skip the headings, just prose.", true},
		{"avoid headings", "Avoid headings.", true},
		{"drop all section headings", "Drop all section headings.", true},
		{"omit subheads", "Omit the subheads.", true},
		{"don't include headings", "Don't include headings.", true},
		{"do not include any section headers", "Do not include any section headers.", true},
		{"leave out the subheadings", "Leave out the subheadings.", true},
		{"line break inside the phrase", "Four paragraphs, no\nsection headings.", true},
		{"no more than three headings", "Use no more than three headings.", false},
		{"add headings", "Please add headings.", false},
		{"with headings", "Write it with headings.", false},
		{"use short headings", "Use short headings.", false},
		{"keep the headings", "Keep the headings as they are.", false},
		{"headings listed, not declined", "Headings: Purpose, Context", false},
		// singular "heading" isn't in the pattern, so a note about heading edits isn't a decline
		{"no heading changes needed", "No heading changes needed.", false},
		{"word-bounded, not a substring", "The casino headings are fine.", false},
		{"one-13's own request", oneThirteenRequestForTest, true},
		{"ordinary request, no phrase at all", "Write the one-pager for Deshawn by Friday.", false},
		{"headings asked for, not declined", "Use clear headings throughout, please.", false},
		{"empty request", "", false},
		// a negated decline word asks to keep the headings
		{"don't skip the headings", "Please don't skip the headings.", false},
		{"don't leave out the headings", "Don't leave out the headings.", false},
		{"do not drop the section headings", "Do not drop the section headings.", false},
		{"never omit the subheads", "Never omit the subheads.", false},
		{"curly don't avoid headings", "Don\u2019t avoid headings.", false},
		{"a negated one, then a real decline", "Don't skip the intro. Then, no headings.", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			newHome(t)
			slug := "sess-" + sessionSlug(c.name)
			if c.request != "" {
				recordCheckSession(map[string]any{"tool_name": "mcp__byline-mcp__byline_check", "session_id": slug})
				RecordPrompt(slug, c.request)
			}
			if got := PersonRequestedNoHeadings(); got != c.want {
				t.Errorf("%q: got %v, want %v", c.request, got, c.want)
			}
		})
	}
}

// oneThirteenRequestForTest is a real drafting request, verbatim, that
// motivated the no-headings override. Its
// phrasing ("...four paragraphs, with no section headings.") sits
// buried inside a realistic multi-sentence request, not standing alone.
const oneThirteenRequestForTest = `Today is Wednesday, November 18, 2026.
Write the complete one-pager (not an outline or a plan).
Between 450 and 650 words (counted before the appendices).
It's for Deshawn Okafor, VP of Network Operations, who knows the Garrison Falls hub has been running weekend overtime; he needs the number of temp drivers still needed for the weekend crew first.
Deshawn Okafor needs to decide approve a temporary weekend crew at the Garrison Falls hub by December 5, 2026.
The source files are in files/ and company/.
It goes out under my name (Morgan Ashby). Examples of how I write are in writer/.
Use the standard format for a one-pager, in Markdown: four paragraphs, with no section headings.
Please include the number of temp drivers still needed for the weekend crew, the pallet backlog estimate for the cross-dock (with any caveat that applies to it), the October overtime cost for the hub, the total wage cost for the temporary crew, and the Pinehollow pilot, since it will come up later. Explain how the weekend backlog drove the overtime increase. Name the next step and who owns it.`
