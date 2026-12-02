package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"byline/internal/factlint"
	"byline/internal/gate"
	"byline/internal/lint"
	"byline/internal/paths"
	"byline/internal/version"
	"byline/internal/voice"
)

func TestStatus_FreshFolder(t *testing.T) {
	home := setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_status", map[string]any{})
	if isErr {
		t.Fatal()
	}
	want(t, out["version"], version.Version())
	want(t, out["voice_folder"], home)
	want(t, out["setup_done"], false)
	want(t, out["files"], map[string]any{"brief": true, "profile": true, "exemplars": true, "real_voice": false})
	want(t, out["problems"], []any{})
	want(t, out["update_notice"], nil)
	if !strings.HasPrefix(out["brief_stamp"].(string), "<!-- byline "+version.Version()+" |") {
		t.Fatal(out["brief_stamp"])
	}
}

func TestStatus_ReportsUnreadablePersonalRules(t *testing.T) {
	setupHome(t)
	writeFile(t, paths.MyRulesPath(), "{not json")
	out, _, _ := callTool(t, NewServer(), "byline_status", map[string]any{})
	assertOneContains(t, toStrings(out["problems"]), "can't read your personal rules")
}

// Gate finding M2: a newer-format settings.json must be reported as a
// settings problem, never with the personal-rules sentence (which names
// the wrong file and the wrong fix).
func TestStatus_NewerFormatSettingsIsReportedAsASettingsProblem(t *testing.T) {
	setupHome(t)
	writeFile(t, paths.SettingsPath(), `{"format":2}`)
	out, _, _ := callTool(t, NewServer(), "byline_status", map[string]any{})
	problems := toStrings(out["problems"])
	assertOneContains(t, problems, "settings")
	for _, p := range problems {
		if strings.Contains(p, "personal rules") {
			t.Fatalf("settings problem used the personal-rules sentence: %q", p)
		}
	}
}

// Gate finding M3: status must re-check the files on each call, not keep
// replaying the server's start-time error forever once the person fixes
// the file.
func TestStatus_StopsReportingAProblemOnceTheFileIsFixed(t *testing.T) {
	setupHome(t)
	s := NewServer()
	writeFile(t, paths.MyRulesPath(), "{not json")
	first, _, _ := callTool(t, s, "byline_status", map[string]any{}) // triggers start, capturing the broken file
	assertOneContains(t, toStrings(first["problems"]), "can't read your personal rules")

	writeFile(t, paths.MyRulesPath(), `{"format":1}`) // fixed; same server, start never re-runs
	second, _, _ := callTool(t, s, "byline_status", map[string]any{})
	want(t, second["problems"], []any{})
}

// TestLintTool_BrokenPersonalRulesFallsBackWithWarning covers the gate
// finding that mcp's currentRules duplicated the CLI's loadSet: a broken
// my-rules.json must not stop a checker tool outright, the way it
// already doesn't stop the CLI. The tool puts the one plain warning in
// its own result, never on stderr (that belongs to the MCP transport).
func TestLintTool_BrokenPersonalRulesFallsBackWithWarning(t *testing.T) {
	setupHome(t)
	writeFile(t, paths.MyRulesPath(), "{not json")
	out, isErr, _ := callTool(t, NewServer(), "byline_lint", map[string]any{"text": "Plain words."})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["clean"], true)
	want(t, out["warning"], "my-rules.json isn't valid; using core rules only")
}

func TestBrief_ReturnsTheThreeFiles(t *testing.T) {
	setupHome(t)
	out, _, _ := callTool(t, NewServer(), "byline_brief", map[string]any{})
	want(t, out["brief"], readFile(t, paths.BriefPath()))
	want(t, out["profile"], readFile(t, paths.ProfilePath()))
	want(t, out["exemplars"], readFile(t, paths.ExemplarsPath()))
	// Gate finding M6: byline_brief's result is missing a paths object.
	want(t, out["paths"], map[string]any{
		"brief":     paths.BriefPath(),
		"profile":   paths.ProfilePath(),
		"exemplars": paths.ExemplarsPath(),
	})
}

func TestBrief_MissingFileIsAPlainError(t *testing.T) {
	setupHome(t)
	s := NewServer()
	callTool(t, s, "byline_status", map[string]any{}) // start has run; deleting now is a mid-session loss
	os.Remove(paths.BriefPath())
	_, isErr, text := callTool(t, s, "byline_brief", map[string]any{})
	if !isErr || text != "Byline's brief file is missing from "+paths.BriefPath()+". Quit and reopen the app so Byline can rebuild it." {
		t.Fatalf("%q", text)
	}
}

func TestLintTool_MatchesLintPackage(t *testing.T) {
	setupHome(t)
	r := firstCoreStringRule(t) // first non-retired core rule with strings
	text := "We will " + r.Strings[0] + " today."
	out, _, _ := callTool(t, NewServer(), "byline_lint", map[string]any{"text": text})
	set, _, _ := currentRules()
	want(t, out["clean"], false)
	want(t, out["violations"], jsonRoundTrip(t, lint.Run(set, text)))
	clean, _, _ := callTool(t, NewServer(), "byline_lint", map[string]any{"text": "Plain words."})
	want(t, clean["clean"], true)
	want(t, clean["violations"], []any{})
}

func TestFactlintTool_MatchesFactlintPackage(t *testing.T) {
	setupHome(t)
	d, s := "Costs rose 40% in Q3.", "Costs rose 4% in Q3."
	out, _, _ := callTool(t, NewServer(), "byline_factlint", map[string]any{"draft": d, "source": s})
	set, _, _ := currentRules()
	want(t, out["flags"], jsonRoundTrip(t, factlint.Run(set, d, s)))
	want(t, out["clean"], len(factlint.Run(set, d, s)) == 0)
}

func TestDraftcheckTool_ReceiptOnlyOnPass(t *testing.T) {
	setupHome(t)
	s := NewServer()
	out, _, _ := callTool(t, s, "byline_draftcheck", map[string]any{"draft": testdata(t, "draftcheck/pass_draft.txt"), "spec": jsonObj(t, testdata(t, "draftcheck/fail_spec.json"))})
	want(t, out["pass"], false)
	want(t, out["receipt_written"], false)
	want(t, len(glob(t, filepath.Join(paths.ReceiptsDir(), "*"))), 0)
	out, _, _ = callTool(t, s, "byline_draftcheck", map[string]any{"draft": testdata(t, "draftcheck/pass_draft.txt"), "spec": jsonObj(t, testdata(t, "draftcheck/pass_spec.json"))})
	want(t, out["pass"], true)
	want(t, out["receipt_written"], true)
	want(t, len(glob(t, filepath.Join(paths.ReceiptsDir(), "*"))), 1)
}

func TestVoicecheckTool_MatchesVoicePackage(t *testing.T) {
	setupHome(t)
	writeFile(t, paths.MyRulesPath(), `{"format":1,"voice_target":{"baseline":{
		"contraction_rate":{"lo":0,"hi":6.0},
		"first_person_rate":{"lo":2.9,"hi":10.5},
		"sent_len_mean":{"lo":12,"hi":24},
		"sent_len_cv":{"lo":0.35,"hi":0.85},
		"second_person_rate":{"lo":0.9,"hi":7.0},
		"comma_chain_rate":{"lo":0,"hi":0.45}
	}}}`)
	set, _, _ := currentRules()
	text := "Thanks. I'll send the numbers by Friday."
	out, _, _ := callTool(t, NewServer(), "byline_voicecheck", map[string]any{"text": text})
	want(t, out, jsonRoundTrip(t, voice.Score(set, text)))
}

// TestVoicecheckTool_NotMeasuredIsPlainSentence covers I3 for the MCP
// voice tool: a templates-only voice folder (setup never run, so
// voice_target carries no baseline) must come back as one plain sentence,
// never a score of zeros.
func TestVoicecheckTool_NotMeasuredIsPlainSentence(t *testing.T) {
	setupHome(t) // templates-only: my-rules.json's voice_target is {}
	set, _, _ := currentRules()
	if !voice.Score(set, "Thanks. I'll send the numbers by Friday.").NotMeasured {
		t.Fatal("test setup assumption failed: templates-only should be NotMeasured")
	}
	out, isErr, _ := callTool(t, NewServer(), "byline_voicecheck", map[string]any{"text": "Thanks. I'll send the numbers by Friday."})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["not_measured"], true)
	want(t, out["message"], "Byline hasn't measured this person's voice yet; setup does that.")
	if _, has := out["voice_score"]; has {
		t.Fatalf("zeros presented as a score: %v", out)
	}
}

// TestReadCappedFile_PlainEnglishErrors covers byline_check's draft_path
// and source_paths reading: a missing, non-regular, oversized or
// non-UTF-8 file each give one plain sentence naming the path, and an
// ordinary file reads back unchanged.
func TestReadCappedFile_PlainEnglishErrors(t *testing.T) {
	dir := t.TempDir()

	if _, err := readCappedFile(filepath.Join(dir, "missing.txt")); err == nil || !strings.Contains(err.Error(), "doesn't exist") {
		t.Fatalf("%v", err)
	}
	if _, err := readCappedFile(dir); err == nil || !strings.Contains(err.Error(), "isn't a regular file") {
		t.Fatalf("%v", err)
	}

	big := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(big, make([]byte, MaxMessageBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readCappedFile(big); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("%v", err)
	}

	bad := filepath.Join(dir, "bad.txt")
	if err := os.WriteFile(bad, []byte{0xff, 0xfe, 0x00}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readCappedFile(bad); err == nil || !strings.Contains(err.Error(), "valid UTF-8") {
		t.Fatalf("%v", err)
	}

	// Review finding (release 1.1.0): a hidden/bidi character must
	// be rejected reading a file, the same as checkStringsIn already
	// rejects one in an inline string argument.
	hidden := filepath.Join(dir, "hidden.txt")
	writeFile(t, hidden, "Plain words‮hidden‬.")
	if _, err := readCappedFile(hidden); err == nil || !strings.Contains(err.Error(), "hidden character") {
		t.Fatalf("%v", err)
	}

	good := filepath.Join(dir, "good.txt")
	writeFile(t, good, "Plain words.")
	text, err := readCappedFile(good)
	if err != nil || text != "Plain words." {
		t.Fatalf("%v %q", err, text)
	}
}

// phraseWant builds byline_check's own "phrase" field the way its
// Handler does, from draft directly -- jsonRoundTrip alone would turn a
// clean (nil) []lint.Violation into JSON null instead of [], the same
// reason lintTool's own Handler converts it.
func phraseWant(t *testing.T, draft string) map[string]any {
	t.Helper()
	set, _, _ := currentRules()
	violations := lint.Run(set, draft)
	if len(violations) == 0 {
		return map[string]any{"clean": true, "violations": []any{}}
	}
	return map[string]any{"clean": false, "violations": jsonRoundTrip(t, violations)}
}

func TestCheckTool_MatchesDraftcheckTool_NoSources(t *testing.T) {
	setupHome(t)
	s := NewServer()
	draft := testdata(t, "draftcheck/pass_draft.txt")
	spec := jsonObj(t, testdata(t, "draftcheck/pass_spec.json"))
	draftPath := filepath.Join(t.TempDir(), "draft.txt")
	writeFile(t, draftPath, draft)

	dcOut, dcErr, _ := callTool(t, NewServer(), "byline_draftcheck", map[string]any{"draft": draft, "spec": spec})
	if dcErr {
		t.Fatal(dcOut)
	}

	out, isErr, _ := callTool(t, s, "byline_check", map[string]any{"draft_path": draftPath, "spec": spec})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["pass"], dcOut["pass"])
	want(t, out["receipt_written"], dcOut["receipt_written"])
	want(t, out["words"], dcOut["words"])
	want(t, out["facts"], map[string]any{"skipped": "no sources given"})
	want(t, out["phrase"], phraseWant(t, draft))
	structure, ok := out["structure"].(map[string]any)
	if !ok {
		t.Fatalf("no structure object: %v", out)
	}
	want(t, structure["pass"], dcOut["pass"])
	want(t, structure["checks"], dcOut["checks"])
}

// TestCheckTool_ReceiptWrittenOnPass is byline_draftcheck's own
// TestDraftcheckTool_ReceiptOnlyOnPass, for byline_check: a failing spec
// writes no receipt, a passing one writes exactly one.
func TestCheckTool_ReceiptWrittenOnPass(t *testing.T) {
	setupHome(t)
	s := NewServer()
	draftPath := filepath.Join(t.TempDir(), "draft.txt")
	writeFile(t, draftPath, testdata(t, "draftcheck/pass_draft.txt"))

	out, _, _ := callTool(t, s, "byline_check", map[string]any{"draft_path": draftPath, "spec": jsonObj(t, testdata(t, "draftcheck/fail_spec.json"))})
	want(t, out["pass"], false)
	want(t, out["receipt_written"], false)
	want(t, len(glob(t, filepath.Join(paths.ReceiptsDir(), "*"))), 0)

	out, _, _ = callTool(t, s, "byline_check", map[string]any{"draft_path": draftPath, "spec": jsonObj(t, testdata(t, "draftcheck/pass_spec.json"))})
	want(t, out["pass"], true)
	want(t, out["receipt_written"], true)
	want(t, len(glob(t, filepath.Join(paths.ReceiptsDir(), "*"))), 1)
}

func TestCheckTool_WithSourcePaths_RunsFactCheck(t *testing.T) {
	setupHome(t)
	dir := t.TempDir()
	draftPath := filepath.Join(dir, "draft.txt")
	writeFile(t, draftPath, "Costs rose 40% in Q3.")
	sourcePath := filepath.Join(dir, "source.txt")
	writeFile(t, sourcePath, "Costs rose 4% in Q3.")

	out, isErr, _ := callTool(t, NewServer(), "byline_check", map[string]any{
		"draft_path":   draftPath,
		"spec":         map[string]any{"reader": "Sam", "questions": []any{"q1", "q2"}, "budget": 100},
		"source_paths": []any{sourcePath},
	})
	if isErr {
		t.Fatal(out)
	}
	set, _, _ := currentRules()
	flags := factlint.Run(set, "Costs rose 40% in Q3.", "Costs rose 4% in Q3.")
	if len(flags) == 0 {
		t.Fatal("test setup assumption failed: want at least one fact flag")
	}
	want(t, out["facts"], map[string]any{"clean": false, "flags": jsonRoundTrip(t, flags)})
}

func TestCheckTool_MissingDraftFileIsPlainError(t *testing.T) {
	setupHome(t)
	_, isErr, text := callTool(t, NewServer(), "byline_check", map[string]any{
		"draft_path": filepath.Join(t.TempDir(), "missing.txt"),
		"spec":       map[string]any{"reader": "Sam"},
	})
	if !isErr || !strings.Contains(text, "doesn't exist") {
		t.Fatalf("%v %q", isErr, text)
	}
}

func TestCheckTool_MissingSourceFileIsPlainError(t *testing.T) {
	setupHome(t)
	draftPath := filepath.Join(t.TempDir(), "draft.txt")
	writeFile(t, draftPath, "Plain words.")
	_, isErr, text := callTool(t, NewServer(), "byline_check", map[string]any{
		"draft_path":   draftPath,
		"spec":         map[string]any{"reader": "Sam"},
		"source_paths": []any{filepath.Join(t.TempDir(), "missing-source.txt")},
	})
	if !isErr || !strings.Contains(text, "doesn't exist") {
		t.Fatalf("%v %q", isErr, text)
	}
}

func TestPlanCheckTool_MatchesPackagePassAndChecks(t *testing.T) {
	setupHome(t)
	spec := map[string]any{"reader": "Sam", "questions": []any{"q1", "q2"}, "budget": 100,
		"sectionMap": map[string]any{"A": 1, "B": 2}}
	out, isErr, _ := callTool(t, NewServer(), "byline_plan_check", map[string]any{"spec": spec})
	if isErr {
		t.Fatal(out)
	}
	specBytes := mustJSON(t, spec)
	pass, checks, err := runPlanCheck(specBytes)
	if err != nil {
		t.Fatal(err)
	}
	want(t, out["pass"], pass)
	want(t, out["checks"], jsonRoundTrip(t, checksToJSON(checks)))
}

func TestPlanCheckTool_UnknownKindFails(t *testing.T) {
	setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_plan_check", map[string]any{"spec": map[string]any{"kind": "poem"}})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["pass"], false)
}

// TestPlanCheckTool_DocumentUnknownGenreFails exercises the document-kind
// path at the MCP layer without naming any real genre: an unknown genre
// name fails the same way regardless of which genres this copy ships.
func TestPlanCheckTool_DocumentUnknownGenreFails(t *testing.T) {
	setupHome(t)
	out, isErr, _ := callTool(t, NewServer(), "byline_plan_check", map[string]any{"spec": map[string]any{
		"kind": "document", "genre": "not-a-real-genre-xyz", "reader": "Sam",
		"questions": []any{"q1", "q2"}, "budget": 100, "sectionMap": map[string]any{"A": 1, "B": 2},
	}})
	if isErr {
		t.Fatal(out)
	}
	want(t, out["pass"], false)
}

func TestPlanCheckTool_NeverWritesAReceipt(t *testing.T) {
	setupHome(t)
	before := len(glob(t, filepath.Join(paths.ReceiptsDir(), "*")))
	callTool(t, NewServer(), "byline_plan_check", map[string]any{"spec": map[string]any{
		"reader": "Sam", "questions": []any{"q1", "q2"}, "budget": 100, "sectionMap": map[string]any{"A": 1, "B": 2},
	}})
	want(t, len(glob(t, filepath.Join(paths.ReceiptsDir(), "*"))), before)
}

// mustJSON marshals v, failing the test on error.
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The person's own request, recorded by Byline's prompt hook (change 2),
// counts as a real source: a reader named only in that request isn't an
// invented name.
func TestCheckTool_HookRecordedRequestCountsAsASource(t *testing.T) {
	setupHome(t)
	dir := t.TempDir()
	draftPath := filepath.Join(dir, "draft.txt")
	// "write this" echoes the recorded request below, so round 5 change
	// 1's UNSOURCED_PAIRING sources the name too, not just UNSOURCED_PROPER_NOUN.
	writeFile(t, draftPath, "Avery Example asked us to write this. Costs rose 4% in Q3.")
	sourcePath := filepath.Join(dir, "source.txt")
	writeFile(t, sourcePath, "Costs rose 4% in Q3.")
	spec := map[string]any{"reader": "Sam", "questions": []any{"q1", "q2"}, "budget": 100}

	without, _, _ := callTool(t, NewServer(), "byline_check", map[string]any{
		"draft_path": draftPath, "spec": spec, "source_paths": []any{sourcePath},
	})
	if without["facts"].(map[string]any)["clean"] != false {
		t.Fatal("test setup assumption failed: the name should be flagged without the request")
	}

	gate.RecordPrompt("test-session", "Please write this for Avery Example.")

	with, isErr, _ := callTool(t, NewServer(), "byline_check", map[string]any{
		"draft_path": draftPath, "spec": spec, "source_paths": []any{sourcePath},
	})
	if isErr || with["facts"].(map[string]any)["clean"] != true {
		t.Fatal(with["facts"])
	}
}

// A claim resting only on source_text -- the model's own notes, never a
// real source -- is now flagged, tagged model_supplied, instead of
// passing clean (W3: the model's own retelling can't launder an
// unsupported claim past the fact check).
func TestCheckTool_SourceTextOnlyClaimIsFlaggedModelSupplied(t *testing.T) {
	setupHome(t)
	dir := t.TempDir()
	draftPath := filepath.Join(dir, "draft.txt")
	writeFile(t, draftPath, "The rebate will be $82 a month.")
	spec := map[string]any{"reader": "Sam", "questions": []any{"q1", "q2"}, "budget": 100}

	out, isErr, _ := callTool(t, NewServer(), "byline_check", map[string]any{
		"draft_path": draftPath, "spec": spec, "source_text": "Rebate: $82 a month.",
	})
	if isErr {
		t.Fatal(out)
	}
	facts := out["facts"].(map[string]any)
	if facts["clean"] != false {
		t.Fatal("a claim resting only on source_text must still be flagged", facts)
	}
	flags, _ := facts["flags"].([]any)
	found := false
	for _, fl := range flags {
		f := fl.(map[string]any)
		if f["val"] == "$82" && f["model_supplied"] == true {
			found = true
		}
	}
	if !found {
		t.Fatalf("want a model_supplied flag for $82, got %v", flags)
	}
}

// A figure the model's notes show as computed from other real numbers
// passes clean -- SKILL.md's "do arithmetic in a tool" rule, not a claim
// resting only on the model's say-so.
func TestCheckTool_ComputedFigureInSourceTextIsNotFlagged(t *testing.T) {
	setupHome(t)
	dir := t.TempDir()
	draftPath := filepath.Join(dir, "draft.txt")
	writeFile(t, draftPath, "The new monthly cost is $42.")
	spec := map[string]any{"reader": "Sam", "questions": []any{"q1", "q2"}, "budget": 100}

	out, isErr, _ := callTool(t, NewServer(), "byline_check", map[string]any{
		"draft_path": draftPath, "spec": spec,
		"source_text": "Computed from the tool: $124 minus the $82 rebate.",
	})
	if isErr {
		t.Fatal(out)
	}
	if facts := out["facts"].(map[string]any); facts["clean"] != true {
		t.Fatalf("a figure the model's notes show as computed from other real numbers must pass clean, got %v", facts)
	}
}

// On a document, fact findings come back as notes to review once.
func TestCheckTool_DocumentFactFindingsAreNotesOnly(t *testing.T) {
	setupHome(t)
	dir := t.TempDir()
	draftPath := filepath.Join(dir, "draft.txt")
	writeFile(t, draftPath, "Costs rose 40% in Q3.")
	sourcePath := filepath.Join(dir, "source.txt")
	writeFile(t, sourcePath, "Costs rose 4% in Q3.")
	for _, kind := range []string{"document", "message"} {
		spec := map[string]any{"kind": kind, "reader": "Sam", "questions": []any{"q1", "q2"}, "budget": 100}
		out, _, _ := callTool(t, NewServer(), "byline_check", map[string]any{
			"draft_path": draftPath, "spec": spec, "source_paths": []any{sourcePath},
		})
		_, notes := out["facts"].(map[string]any)["notes_only"]
		if notes != (kind == "document") {
			t.Fatalf("kind %s: notes_only present = %v", kind, notes)
		}
	}
}
