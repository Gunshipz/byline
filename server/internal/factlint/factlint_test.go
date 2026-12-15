package factlint

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"byline/internal/rules"
)

const src = "The pilot covers 26 offices and costs $4,500 a month. Only two of the five sites landed. " +
	"The vendor said: we need the permits first. Growth was 12% last year.\n"
const draft = "To: sam@example.com\nSubject: Pilot\n\nThe pilot covers 26 offices, 30 sites, and costs $4,500. Growth hit 12% and then 15%.\n" +
	"Three of the five sites landed.\n\"we need the permits first.\" was the line, and \"nobody asked for this\" too.\n" +
	"Acme Logistics Group runs it. The Review Board met. They felt rushed.\n\nThanks,\nSam\nManager, Ops\nWest Region Office\n"

var none = &rules.Set{}

// Measured 2026-11-10 with today's factlint.mjs, plus round 5 change 4's
// UNLABELLED_FIGURE: the draft's "12%" drops the source's "last year", so
// it no longer carries the source's label. "$4,500." is flagged because
// the money pattern keeps the full stop.
func TestRun_Synthetic(t *testing.T) {
	want := []Flag{{"UNSOURCED_NUMBER", "30"}, {"UNSOURCED_NUMBER", "$4,500."}, {"UNSOURCED_NUMBER", "15%"},
		{"WRONG_COUNT", "Three of the five (source asserts 2)"}, {"UNSOURCED_QUOTE", "nobody asked for this"},
		{"UNSOURCED_PROPER_NOUN", "Acme Logistics Group"}, {"ASSUMED_REACTION", "They felt"},
		{"UNLABELLED_FIGURE", "12% (source: last year)"}}
	if got := Run(none, draft, src); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

const named = "Jordan Sample approved it.\nJordan Sample\nWest Region Office\n"

func TestRun_KnownNamesAndSignatureLines(t *testing.T) {
	want := []Flag{{"UNSOURCED_PROPER_NOUN", "Jordan Sample"}, {"UNSOURCED_PROPER_NOUN", "West Region Office"}}
	if got := Run(none, named, "nothing\n"); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	if got := Run(&rules.Set{KnownNames: []string{"Jordan"}, SignatureLines: []string{"Jordan Sample"}}, named, "nothing\n"); len(got) != 0 {
		t.Fatal(got)
	}
}

// Gate finding I4: with no signature_lines configured, factlint still must
// not flag a person's own closing sign-off.
func TestRun_NoSignatureLinesCutsGenericClosing(t *testing.T) {
	draft := "Thanks for reading.\n\nThanks,\nJordan Sample\nSenior Program Manager\nNorth America Operations\n"
	if got := Run(none, draft, "nothing here\n"); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestRun_CRLFMatchesLF(t *testing.T) {
	if !reflect.DeepEqual(Run(none, strings.ReplaceAll(draft, "\n", "\r\n"), src), Run(none, draft, src)) {
		t.Fatal("CRLF differs")
	}
}

// Product owner approved two changes on top of factlint.mjs: forgive a
// total or difference the writer worked out from numbers already in the
// source (matched at the draft's own precision and units), and skip
// headings when hunting for names.

// A sum of two numbers, a K-suffixed figure matching the source's plain
// digits, and a difference must all stop being flagged.
func TestRun_DerivedTotalAllowed(t *testing.T) {
	src := "Setup fee $14,350 plus a $2,100 surcharge. Vendor spend is 554000 this year, 340000 next year."
	draft := "The invoice totals $16,450. Vendor spend drops to $340K from $554K, a $214K cut."
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

// A percentage change and a ratio-as-percent, each worked out from a pair
// of numbers in the source, must stop being flagged.
func TestRun_PercentageChangeAllowed(t *testing.T) {
	src := "Revenue grew from 41 units to 22 units. Of 80 requests, 20 were urgent."
	draft := "Volume fell 46%, from 41 units to 22 units. 25% of requests were urgent."
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

// A number with no sum, difference, percentage change, or ratio in the
// source behind it is still flagged - derivation must not forgive an
// arbitrary number.
func TestRun_UnderivableNumberStillFlagged(t *testing.T) {
	src := "Revenue grew from 41 units to 22 units.\n"
	draft := "Headcount will reach 58 next year.\n"
	want := []Flag{{"UNSOURCED_NUMBER", "58"}}
	if got := Run(none, draft, src); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

// A name in a markdown `#` heading, a bold-only line, or a setext-
// underlined title must not be flagged.
func TestRun_HeadingNameSkipped(t *testing.T) {
	for _, draft := range []string{
		"# Avery Example quarterly update\n\nThe team shipped on time.\n",
		"**Avery Example Quarterly Update**\n\nThe team shipped on time.\n",
		"Avery Example Quarterly Update\n==============================\n\nThe team shipped on time.\n",
	} {
		if got := Run(none, draft, "nothing here\n"); len(got) != 0 {
			t.Fatal(draft, got)
		}
	}
}

// The same name in ordinary body text (not a heading) must still be
// flagged - the skip is for headings, not for the name itself.
func TestRun_BodyNameStillFlagged(t *testing.T) {
	draft := "Avery Example signed off on the launch.\n"
	want := []Flag{{"UNSOURCED_PROPER_NOUN", "Avery Example"}}
	if got := Run(none, draft, "nothing here\n"); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestFactlintCLI(t *testing.T) {
	dir := t.TempDir()
	d, s, one := filepath.Join(dir, "draft.txt"), filepath.Join(dir, "src.txt"), filepath.Join(dir, "one.txt")
	os.WriteFile(d, []byte(draft), 0o600)
	os.WriteFile(s, []byte(src), 0o600)
	os.WriteFile(one, []byte("The total is 30.\n"), 0o600)
	var o, e bytes.Buffer
	code := RunCLI([]string{d, s}, none, &o, &e)
	lines := strings.Split(o.String(), "\n")
	if code != 1 || lines[0] != d+" vs source: 8 source-fidelity flags" || lines[1] != `  [UNSOURCED_NUMBER] "30"` {
		t.Fatal(code, o.String())
	}
	o.Reset()
	if RunCLI([]string{one, s}, none, &o, &e); !strings.HasPrefix(o.String(), one+" vs source: 1 source-fidelity flag\n") {
		t.Fatal(o.String())
	}
	if code := RunCLI([]string{d}, none, &o, &e); code != 2 || !strings.Contains(e.String(), "usage: byline-mcp factlint <draft> <source>") {
		t.Fatal(code)
	}
}

func TestRun_SentenceStarterNotGluedOntoName(t *testing.T) {
	draft := "Before Lookout went live, tickets waited before triage.\n"
	// Round 5 change 1: UNSOURCED_PAIRING still flags this one, correctly
	// -- the source only ever says Lookout launched, never that tickets
	// waited on it. Check 4 (UNSOURCED_PROPER_NOUN) is what this test
	// covers, and it stays clean.
	want := []Flag{{"UNSOURCED_PAIRING", "Lookout: Before Lookout went live, tickets waited before triage."}}
	if got := Run(none, draft, "Lookout launched in May.\n"); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestRun_SentenceStarterDroppedButRestOfNameStillChecked(t *testing.T) {
	draft := "Since Avery Example joined, since then nothing slipped.\n"
	want := []Flag{{"UNSOURCED_PROPER_NOUN", "Avery Example"}}
	if got := Run(none, draft, "nothing here\n"); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestRun_NameAtSentenceStartStillFlaggedWhenFirstWordIsntOrdinary(t *testing.T) {
	draft := "Wei Example approved it.\n"
	// Round 5 change 1: UNSOURCED_PAIRING also fires on "Example" here --
	// the source's "Example approved the budget" shares only "approved"
	// with this sentence, one word short of its 2-word bar.
	want := []Flag{{"UNSOURCED_PROPER_NOUN", "Wei Example"}, {"UNSOURCED_PAIRING", "Example: Wei Example approved it."}}
	if got := Run(none, draft, "Example approved the budget.\n"); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestRun_ShareOfASourceTotalIsNotAWrongCount(t *testing.T) {
	draft := "Six of the 11 sites are live.\n"
	src := "Two of the pilot teams joined first. The rollout covers 11 sites.\n"
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestRun_WrongCountStillFlaggedWhenTheTotalIsNotInTheSource(t *testing.T) {
	draft := "Six of the 12 sites are live.\n"
	src := "Two of the pilot teams joined first. The rollout covers 11 sites.\n"
	got := Run(none, draft, src)
	found := false
	for _, f := range got {
		if f.Type == "WRONG_COUNT" {
			found = true
		}
	}
	if !found {
		t.Fatal(got)
	}
}

func TestTotalInSource_WholeNumbersOnly(t *testing.T) {
	cases := []struct {
		total, src string
		want       bool
	}{
		{"2", "revenue was 2.5 million", false},
		{"2", "about 2,500 tickets", false},
		{"11", "the rollout covers 11 sites.", true},
		{"11", "it ended at 11.", true},
		{"11", "it covered 110 sites", false},
		{"five", "only two of the five sites", true},
	}
	for _, c := range cases {
		if got := totalInSource(c.total, c.src); got != c.want {
			t.Errorf("totalInSource(%q, %q) = %v, want %v", c.total, c.src, got, c.want)
		}
	}
}

// Critique's own worked example (byline-critique.md failure mode 6):
// against a source with "2,472 hours ... 412 sites ... 37 sites", every
// one of these used to pass clean, because a draft number only had to
// share digits with a longer source number, not equal one.
func TestRun_WrongFigureNoLongerPassesOnSharedDigits(t *testing.T) {
	src := "The project logged 2,472 hours across 412 sites. Only 37 sites are still open.\n"
	for _, draft := range []string{
		"The project logged 1,472 hours.\n",  // mis-split "1,472" used to read as "472"
		"The project logged 4,472 hours.\n",  // same mis-split as "472"
		"Across 41 sites, work continued.\n", // "41" used to pass as a substring of "412"
		"Across 12 sites, work continued.\n", // "12" used to pass as a substring of "412"
		"3 sites are still open.\n",          // a bare single digit, never checked at all before
	} {
		if got := Run(none, draft, src); len(got) == 0 {
			t.Errorf("draft %q: want a flag, got none", draft)
		}
	}
}

// Review finding (release 1.1.0): hasWholeWord replaced a
// per-call regexp.MustCompile in hasCapWord/writtenLowercase; it must
// still match only a whole word, same as \bword\b did.
func TestHasWholeWord_MatchesOnlyWholeWord(t *testing.T) {
	cases := []struct {
		word, text string
		want       bool
	}{
		{"Smith", "Ask Smith about it.", true},
		{"Smith", "AgathaSmithsonian runs it.", false}, // substring, not a whole word
		{"Smith", "Smith", true},                       // the whole text, no boundary bytes either side
		{"Smith", "", false},
		{"", "Smith", false},
		{"11", "it covered 110 sites", false},
		{"11", "it ended at 11.", true},
	}
	for _, c := range cases {
		if got := hasWholeWord(c.word, c.text); got != c.want {
			t.Errorf("hasWholeWord(%q, %q) = %v, want %v", c.word, c.text, got, c.want)
		}
	}
}

// Review finding (release 1.1.0 draft): hasWordIgnoringTrailingS
// replaced a per-call regexp.MustCompile with hasWholeWord, the same
// fix hasCapWord/writtenLowercase already got; it must still match the
// word's trailing-s plural the same way `\bbases?\b` did.
func TestHasWordIgnoringTrailingS_MatchesSingularAndPlural(t *testing.T) {
	cases := []struct {
		lowerText, word string
		want            bool
	}{
		{"the base is set", "base", true},
		{"the bases are loaded", "base", true},
		{"the basesx is wrong", "base", false}, // not a whole word either way
		{"nothing here", "base", false},
	}
	for _, c := range cases {
		if got := hasWordIgnoringTrailingS(c.lowerText, c.word); got != c.want {
			t.Errorf("hasWordIgnoringTrailingS(%q, %q) = %v, want %v", c.lowerText, c.word, got, c.want)
		}
	}
}

// Review finding (release 1.1.0): check 1b's noun capture must
// skip a stop word, or two unrelated "<n> of ..." statements collide on
// "of" itself and raise a false WRONG_COUNT.
func TestRun_SingleDigitCountIgnoresStopWordNoun(t *testing.T) {
	src := "5 of the teams finished early.\n"
	draft := "3 of the regions finished early.\n"
	for _, f := range Run(none, draft, src) {
		if f.Type == "WRONG_COUNT" {
			t.Fatalf("want no WRONG_COUNT on a stop-word noun, got %v", f)
		}
	}
}

// Review finding (release 1.1.0 draft): singleDigitCountRe's \b
// only guards against a longer run of digits, not a preceding '.', ','
// or '$', so a decimal's or a money figure's tail digit read as a
// standalone count ("3.5 days" -> "5 days"; "$5 fee" -> "5 fee") and
// could collide with an unrelated source count for the same noun.
func TestRun_SingleDigitCountIgnoresDecimalAndMoneyTail(t *testing.T) {
	cases := []struct {
		name, src, draft string
	}{
		{"decimal", "The rollout took 12 days to finish.\n", "The extension added 3.5 days of buffer.\n"},
		{"money", "There were 12 fee changes last quarter.\n", "An extra $5 fee was added to the invoice.\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, f := range Run(none, c.draft, c.src) {
				if f.Type == "WRONG_COUNT" {
					t.Fatalf("want no WRONG_COUNT, got %v", f)
				}
			}
		})
	}
}

// Review finding (release 1.1.0 draft, same class as the fix
// above): countNounRe had no guard against a decimal tail in the
// source itself, so "2.5 days" could seed srcCountByNoun["days"] with
// a spurious "5", masking a real WRONG_COUNT against the source's own
// separate, genuine count for that noun.
func TestRun_CountNounReIgnoresDecimalTailInSource(t *testing.T) {
	src := "The migration ran for 37 days. A 2.5 days outage followed.\n"
	draft := "The migration ran for 5 days.\n"
	found := false
	for _, f := range Run(none, draft, src) {
		if f.Type == "WRONG_COUNT" {
			found = true
		}
	}
	if !found {
		t.Fatal("want WRONG_COUNT: source's real count for \"days\" is 37, not the spurious \"5\" from \"2.5\"")
	}
}

// Review finding (release 1.1.0 draft): numberRe's money
// alternative can swallow a source sentence's own closing full stop
// along with the digits ("$4,500."); sourceNumberTokenSets must drop
// that before comparing, or a source figure written at a sentence's
// end never matches the same figure a draft restates mid-sentence.
func TestRun_SourceTrailingPeriodOnMoneyDoesNotFalselyFlag(t *testing.T) {
	src := "The vendor raised the price to $4,500."
	draft := "The vendor raised the price to $4,500, effective immediately.\n"
	for _, f := range Run(none, draft, src) {
		if f.Type == "UNSOURCED_NUMBER" {
			t.Fatalf("want no UNSOURCED_NUMBER: source's own figure is $4,500, just glued to the sentence's full stop: got %v", f)
		}
	}
}

// Review finding (release 1.1.0 draft): sourceLabelRuns had the
// same trailing-punctuation gap the commit above fixed in
// sourceNumberTokenSets, just not fixed here too -- a source figure
// written at a sentence's end never matched bare/exact at all, so it
// silently dropped its own label instead of registering it.
func TestSourceLabelRuns_IgnoresTrailingPeriod(t *testing.T) {
	S := norm("the cap is $4,500. vendor fees apply")
	bare := normalizedNumberToken("$4,500")
	exact := norm("$4,500")
	if runs := sourceLabelRuns(S, bare, exact); len(runs) == 0 {
		t.Fatal("want a label run even though the source figure ends a sentence")
	}
}

// The right figures from the same source must still pass clean.
func TestRun_RightFiguresStillPassAgainstSameSource(t *testing.T) {
	src := "The project logged 2,472 hours across 412 sites. Only 37 sites are still open.\n"
	draft := "The project logged 2,472 hours across 412 sites. 37 sites are still open.\n"
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

// A relative-day word the draft copies verbatim from a matching source
// sentence is probably still the source's own day, not the reader's.
func TestRun_CopiedRelativeDayFlagged(t *testing.T) {
	src := "The WMS confirmation for this weekend went out Friday.\n"
	draft := "The WMS confirmation for this weekend is done.\n"
	want := []Flag{{"COPIED_RELATIVE_DATE", "The WMS confirmation for this weekend is done."}}
	if got := Run(none, draft, src); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

// The same word is fine when no source sentence on the same topic holds
// it -- the draft isn't copying a stale day, it's stating its own.
func TestRun_OwnRelativeDayNotFlagged(t *testing.T) {
	src := "The WMS system handles shipping confirmations.\n"
	draft := "We'll confirm this weekend.\n"
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

// "still"/"currently"/"right now"/"as of now" with no matching source
// sentence behind them is an unsupported claim that a status holds.
func TestRun_UnsupportedCurrencyWordFlagged(t *testing.T) {
	src := "The deal needs legal review before it can close.\n"
	draft := "The deal is still pending legal review.\n"
	want := []Flag{{"COPIED_RELATIVE_DATE", "The deal is still pending legal review."}}
	if got := Run(none, draft, src); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

// Review finding (release 1.1.0): a sentence tripping both a
// relative-day phrase and an unsupported currency word must come back
// as one COPIED_RELATIVE_DATE finding, not two identical-looking ones.
func TestRun_SentenceTrippingTwoDatePhrasesFlaggedOnce(t *testing.T) {
	src := "The update for this weekend was confirmed Friday.\n"
	draft := "The update is still pending this weekend.\n"
	want := []Flag{{"COPIED_RELATIVE_DATE", "The update is still pending this weekend."}}
	if got := Run(none, draft, src); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

// The same currency word is fine once a matching source sentence backs it.
func TestRun_SupportedCurrencyWordNotFlagged(t *testing.T) {
	src := "The deal is still pending legal review.\n"
	draft := "The deal is still pending legal review, per compliance.\n"
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

// Round 4 change 2: a causal or absolute claim with no source sentence
// stating the same claim is UNSOURCED_LINK, flagged by the draft
// sentence's first 60 characters.
func TestRun_UnsourcedLinkFlagged(t *testing.T) {
	src := "The contractor quoted a $4,000 increase to keep both crews on site past Friday.\n"
	draft := "We cannot keep both crews on site because the client cut the budget.\n"
	want := []Flag{{"UNSOURCED_LINK", "We cannot keep both crews on site because the client cut the"}}
	if got := Run(none, draft, src); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

// The same claim passes clean once a source sentence states the same
// marker and shares at least 2 content words with the draft sentence.
func TestRun_LinkSourcedBySourceSentence(t *testing.T) {
	src := "Because the client cut the budget, we cannot keep both crews on site past Friday.\n"
	draft := "We cannot keep both crews on site because the client cut the budget.\n"
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

// "since" and "so" are left out of the marker list, since the person uses
// them constantly for other things.
func TestRun_SinceAndSoAreNotLinkMarkers(t *testing.T) {
	draft := "Since the client cut the budget, we will need two more days.\n"
	if got := Run(none, draft, "Nothing related is here.\n"); len(got) != 0 {
		t.Fatal(got)
	}
}

// Round 5 change 4: a sourced number that drops the source's own words for
// what it counts reads as a different figure ("31" alone reads like a
// state, not the doors the source says it counts) and is UNLABELLED_FIGURE.
func TestRun_UnlabelledFigureFlagged(t *testing.T) {
	src := "The hub had 31 doors converted, well below plan.\n"
	draft := "The hub is at 31 this quarter.\n"
	want := []Flag{{"UNLABELLED_FIGURE", "31 (source: doors converted)"}}
	if got := Run(none, draft, src); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

// The same figure passes clean once the draft sentence keeps the source's
// own words for what it counts.
func TestRun_LabelledFigurePassesClean(t *testing.T) {
	src := "The hub had 31 doors converted, well below plan.\n"
	draft := "The hub converted 31 doors this quarter.\n"
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

// voice-causes.md theme 3c: a writer who spells British changes a source's
// "labor cost" to "labour cost". That is the same label in the writer's
// spelling, not a figure that lost its words, so it raises no flag; a
// different label still does, whichever spelling it's in.
func TestRun_UnlabelledFigureTreatsSpellingVariantsAsTheSameLabel(t *testing.T) {
	src := "The weekend came to 4,500 labor cost, above plan.\n"
	if got := Run(none, "The labour cost came to 4,500 for the weekend.\n", src); len(got) != 0 {
		t.Fatalf("labour against the source's labor raised %v", got)
	}
	back := "The weekend came to 4,500 labour cost, above plan.\n"
	if got := Run(none, "The labor cost came to 4,500 for the weekend.\n", back); len(got) != 0 {
		t.Fatalf("labor against the source's labour raised %v", got)
	}
	want := []Flag{{"UNLABELLED_FIGURE", "4,500 (source: labor cost)"}}
	if got := Run(none, "The labour hours came to 4,500 for the weekend.\n", src); !reflect.DeepEqual(got, want) {
		t.Fatalf("a different label should still flag, got %v", got)
	}
}

// When the source itself never gives the number a label (every run is
// empty, here because "of" immediately stops the scan), there's nothing to
// check the draft against, so no flag fires either way.
func TestRun_UnlabelledFigureSkippedWhenSourceGivesNoLabel(t *testing.T) {
	src := "Revenue was 31 of the total for the pilot.\n"
	draft := "The team cut 31 corners on the hub project.\n"
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

// Round 5 change 1: comparison and endorsement verbs are now linkMarkers
// too, so an unsourced one is caught the same way a causal claim is.
func TestRun_LinkMarkersIncludeComparisonWords(t *testing.T) {
	draft := "The dashboard confirms we hit the target.\n"
	want := []Flag{{"UNSOURCED_LINK", "The dashboard confirms we hit the target."}}
	if got := Run(none, draft, "Nothing related is here.\n"); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

// Round 5 change 1: a name the source also capitalizes, joined in the
// draft to a fact no single source sentence joins it to, is UNSOURCED_PAIRING.
func TestRun_UnsourcedPairingFlagged(t *testing.T) {
	src := "Jordan runs the pilot program. The deal closed without incident.\n"
	draft := "The report credits Jordan with closing the deal in June.\n"
	want := []Flag{{"UNSOURCED_PAIRING", "Jordan: The report credits Jordan with closing the deal in June."}}
	if got := Run(none, draft, src); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

// The same pairing passes clean once one source sentence holds the name
// plus 2 or more of the draft sentence's other content words.
func TestRun_SourcedPairingNotFlagged(t *testing.T) {
	src := "Jordan closed the deal in June after months of talks.\n"
	draft := "The report credits Jordan with closing the deal in June.\n"
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

// Round 5 change 1: a decided word in the draft, with a source sentence on
// the same topic still calling it open and never calling it decided, is
// DECIDED_VS_OPEN.
func TestRun_DecidedVsOpenFlagged(t *testing.T) {
	src := "The vendor contract is still pending legal review.\n"
	draft := "The vendor contract is confirmed.\n"
	want := []Flag{{"DECIDED_VS_OPEN", "The vendor contract is confirmed."}}
	if got := Run(none, draft, src); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

// The same decided word passes clean when the one source sentence on topic
// that still calls it open also calls it decided itself -- not a clean
// contradiction.
func TestRun_SourcedApprovedNotFlagged(t *testing.T) {
	src := "The vendor contract is approved by legal and pending finance signoff.\n"
	draft := "The vendor contract is approved.\n"
	if got := Run(none, draft, src); len(got) != 0 {
		t.Fatal(got)
	}
}

// UNSOURCED_TASK: a dated task given to a named person that no source
// sentence gives that person. Email header lines and roster rows don't
// count as a source sentence for it.
func TestRun_UnsourcedTask(t *testing.T) {
	draft := "Jordan Sample will send the vendor plan to Finance before Friday.\n"
	for _, tc := range []struct {
		src  string
		want int
	}{
		{"Jordan Sample will send the vendor plan to Finance this week.\n", 0},
		{"Attendees: Jordan Sample (Vendor Plan Lead), Finance\nThe vendor plan is late.\n", 1},
		{"| Jordan Sample | Vendor Plan Manager | Finance |\n", 1},
	} {
		n := 0
		for _, f := range Run(none, draft, tc.src) {
			if f.Type == "UNSOURCED_TASK" {
				n++
			}
		}
		if n != tc.want {
			t.Errorf("source %q: %d UNSOURCED_TASK flags, want %d", tc.src, n, tc.want)
		}
	}
	// A signature line "Morgan" also starts "Morgan Ashby owns ...": the
	// task is still read, though the signature cut drops it for the rest.
	sig := &rules.Set{SignatureLines: []string{"Cheers,", "Morgan"}}
	got := Run(sig, "Plan below.\nMorgan Ashby owns the vendor plan before Friday.\n", "nothing\n")
	if len(got) != 1 || got[0].Type != "UNSOURCED_TASK" {
		t.Errorf("after a signature-line prefix: %v", got)
	}
}

// Each task shape taskRe reads, alone in its sentence, so dropping its
// branch loses the flag; plus an Owner field's list-item scope, for its
// words (sourced, so no flag) and for its date cue ("Due:" after it).
func TestRun_UnsourcedTaskShapes(t *testing.T) {
	for _, tc := range []struct {
		draft, src string
		want       int
	}{
		{"Jordan Sample owns the vendor plan before Friday.", "", 1},
		{"Jordan Sample will send the vendor plan before Friday.", "", 1},
		{"Jordan Sample obtains the vendor plan before Friday.", "", 1},
		{"Jordan Sample works with Finance on the vendor plan before Friday.", "", 1},
		{"Jordan Sample asks Finance for the vendor plan before Friday.", "", 1},
		{"Jordan Sample confirms the vendor plan before Friday.", "", 1},
		{"Jordan Sample requests the vendor plan from Finance before Friday.", "", 1},
		{"Jordan Sample is to send the vendor plan before Friday.", "", 1},
		{"Jordan Sample is going to send the vendor plan before Friday.", "", 1},
		{"The next step is for Jordan Sample to send the vendor plan before Friday.", "", 1},
		{"The step belongs to Jordan Sample, who will send the vendor plan before Friday.", "", 1},
		{"Owner: Jordan Sample, before Friday.", "", 1},
		{"**Owner:** Jordan Sample, before Friday.", "", 1},
		{"1. Price the vendor plan. Owner: Jordan Sample. Due: before Friday.", "", 1},
		{"1. What does the vendor plan cost? Owner: Jordan Sample, before Friday.",
			"Jordan Sample will price the vendor plan's cost this week.", 0},
	} {
		n := 0
		for _, f := range Run(none, tc.draft+"\n", tc.src+"\n") {
			if f.Type == "UNSOURCED_TASK" {
				n++
			}
		}
		if n != tc.want {
			t.Errorf("%q: %d UNSOURCED_TASK flags, want %d", tc.draft, n, tc.want)
		}
	}
}

// The Task 8 replay (quick-1.4 PLAN.md), from saved Byline runs: at least
// 16 of the release build's 18 hand-read unsourced writer tasks flagged,
// at least 80% of fix5's and final2's held out, and none of the 4-fix
// build's sourced next steps.
func TestRun_UnsourcedTaskReplay(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "unsourced_task.json"))
	if err != nil {
		t.Fatal(err)
	}
	type tcase struct{ ID, Task, Draft string }
	var fx struct {
		Sources                map[string]string
		Tuning, Heldout, Clean []tcase
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	flagged := func(name string, cases []tcase) (n int) {
		for _, c := range cases {
			var hit []string
			for _, f := range Run(none, c.Draft, fx.Sources[c.Task]) {
				if f.Type == "UNSOURCED_TASK" {
					hit = append(hit, f.Val)
				}
			}
			if len(hit) > 0 {
				n++
			}
			t.Logf("%s %s: %d %q", name, c.ID, len(hit), hit)
		}
		t.Logf("%s: %d of %d flagged", name, n, len(cases))
		return n
	}
	if n := flagged("tuning", fx.Tuning); len(fx.Tuning) != 18 || n < 16 {
		t.Errorf("tuning: %d of %d flagged, want at least 16 of 18", n, len(fx.Tuning))
	}
	if n := flagged("heldout", fx.Heldout); len(fx.Heldout) == 0 || n*5 < len(fx.Heldout)*4 {
		t.Errorf("heldout: %d of %d flagged, want at least 80%%", n, len(fx.Heldout))
	}
	if n := flagged("clean", fx.Clean); len(fx.Clean) == 0 || n != 0 {
		t.Errorf("clean: %d of %d flagged, want 0", n, len(fx.Clean))
	}
}

// The signature region is only a real sign-off at the end of the draft (see
// textutil.ClosingBlock). A line that starts with "Cheers," or the writer's
// first name anywhere else (a byline under a document's title, "Morgan will
// send the file", a mid-text "Cheers, ...") is body text, and every later
// fact check still reads it.
var sigLines = &rules.Set{SignatureLines: []string{"Cheers,", "Morgan"}, KnownNames: []string{"Morgan"}}

// flagged lists the "TYPE value" of every flag Run raises for draft.
func flagged(set *rules.Set, draft, source string) []string {
	var out []string
	for _, f := range Run(set, draft, source) {
		out = append(out, f.Type+" "+f.Val)
	}
	return out
}

func TestRun_BylineUnderTitleDoesNotCutTheBody(t *testing.T) {
	doc := "**Ops planning review**\nMorgan Lee, Ops planning\n\n" +
		"The pilot covers 26 offices.\n\nThe pilot costs $9,900 a month and runs 41 weeks.\n\n" +
		"Growth was 12% last year, then 15%.\n"
	want := []string{"UNSOURCED_NUMBER $9,900", "UNSOURCED_NUMBER 41", "UNSOURCED_NUMBER 15%"}
	if got := flagged(sigLines, doc, "The pilot covers 26 offices. Growth was 12% last year.\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRun_ClosingSignOffStillSkipped(t *testing.T) {
	reply := "Hi Lena,\n\nThe pilot costs $9,900 a month.\n\nCheers,\nMorgan\nWest Region Office\nCall 555 0142\n"
	want := []string{"UNSOURCED_NUMBER $9,900"}
	if got := flagged(sigLines, reply, "The pilot covers 26 offices.\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("reply with a sign-off: got %q, want %q", got, want)
	}
	// With a byline under the title as well, the sign-off at the end is
	// still the part that is skipped.
	doc := "**Ops planning review**\nMorgan Lee, Ops planning\n\nThe pilot costs $9,900 a month.\n\n" +
		"Cheers,\nMorgan\nWest Region Office\nCall 555 0142\n"
	if got := flagged(sigLines, doc, "The pilot covers 26 offices.\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("document with a byline and a sign-off: got %q, want %q", got, want)
	}
}

func TestRun_SignatureLinesBlockAtTheEndSkipped(t *testing.T) {
	set := &rules.Set{SignatureLines: []string{"Jordan Sample", "North America Operations"}}
	doc := "The pilot costs $9,900 a month.\n\nJordan Sample\nSenior Program Manager\nNorth America Operations\nWest Region Office\n"
	want := []string{"UNSOURCED_NUMBER $9,900"}
	if got := flagged(set, doc, "The pilot covers 26 offices.\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRun_FirstNameStartingASentenceDoesNotCut(t *testing.T) {
	draft := "Plan below.\n\nMorgan will send the file on Friday.\n\nThe pilot costs $9,900 a month.\n\nCheers,\nMorgan\n"
	want := []string{"UNSOURCED_NUMBER $9,900"}
	if got := flagged(sigLines, draft, "The pilot covers 26 offices.\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRun_CheersMidTextDoesNotCut(t *testing.T) {
	draft := "Hi Lena,\n\nCheers, and thanks for the quick turnaround on the sizing.\n\n" +
		"The pilot costs $9,900 a month and runs 41 weeks, across two long paragraphs of plain text.\n\n" +
		"The vendor will confirm the other dates when it replies to the open questions we sent on Monday.\n\n" +
		"Cheers,\nMorgan\n"
	want := []string{"UNSOURCED_NUMBER $9,900", "UNSOURCED_NUMBER 41"}
	if got := flagged(sigLines, draft, "The pilot covers 26 offices.\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A last paragraph that starts with the writer's name but is too long to
// be a sign-off is body text too.
func TestRun_LongLastParagraphStartingWithNameDoesNotCut(t *testing.T) {
	draft := "Plan below.\n\nMorgan will send the file on Friday, and the vendor ships 41 units across the whole region next week.\n"
	want := []string{"UNSOURCED_NUMBER 41"}
	if got := flagged(sigLines, draft, "The pilot covers 26 offices.\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Sign-off shapes a reply can end in. The body holds one unsourced figure
// ($9,900); the block and what follows it hold names, a title and numbers no
// source gives, so the only flag a correct cut leaves is the body's figure.
// Setting A saves only "Cheers," and "Morgan"; setting B saves every line
// of the block, which is what setup does. A shape with noA is covered only
// when its lines are saved (B).
var signOffShapes = []struct {
	name, block, after string
	noA                bool
}{
	{"name only", "Morgan\n", "", false},
	{"thanks and a name", "Thanks,\nMorgan\n", "", false},
	{"four lines", "Cheers,\nMorgan Lee\nSenior Program Manager\nCall 555 0142 or write morgan@example.com\n", "", false},
	{"trailing blank lines", "Cheers,\nMorgan Lee\nSenior Program Manager\n", "\n\n", false},
	{"blank line after the closing line", "Cheers,\n\nMorgan Lee\nSenior Program Manager\n", "", false},
	{"dashes, then the block", "--\nCheers,\nMorgan Lee\nSenior Program Manager\n", "", false},
	{"one line", "Cheers, Morgan\n", "", false},
	{"best and a block", "Best,\nMorgan Lee\nSenior Program Manager\nWest Region Operations\n", "", false},
	{"two paragraphs", "Cheers,\nMorgan Lee\nSenior Program Manager\n\nWest Region Operations | Call 555 0142\nhttps://example.com/morgan\n", "", false},
	{"closing line, name and title, phone", "Cheers,\n\nMorgan Lee\nSenior Program Manager\n\nCall 555 0142\n", "", false},
	{"seven lines", "Morgan Lee\nSenior Program Manager\nWest Region Operations\nNorthwind Freight\n200 Dock Street, Suite 41\nSpringfield, 55501\nCall 555 0142\n", "", true},
	{"one long line", "Morgan Lee | Senior Program Manager | West Region Operations | Northwind Freight | Call 555 0142\n", "", true},
	{"long notice line at the end", "Cheers,\nMorgan Lee\nSenior Program Manager\n",
		"This message and any attached files are confidential and meant only for the person named above, so delete it if it reached you by mistake.\n", false},
	{"P.S. after the block", "Cheers,\nMorgan Lee\nSenior Program Manager\nCall 555 0142\n", "\nP.S. The room holds 40 people.\n", false},
	{"quoted thread with a header", "Cheers,\nMorgan\n",
		"\nFrom: Lena Park\nSent: Monday, December 1, 2026\nSubject: Room\n\nCan we book the room for 38 people at $8,200?\n", false},
	{"quoted lines", "Cheers,\nMorgan\n", "\n> Can we book 38 seats?\n> The price was $8,200.\n", false},
	{"on-wrote thread", "Cheers,\nMorgan\n", "\nOn Mon, Dec 1, 2026, Lena Park wrote:\n> The room holds 38 people.\n", false},
	{"one line, then a quoted thread with a header", "Cheers, Morgan\n",
		"\nFrom: Lena Park\nSent: Monday, December 1, 2026\nSubject: Room\n\nCan we book the room for 38 people at $8,200?\n", false},
	{"one line, then quoted lines", "Cheers, Morgan\n", "\n> Can we book 38 seats?\n> The price was $8,200.\n", false},
	{"one line, then an on-wrote thread", "Cheers, Morgan\n", "\nOn Mon, Dec 1, 2026, Lena Park wrote:\n> The room holds 38 people.\n", false},
	{"one line, then a P.S.", "Cheers, Morgan\n", "\nP.S. The room holds 40 people.\n", false},
}

func TestRun_ReplySignOffShapesAreSkipped(t *testing.T) {
	body := "Hi Lena,\n\nThe pilot costs $9,900 a month and covers 26 offices.\n\n"
	src := "The pilot covers 26 offices.\n"
	want := []string{"UNSOURCED_NUMBER $9,900"}
	for _, c := range signOffShapes {
		var saved []string
		for _, l := range strings.Split(c.block, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				saved = append(saved, l)
			}
		}
		sets := map[string]*rules.Set{"B": {SignatureLines: saved}}
		if !c.noA {
			sets["A"] = &rules.Set{SignatureLines: []string{"Cheers,", "Morgan"}}
		}
		for k, set := range sets {
			for _, nl := range []string{"\n", "\r\n"} {
				if got := flagged(set, strings.ReplaceAll(body+c.block+c.after, "\n", nl), src); !reflect.DeepEqual(got, want) {
					t.Errorf("%s, saved lines %s, line ending %q: got %q, want %q", c.name, k, nl, got, want)
				}
			}
		}
	}
}

// A closing line alone on its line opens a sign-off only when what follows
// it is the sign-off itself (the name or saved lines, a short block) and then
// nothing, a P.S., or quoted text. Body text after it means it is not one,
// and every check still reads that text.
func TestRun_ClosingLineWithBodyAfterItDoesNotCut(t *testing.T) {
	src := "The pilot covers 26 offices.\n"
	for name, c := range map[string]struct {
		draft string
		want  []string
	}{
		"sample message in a document, then a Risks heading": {"**Launch comms plan**\nMorgan Lee, Ops planning\n\nThe sample announcement reads:\n\n" +
			"Hi team,\n\nThe pilot covers 26 offices.\n\nCheers,\nMorgan\n\n## Risks\n\nThe setup costs $7,700 and covers 41 visits.\n",
			[]string{"UNSOURCED_NUMBER $7,700", "UNSOURCED_NUMBER 41"}},
		"sample message in a document, then a short plain section": {"**Launch comms plan**\nMorgan Lee, Ops planning\n\nThe sample announcement reads:\n\n" +
			"Hi team,\n\nCheers,\nMorgan\n\nRisks\n\nThe setup costs $7,700.\n",
			[]string{"UNSOURCED_NUMBER $7,700."}},
		"sample message in a document, then a long list with no full stops": {"**Launch comms plan**\nMorgan Lee, Ops planning\n\nThe sample announcement reads:\n\n" +
			"Hi team,\n\nCheers,\nMorgan\n\n- setup cost $7,700\n- 41 visits\n- two hubs\n- three vendors\n- one pilot\n- six weeks\n",
			[]string{"UNSOURCED_NUMBER $7,700", "UNSOURCED_NUMBER 41"}},
		"a lone Thanks! opens a reply's body": {"Hi Lena,\n\nThanks!\nOne question: does the setup cost of $7,700 cover all 41 visits?\n\nThanks!\nMorgan\n",
			[]string{"UNSOURCED_NUMBER $7,700", "UNSOURCED_NUMBER 41"}},
		"a lone Thanks! then a short line with no full stop": {"Hi Lena,\n\nThanks!\nI will send the $9,900 file tomorrow\n\nThanks!\nMorgan\n",
			[]string{"UNSOURCED_NUMBER $9,900"}},
		"a lone Thanks! then a short question": {"Hi Lena,\n\nThanks!\n\nCan we book 38 seats at $8,200?\n\nThanks!\nMorgan\n",
			[]string{"UNSOURCED_NUMBER 38", "UNSOURCED_NUMBER $8,200"}},
		"the writer's text after a quoted note": {"Hi Lena,\n\nHere is the note I will send Tomas:\n\nCheers,\nMorgan\n\n" +
			"The setup costs $7,700 and covers 41 visits.\n\nCheers,\nMorgan\n",
			[]string{"UNSOURCED_NUMBER $7,700", "UNSOURCED_NUMBER 41"}},
	} {
		set := &rules.Set{SignatureLines: []string{"Cheers,", "Thanks!", "Morgan"}, KnownNames: []string{"Morgan"}}
		if got := flagged(set, c.draft, src); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// A document has a byline, not a sign-off. For a draft whose kind is
// document (Set.Document), only an ending made entirely of the person's saved
// signature lines is skipped, so a sample email, a quote or a list inside the
// document never hides what follows it. A reply, a message or a check with
// no kind keeps the sign-off rule above.
func TestRun_DocumentSkipsOnlyAnEndingOfSavedLines(t *testing.T) {
	src := "The pilot covers 26 offices.\n"
	doc := "**Launch comms plan**\nMorgan Lee, Ops planning\n\n"
	sample1 := "**Email 1**\nSubject: Week one\n\nHi team,\n\nThe pilot covers 26 offices.\n\nCheers,\nMorgan\n\n"
	for name, c := range map[string]struct {
		draft string
		want  []string
	}{
		"a second sample email under its own Subject line": {doc + sample1 +
			"**Email 2**\nSubject: Week two\n\nHi team,\n\nThe setup costs $7,700 and covers 41 visits.\n\nCheers,\nMorgan\n\n## Risks\n\nThe vendor may slip 12 weeks.\n",
			[]string{"UNSOURCED_NUMBER $7,700", "UNSOURCED_NUMBER 41", "UNSOURCED_NUMBER 12"}},
		"a sample email, then a quoted note": {doc + sample1 +
			"> Note: the vendor confirmed 41 visits at $7,700.\n\n## Risks\n\nThe vendor may slip 12 weeks.\n",
			[]string{"UNSOURCED_NUMBER 41", "UNSOURCED_NUMBER $7,700.", "UNSOURCED_NUMBER 12"}},
		"a sample email, then a short list at the end": {doc + sample1 +
			"Open items\n- 41 visits at $7,700\n- 12 weeks of slip\n",
			[]string{"UNSOURCED_NUMBER 41", "UNSOURCED_NUMBER $7,700", "UNSOURCED_NUMBER 12"}},
		"a document ending in the saved signature lines": {doc + "The pilot costs $9,900 a month.\n\nCheers,\nMorgan\n",
			[]string{"UNSOURCED_NUMBER $9,900"}},
		"a document ending in saved lines of any length": {doc + "The pilot costs $9,900 a month.\n\nCheers,\nMorgan\n\nMorgan Lee\nSenior Program Manager\nWest Region Operations, Suite 41, call 555 0142\n",
			[]string{"UNSOURCED_NUMBER $9,900"}},
	} {
		set := &rules.Set{Document: true, KnownNames: []string{"Morgan"},
			SignatureLines: []string{"Cheers,", "Morgan", "Morgan Lee", "Senior Program Manager", "West Region Operations, Suite 41, call 555 0142"}}
		if got := flagged(set, c.draft, src); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// Pins a known limit of the reply rule (not a goal): a reply that quotes a
// draft note signed "Cheers, / Morgan" and then adds one short line with no
// full stop has that line read as part of the sign-off, so nothing in it is
// checked.
func TestRun_ReplyRulePinsShortUnpunctuatedLineAfterAQuotedNote(t *testing.T) {
	draft := "Hi Lena,\n\nHere is the note I will send Tomas:\n\nCheers,\nMorgan\n\nok to send? $7,700 for 41 visits\n"
	set := &rules.Set{SignatureLines: []string{"Cheers,", "Morgan"}, KnownNames: []string{"Morgan"}}
	if got := flagged(set, draft, "The pilot covers 26 offices.\n"); len(got) != 0 {
		t.Errorf("the reply rule's behaviour changed (update the notes): got %q", got)
	}
	set.Document = true
	if got := flagged(set, draft, "The pilot covers 26 offices.\n"); len(got) != 2 {
		t.Errorf("as a document the same text must be read to the end: got %q", got)
	}
}
