package factlint

import (
	"bytes"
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
