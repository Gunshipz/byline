package draftcheck

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	bembed "byline/embed"
	"byline/internal/paths"
	"byline/internal/rules"
	"byline/internal/textutil"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "byline-draftcheck")
	if err != nil {
		panic(err)
	}
	os.Setenv("BYLINE_HOME", dir)
	os.Exit(m.Run())
}

func caseByName(name string) SelftestCase {
	for _, c := range SelftestCases() {
		if c.Name == name {
			return c
		}
	}
	panic(name)
}
func specJSON(c SelftestCase) []byte { b, _ := json.Marshal(c.Spec); return b }
func readReceipt(t *testing.T, p string) (Receipt, string) {
	b, err := os.ReadFile(p)
	var r Receipt
	if err != nil || json.Unmarshal(b, &r) != nil {
		t.Fatal(p, err)
	}
	return r, string(b)
}

func TestContentWords(t *testing.T) {
	got := ContentWords("The budget sheet Priya revised is already finalized, and I'd say it's 12,000 dollars under.")
	if !reflect.DeepEqual(got, []string{"budget", "sheet", "priya", "revised", "already", "finalized", "i'd", "say", "it's", "000", "dollars"}) {
		t.Fatal(got)
	}
}

// Round 3 change 3: a kill-list entry of one or two content words (a cut
// name on its own) fails any paragraph holding all of them, instead of
// being skipped for falling short of the sliding window's 3-word floor.
// An entry of only stop words has no content words and stays skipped, or
// it would fail every paragraph.
func TestCheckKillList_ShortEntryFailsOnNameAlone(t *testing.T) {
	paras := []string{"The options table lists Stonegate and Foxglove, with pricing for each."}
	if fails := checkKillList(paras, []string{"Foxglove"}); len(fails) != 1 || fails[0].paragraph != 1 || fails[0].item != "Foxglove" {
		t.Fatal(fails)
	}
	if fails := checkKillList(paras, []string{"the and"}); len(fails) != 0 {
		t.Fatal(fails)
	}
}

func TestSelftest_ElevenCasesPass(t *testing.T) {
	var b bytes.Buffer
	if code := Selftest(&b); code != 0 || !strings.HasSuffix(b.String(), "\nselftest: 11 passed, 0 failed\n\n") || len(SelftestCases()) != 11 {
		t.Fatal(b.String())
	}
}

// Values from today's draftcheck.mjs on the same fixtures, 2026-11-10.
func TestCheck_CleanAndRevived(t *testing.T) {
	c := caseByName("clean draft passes")
	r := check(c.Draft, c.Spec)
	names := []string{"cut content did not return", "within word budget (350)", "reader questions declared (2-6)",
		"sections map 1:1 to reader questions", "no persuasion architecture (intent: inform)", "ends on a finished sentence", "long sentences"}
	for i, ch := range r.Checks {
		if ch.Name != names[i] || !ch.Pass {
			t.Fatal(i, ch)
		}
	}
	if !r.Pass || r.Words != 64 || r.Checks[3].Detail[0] != "3 section(s), all declared: Why it's realistic / Planning time / What it costs the team" {
		t.Fatal(r.Words, r.Checks[3].Detail)
	}
	rv := caseByName("catches reworded killed content")
	k := check(rv.Draft, rv.Spec).Checks[0]
	if k.Pass || k.Detail[0] != `para 7 revives "the venue discount Priya already locked in for the team offsite" (matched venue, discount, priya, already, locked, team, offsite)`+
		"\n      > Some of it we get for nothing. The venue discount Priya already locked in for the team offsite is already conf" {
		t.Fatal(k.Detail)
	}
}

func TestCheck_SpecEdges(t *testing.T) {
	c := caseByName("clean draft passes")
	s := c.Spec
	s.SectionMap = nil
	if d := check(c.Draft, s).Checks[3].Detail[0]; d != "spec has no sectionMap; declare which question each section answers, or set it to {} for a short unsectioned message" {
		t.Fatal(d)
	}
	s = c.Spec
	s.Budget = 0
	if ch := check(c.Draft, s).Checks[1]; ch.Name != "within word budget (Infinity)" || !ch.Pass {
		t.Fatal(ch)
	}
}

// Review fix round 1: Node's answered Set matches exact sectionMap values,
// so a non-integer index like 2.5 answers no declared question (1, 2 or
// 3), not question 2 by truncation.
func TestCheck_SectionMapNonIntegerIndexNotTruncated(t *testing.T) {
	spec := Spec{
		Questions:  []string{"q1", "q2", "q3"},
		SectionMap: &rules.Object{{Key: "Effort", Value: json.RawMessage("2.5")}},
	}
	text := "**Effort**\n\nSome body text here that is long enough to read as a paragraph.\n"
	got := check(text, spec).Checks[3].Detail
	want := []string{
		`question 1 ("q1") has no section answering it`,
		`question 2 ("q2") has no section answering it`,
		`question 3 ("q3") has no section answering it`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestRun_WritesReceiptOnPassOnly(t *testing.T) {
	t.Setenv("BYLINE_HOME", t.TempDir())
	c := caseByName("clean draft passes")
	r, err := Run(c.Draft, specJSON(c))
	rec, raw := readReceipt(t, r.Receipt)
	if err != nil || !r.Pass || filepath.Dir(r.Receipt) != paths.ReceiptsDir() || !reflect.DeepEqual(rec.Words, textutil.ReceiptWords(r.Text)) || rec.Format != ReceiptFormat ||
		rec.Draft != "" || !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$`).MatchString(rec.At) || !strings.HasPrefix(raw, `{"format":2,`) {
		t.Fatal(err, raw)
	}
	fat := caseByName("catches over budget")
	if r, err := Run(fat.Draft, specJSON(fat)); err != nil || r.Pass || r.Receipt != "" {
		t.Fatal(err, r.Receipt)
	}
	if files, _ := os.ReadDir(paths.ReceiptsDir()); len(files) != 1 {
		t.Fatal(len(files))
	}
	if _, err := Run(c.Draft, []byte("{")); err == nil {
		t.Fatal("bad spec accepted")
	}
}

// Review Focus 3 in the master plan.
func TestDraftcheck_CRLFDraftMatchesLF(t *testing.T) {
	t.Setenv("BYLINE_HOME", t.TempDir())
	c := caseByName("clean draft passes")
	lf, err1 := Run(c.Draft, specJSON(c))
	crlf, err2 := Run(strings.ReplaceAll(c.Draft, "\n", "\r\n"), specJSON(c))
	if err1 != nil || err2 != nil || !lf.Pass || !crlf.Pass {
		t.Fatal(err1, err2)
	}
	r1, _ := readReceipt(t, lf.Receipt)
	r2, _ := readReceipt(t, crlf.Receipt)
	lf.Receipt, crlf.Receipt = "", ""
	if !reflect.DeepEqual(lf, crlf) || !reflect.DeepEqual(r1.Words, r2.Words) || len(r1.Words) == 0 {
		t.Fatalf("CRLF differs:\n%+v\n%+v", lf, crlf)
	}
}

// Gate finding M2: a UTF-8 BOM in spec.json (PowerShell's -Encoding UTF8
// writes one) must not be treated as a broken file.
func TestDraftcheckCLI_SpecWithLeadingBOMStillWorks(t *testing.T) {
	t.Setenv("BYLINE_HOME", t.TempDir())
	dir := t.TempDir()
	draft := filepath.Join(dir, "draft.txt")
	spec := filepath.Join(dir, "spec.json")
	os.WriteFile(draft, []byte("Just a short note.\n"), 0o600)
	bom := append([]byte("\xef\xbb\xbf"), []byte(`{"reader":"Jordan","intent":"inform","questions":[],"budget":350,"sectionMap":{},"killList":[]}`)...)
	os.WriteFile(spec, bom, 0o600)

	var o, e bytes.Buffer
	if code := RunCLI([]string{draft, spec}, &o, &e); code == 2 {
		t.Fatalf("exit 2 on a spec with a leading BOM: %s / %s", o.String(), e.String())
	}
}

// Gate finding M3: Node's loosely typed JS accepted a numeric string for
// "budget" and treated an empty array "sectionMap" like {}; Go's strict
// struct unmarshal rejected both. A real type error on either field, or any
// other field, now gets a plain message naming the field instead of Go's
// raw JSON error.
func TestSpecUnmarshalJSON_LooseTypes(t *testing.T) {
	var s Spec
	if err := json.Unmarshal([]byte(`{"budget":"350","questions":[],"killList":[]}`), &s); err != nil || s.Budget != 350 {
		t.Fatalf("numeric string budget: %v %v", err, s.Budget)
	}

	s = Spec{}
	if err := json.Unmarshal([]byte(`{"sectionMap":[],"questions":[],"killList":[]}`), &s); err != nil || s.SectionMap == nil || len(*s.SectionMap) != 0 {
		t.Fatalf("empty-array sectionMap: %v %v", err, s.SectionMap)
	}

	s = Spec{}
	err := json.Unmarshal([]byte(`{"budget":"not a number","questions":[],"killList":[]}`), &s)
	if err == nil || !strings.Contains(err.Error(), "budget") || strings.Contains(err.Error(), "json:") || strings.Contains(err.Error(), "cannot unmarshal") {
		t.Fatalf("bad budget string should give a plain message naming the field: %v", err)
	}

	s = Spec{}
	err = json.Unmarshal([]byte(`{"sectionMap":[1,2],"questions":[],"killList":[]}`), &s)
	if err == nil || !strings.Contains(err.Error(), "sectionMap") || strings.Contains(err.Error(), "json:") {
		t.Fatalf("non-empty array sectionMap should give a plain message naming the field: %v", err)
	}

	s = Spec{}
	err = json.Unmarshal([]byte(`{"reader":5,"questions":[],"killList":[]}`), &s)
	if err == nil || !strings.Contains(err.Error(), "reader") || strings.Contains(err.Error(), "json:") || strings.Contains(err.Error(), "cannot unmarshal") {
		t.Fatalf("a bad reader type should give a plain message naming the field, not a raw Go error: %v", err)
	}
}

// Same end-to-end case as the review's own proof: Node accepted both, Go
// exited 2.
func TestDraftcheckCLI_LooseSpecTypesMatchNode(t *testing.T) {
	t.Setenv("BYLINE_HOME", t.TempDir())
	dir := t.TempDir()
	draft := filepath.Join(dir, "draft.txt")
	os.WriteFile(draft, []byte("Just a short note.\n"), 0o600)

	budgetSpec := filepath.Join(dir, "budget.json")
	os.WriteFile(budgetSpec, []byte(`{"reader":"Jordan","intent":"inform","questions":[],"budget":"350","sectionMap":{},"killList":[]}`), 0o600)
	var o, e bytes.Buffer
	if code := RunCLI([]string{draft, budgetSpec}, &o, &e); code == 2 {
		t.Fatalf("exit 2 on a numeric-string budget: %s / %s", o.String(), e.String())
	}

	arraySpec := filepath.Join(dir, "array.json")
	os.WriteFile(arraySpec, []byte(`{"reader":"Jordan","intent":"inform","questions":[],"budget":350,"sectionMap":[],"killList":[]}`), 0o600)
	o.Reset()
	e.Reset()
	if code := RunCLI([]string{draft, arraySpec}, &o, &e); code == 2 {
		t.Fatalf("exit 2 on sectionMap:[]: %s / %s", o.String(), e.String())
	}
}

// Gate finding M10: "--selftest" only triggers selftest mode when it's the
// sole argument; with a trailing argument it's treated as a draft path
// (and fails plainly, since no file named "--selftest" exists), not run as
// selftest.
func TestDraftcheckCLI_SelftestOnlyWhenSoleArg(t *testing.T) {
	t.Setenv("BYLINE_HOME", t.TempDir())
	var o, e bytes.Buffer
	code := RunCLI([]string{"--selftest", "x"}, &o, &e)
	if strings.Contains(o.String(), "selftest:") {
		t.Fatalf("treated --selftest as selftest mode with a trailing arg: %s", o.String())
	}
	if code != 2 {
		t.Fatalf("exit %d, want 2 (no file named --selftest): %s / %s", code, o.String(), e.String())
	}
}

func TestDraftcheckCLI(t *testing.T) {
	t.Setenv("BYLINE_HOME", t.TempDir())
	d, s := "../../testdata/draftcheck/pass_draft.txt", "../../testdata/draftcheck/pass_spec.json"
	var o, e bytes.Buffer
	if code := RunCLI([]string{d, s}, &o, &e); code != 0 || !regexp.MustCompile(`\nall checks passed — receipt \d+-\d{6}\.json\n\n$`).MatchString(o.String()) {
		t.Fatal(code, o.String())
	}
	files, _ := os.ReadDir(paths.ReceiptsDir())
	if rec, _ := readReceipt(t, filepath.Join(paths.ReceiptsDir(), files[0].Name())); rec.Draft != d || rec.Spec != s {
		t.Fatal(rec)
	}
	o.Reset()
	if code := RunCLI([]string{d, "../../testdata/draftcheck/fail_spec.json"}, &o, &e); code != 1 ||
		!strings.HasSuffix(o.String(), "\n1 FAILED — do not show this to the user yet\n\n") || !strings.Contains(o.String(), "within word budget (20)") {
		t.Fatal(code, o.String())
	}
	if code := RunCLI([]string{d}, &o, &e); code != 2 {
		t.Fatal(code)
	}
}

// TestRender_MarksAdvisoryLinesAsAdvice: a hard check prints PASS or FAIL;
// an advisory check prints PASS when clean, ADVICE (never FAIL) when it
// found something, since an advisory finding never fails the result.
func TestRender_MarksAdvisoryLinesAsAdvice(t *testing.T) {
	r := Result{Pass: false, Checks: []Check{
		{Name: "a hard check that passes", Pass: true},
		{Name: "a hard check that fails", Pass: false},
		{Name: "an advisory check that is clean", Pass: true, Advisory: true},
		{Name: "an advisory check that found something", Pass: false, Advisory: true},
	}}
	var b bytes.Buffer
	Render(&b, "draft.txt", r)
	out := b.String()
	for _, line := range []string{
		"PASS  a hard check that passes",
		"FAIL  a hard check that fails",
		"PASS  an advisory check that is clean",
		"ADVICE  an advisory check that found something",
	} {
		if !strings.Contains(out, line) {
			t.Fatalf("missing %q in:\n%s", line, out)
		}
	}
	if strings.Contains(out, "FAIL  an advisory") {
		t.Fatal("an advisory finding must never render as FAIL")
	}
}

// Round 5 change 2: give the reader's decision one sentence, right after
// the lead.

func TestDecisionCheck_NoDecisionDeclaredPasses(t *testing.T) {
	c := decisionCheck("Hi Dana, thanks for the update.", "")
	if !c.Pass || c.Advisory || c.Detail[0] != "no decision declared" {
		t.Fatal(c)
	}
}

func TestDecisionCheck_UnansweredFailsHard(t *testing.T) {
	draft := "Hi Dana, thanks for the update. I'll see you at the team meeting on Thursday."
	c := decisionCheck(draft, "whether to book the temps before Friday")
	if c.Pass || c.Advisory {
		t.Fatal(c)
	}
	if !strings.Contains(c.Detail[0], "no sentence answers the decision") {
		t.Fatal(c.Detail)
	}
}

func TestDecisionCheck_CleanEarlyAnswerPasses(t *testing.T) {
	draft := "Hi Dana, I'd book the temps before Friday rather than wait on the final headcount. Finance signed off on the budget already."
	c := decisionCheck(draft, "whether to book the temps before Friday")
	if !c.Pass || c.Advisory {
		t.Fatal(c)
	}
}

func TestDecisionCheck_ConditionalSentenceIsAdvisory(t *testing.T) {
	for _, word := range decisionConditionalWords {
		draft := "Hi Dana, I'd book the temps before Friday " + word + " headcount firms up."
		c := decisionCheck(draft, "whether to book the temps before Friday")
		if c.Pass || !c.Advisory {
			t.Fatalf("%q: %+v", word, c)
		}
	}
}

func TestDecisionCheck_LateSentenceIsAdvisory(t *testing.T) {
	filler := strings.Repeat("Filler words keep going along here. ", 30)
	draft := filler + "I'd book the temps before Friday rather than wait on the headcount."
	c := decisionCheck(draft, "whether to book the temps before Friday")
	if c.Pass || !c.Advisory || !strings.Contains(c.Detail[0], "not right after the lead") {
		t.Fatal(c)
	}
}

func TestCheckReply_IncludesDecisionCheck(t *testing.T) {
	spec := Spec{Reader: "Dana", Questions: []string{"is the badge printing manual or automated"},
		Decision: "whether to book the temps before Friday", Kind: "reply"}
	draft := "Hi Dana, it's manual for now. I'd book the temps before Friday rather than wait on the headcount."
	r := checkReply(draft, spec)
	if c := checkNamed(t, r, "decision given its own sentence"); !c.Pass {
		t.Fatal(c)
	}
}

func TestCheckMessage_DecisionCheckOnlyWithoutSectionMap(t *testing.T) {
	spec := caseByName("clean draft passes").Spec // has a full sectionMap
	spec.Decision = "whether to book the temps before Friday"
	r := checkMessage(caseByName("clean draft passes").Draft, spec)
	for _, c := range r.Checks {
		if c.Name == "decision given its own sentence" {
			t.Fatalf("sectioned message should not run decisionCheck: %+v", c)
		}
	}

	spec.SectionMap = &rules.Object{}
	draft := "Hi Dana, I'd book the temps before Friday rather than wait on the headcount."
	r = checkMessage(draft, spec)
	if c := checkNamed(t, r, "decision given its own sentence"); !c.Pass {
		t.Fatal(c)
	}
}

// Round 5 change 2 drops "hold off" from hedgeWords: it's the person's
// call on the decision, not a softener on a settled answer.
func TestAnswersStatedPlainlyCheck_HoldOffNoLongerHedge(t *testing.T) {
	c := answersStatedPlainlyCheck("Let's hold off on the venue for now.", []string{"venue"})
	if !c.Pass {
		t.Fatal(c)
	}
}

// The example SKILL.md gives for a call that waits on a missing figure
// (voice-causes.md, theme 4) has to get past the decision and plain-answer
// checks untouched, or the rule teaches a sentence the checks then mark as
// hedged. It's read out of the shipped skill text so the two can't drift.
func TestSkillMissingFigureExample_PassesDecisionAndHedgeChecks(t *testing.T) {
	data, err := fs.ReadFile(bembed.Files, "skills/byline/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`never in a sentence of its own \("([^"]+)"\)`).FindSubmatch(data)
	if m == nil {
		t.Fatal("SKILL.md has no quoted example after \"never in a sentence of its own\"")
	}
	draft := "Hi Dana, " + string(m[1]) + "."
	decision := "whether to stay with the current caterer"
	if c := decisionCheck(draft, decision); !c.Pass || c.Advisory {
		t.Fatalf("decision check flags the SKILL.md example: %+v", c)
	}
	if c := answersStatedPlainlyCheck(draft, []string{decision}); !c.Pass {
		t.Fatalf("plain-answer check flags the SKILL.md example: %+v", c)
	}
}

func TestSpecUnmarshalJSON_Decision(t *testing.T) {
	var s Spec
	if err := json.Unmarshal([]byte(`{"decision":"whether to book the temps before Friday","questions":[],"killList":[]}`), &s); err != nil ||
		s.Decision != "whether to book the temps before Friday" {
		t.Fatalf("decision not decoded: %v %q", err, s.Decision)
	}
}
