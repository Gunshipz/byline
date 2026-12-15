package gate

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"byline/internal/paths"
	"byline/internal/state"
)

func TestNeedsStructureCheck(t *testing.T) {
	s := state.Settings{SendTools: state.DefaultSendTools, ExemptChannels: []string{bot}}
	const draft, slack = toolDraftOps, toolSlackPost
	for _, c := range []struct {
		tool string
		in   map[string]any
		want bool
	}{
		{draft, map[string]any{"operation": "get"}, false},
		{draft, map[string]any{"operation": "create", "body": "x"}, true},
		{draft, map[string]any{"operation": "update", "bodyFilePath": "/x"}, true},
		{draft, map[string]any{"operation": "create"}, false},
		{draft, map[string]any{"operation": "create", "send": true}, true},
		{draft, map[string]any{"operation": "create", "send": "true"}, false},
		{draft, map[string]any{"operation": "delete", "body": "x"}, false},
		{slack, map[string]any{"channel": bot}, false},
		{slack, map[string]any{"channelId": bot}, false},
		{slack, map[string]any{"channel_id": bot}, false},
		{slack, map[string]any{"channelId": person, "channel": bot}, true},
		{slack, map[string]any{"channelId": bot, "channel_id": person}, true},
	} {
		if got := needsStructureCheck(c.tool, c.in, s); got != c.want {
			t.Errorf("%s %v: got %v, want %v", c.tool, c.in, got, c.want)
		}
	}
	// Every other default send tool needs a check on any call.
	for _, tool := range state.DefaultSendTools {
		if tool != toolDraftOps && !needsStructureCheck(tool, map[string]any{}, s) {
			t.Errorf("%s: a send tool needs a structure check", tool)
		}
	}
}

func TestOutgoingText(t *testing.T) {
	f := filepath.Join(t.TempDir(), "body.html")
	os.WriteFile(f, []byte("from file"), 0o600)
	for _, c := range []struct {
		in   map[string]any
		want string
	}{
		{map[string]any{"text": "a", "body": "b"}, "a"},
		{map[string]any{"body": "b", "message": "c"}, "b"},
		{map[string]any{"message": "c"}, "c"},
		{map[string]any{"message": "c", "payload": "p"}, "c"},
		{map[string]any{"payload": "p"}, "p"},
		{map[string]any{"text": "", "bodyFilePath": f}, "from file"},
		{map[string]any{"text": 5, "body": "b"}, "b"},
		{map[string]any{"bodyFilePath": "/no/such"}, ""},
	} {
		if got := outgoingText(c.in); got != c.want {
			t.Errorf("%v: got %q, want %q", c.in, got, c.want)
		}
	}
}

// TestExemptChannel_M2_AllPresentFieldsMustBeExempt reproduces M2's
// failing input: channelId alone used to win the bot-chat exemption even
// when channel (the field the real Slack tool actually has) named a
// person. Exemption now requires every channel field present to be on
// the list.
func TestExemptChannel_M2_AllPresentFieldsMustBeExempt(t *testing.T) {
	exempt := []string{bot}
	if exemptChannel(map[string]any{"channelId": bot, "channel": person}, exempt) {
		t.Error("channelId exempt but channel isn't: want not exempt")
	}
	if !exemptChannel(map[string]any{"channelId": bot, "channel": bot}, exempt) {
		t.Error("both fields exempt: want exempt")
	}
	if exemptChannel(map[string]any{"channelId": bot, "channel_id": person}, exempt) {
		t.Error("channelId exempt but channel_id isn't: want not exempt")
	}
	if !exemptChannel(map[string]any{"channel_id": bot}, exempt) {
		t.Error("channel_id alone, exempt: want exempt")
	}
	if exemptChannel(map[string]any{}, exempt) {
		t.Error("no channel field at all: want not exempt")
	}
}

func TestLooksLikeComm(t *testing.T) {
	twelve := "One two three four five six. Seven eight nine ten eleven twelve."
	for text, want := range map[string]bool{
		"Thanks, got it.":                         false,
		"Thanks, I will take a look at it today.": false,
		"Reminder to send the vendor docs. Rough is fine, no formatting needed at all.": true,
		shortReal:                   true,
		":+1:":                      false,
		strings.Repeat("word ", 19): false,
		strings.Repeat("word ", 20): true,
		twelve:                      true,
		"One two three four five. Seven eight nine ten eleven twelve.":                  false, // 11 words
		"<p>One two three four five six.</p><p>Seven eight nine ten eleven twelve.</p>": true,
		strings.Replace(twelve, ". ", ". ", 1):                                          true, // no-break space counts, as in JS
		strings.Replace(twelve, ". ", ".\r\n", 1):                                       true,
	} {
		if got := looksLikeComm(text); got != want {
			t.Errorf("%.50q: got %v, want %v", text, got, want)
		}
	}
}

func TestOutgoingWords(t *testing.T) {
	got := outgoingWords("<b>Quarterly</b>&nbsp;budget &amp; the reconciliation's &#160;at it")
	want := map[string]bool{"quarterly": true, "budget": true, "reconciliation's": true}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// TestRewriteLinks reproduces I2: Slack's <url|label> and an HTML
// <a href="url">label</a> stripped a tag's label words along with the
// tag, so they never matched what a receipt stored from the raw draft.
func TestRewriteLinks(t *testing.T) {
	got := rewriteLinks(`See <https://a.b/c|the plan> and <a href="https://x.y/z">the doc</a> and <https://bare.example>.`)
	want := `See https://a.b/c the plan and https://x.y/z the doc and https://bare.example.`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestPreTool_I2_SlackLinksMatchAfterCheck reproduces I2's failing input:
// a Slack message using <url|label> links, checked verbatim and then
// sent verbatim, which was wrongly denied because stripping the tag
// whole dropped the label words the receipt had stored.
func TestPreTool_I2_SlackLinksMatchAfterCheck(t *testing.T) {
	newHome(t)
	const linkMessage = "Hi, thanks for flagging this. I pulled the three sources " +
		"<https://example.com/one|first report>, <https://example.com/two|second report>, " +
		"and <https://example.com/three|third report> so you can check the numbers yourself " +
		"before we send anything out to the team."
	addReceipt(t, linkMessage, 0)
	o, _ := hook(t, "pre-tool", map[string]any{"tool_name": toolSlackPost,
		"tool_input": map[string]any{"channel": person, "text": linkMessage}})
	if dec(o) != "ask" {
		t.Fatalf("a message checked verbatim, with Slack links, must pass its own structure check: got %+v", o)
	}
}

func TestBestCoverage(t *testing.T) {
	newHome(t)
	w := outgoingWords(bodySlack)
	if m := bestMatch(w, "", time.Now()); m.coverage != 0 || m.unmatched != len(w) {
		t.Fatalf("no receipts folder: got %+v", m)
	}
	addReceipt(t, bodyMD, 0)
	if m := bestMatch(w, "", time.Now()); m.coverage < coverageNeeded {
		t.Fatalf("fresh matching receipt: got %v", m.coverage)
	}
	htmlWords := outgoingWords(bodyHTML())
	if m := bestMatch(htmlWords, "", time.Now()); !m.ok(extraWordBudget(len(htmlWords))) {
		t.Fatalf("HTML and signature must still match: %+v budget=%v", m, extraWordBudget(len(htmlWords)))
	}
	if m := bestMatch(w, "", time.Now().Add(61*time.Minute)); m.coverage != 0 {
		t.Fatalf("a receipt over 60 minutes old must not count: got %v", m.coverage)
	}
	d := paths.ReceiptsDir()
	os.WriteFile(filepath.Join(d, "note.txt"), []byte(`{"words":["alpha","beta","gamma","delta","epsilon","zeta"]}`), 0o600)
	os.WriteFile(filepath.Join(d, "broken.json"), []byte("{"), 0o600)
	os.WriteFile(filepath.Join(d, "tiny.json"), []byte(`{"words":["alpha","beta","gamma","delta","epsilon","alpha"]}`), 0o600)
	if m := bestMatch(outgoingWords("alpha beta gamma delta epsilon zeta"), "", time.Now()); m.coverage != 0 {
		t.Fatalf("non-.json, broken and under-6-word receipts must be ignored: got %v", m.coverage)
	}
}

// TestBestCoverage_I1_UnmatchedWords reproduces I1: a receipt whose words
// are all present in the message passed, even though the message added
// far more new content than the receipt ever saw.
func TestBestCoverage_I1_UnmatchedWords(t *testing.T) {
	newHome(t)
	addReceipt(t, "alpha beta gamma delta epsilon zeta", 0)
	words := outgoingWords("alpha beta gamma delta epsilon zeta plus seven eight nine ten words that were never checked at all today here")
	m := bestMatch(words, "", time.Now())
	if m.coverage < coverageNeeded {
		t.Fatalf("the receipt's words are all present: want full coverage, got %v", m.coverage)
	}
	if m.unmatched == 0 {
		t.Fatalf("want the added words counted as unmatched, got 0")
	}
}

func TestExtraWordBudget(t *testing.T) {
	for _, c := range []struct{ n, want int }{
		{0, 8}, {10, 8}, {53, 8}, {54, 9}, {100, 15},
	} {
		if got := extraWordBudget(c.n); got != c.want {
			t.Errorf("extraWordBudget(%d) = %d, want %d", c.n, got, c.want)
		}
	}
}

// TestPreTool_I1_AddedContentAfterCheckIsDenied reproduces I1's failing
// input: a receipt whose words are all present in a much longer message,
// well past the review's word-budget class, so forward coverage alone
// wrongly passed it.
func TestPreTool_I1_AddedContentAfterCheckIsDenied(t *testing.T) {
	newHome(t)
	addReceipt(t, bodyMD, 0)
	// 30 sentences of genuinely distinct wording (not a repeated template),
	// so the unique content words added comfortably clear any budget.
	words := strings.Fields("harbor lantern velvet orchard thistle granite meadow falcon anchor copper " +
		"willow ember glacier compass driftwood sparrow quartz lagoon cedar prairie ridgeline sable tundra " +
		"violet marble canyon ferry orbit zephyr lumber")
	var extra strings.Builder
	for i, w := range words {
		fmt.Fprintf(&extra, "Sentence %d brings up the %s nobody on the team has reviewed or approved yet. ", i, w)
	}
	text := bodyMD + "\n" + extra.String()
	o, _ := hook(t, "pre-tool", map[string]any{"tool_name": toolEmailSend, "tool_input": map[string]any{"body": text}})
	if dec(o) != "deny" {
		t.Fatalf("content added after the check must still be denied: got %+v", o)
	}
	if !strings.Contains(o.HookSpecificOutput.PermissionDecisionReason, "never saw") {
		t.Errorf("deny reason should say plainly the copy has words the check never saw: got %q", o.HookSpecificOutput.PermissionDecisionReason)
	}
}

// TestPreTool_I3_ReceiptsFolderUnusable reproduces I3's failing input:
// BYLINE_HOME under a regular file, so the receipts folder can never be
// created. Before the fix this fell through to the generic "no structure
// check has passed" deny, which trying again can never fix; it must ask
// instead, naming the folder.
func TestPreTool_I3_ReceiptsFolderUnusable(t *testing.T) {
	dir := t.TempDir()
	regularFile := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(regularFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BYLINE_HOME", filepath.Join(regularFile, "byline"))
	o, _ := hook(t, "pre-tool", map[string]any{"tool_name": toolEmailSend,
		"tool_input": map[string]any{"body": longUnchecked}})
	if dec(o) != "ask" {
		t.Fatalf("an unusable receipts folder must ask, not deny: got %+v", o)
	}
	if !strings.Contains(o.HookSpecificOutput.PermissionDecisionReason, "can't save its structure checks") {
		t.Errorf("reason should name the folder problem: got %q", o.HookSpecificOutput.PermissionDecisionReason)
	}
}

// TestPreTool_M6_UnreadableBodyFileAsks reproduces M6: a bodyFilePath the
// hook can't read counted as an empty message and passed, even though
// the mail server might still read it. It must ask instead, naming the
// file.
func TestPreTool_M6_UnreadableBodyFileAsks(t *testing.T) {
	newHome(t)
	missing := filepath.Join(t.TempDir(), "missing.html")
	o, _ := hook(t, "pre-tool", map[string]any{"tool_name": toolEmailDraft,
		"tool_input": map[string]any{"operation": "create", "bodyFilePath": missing}})
	if dec(o) != "ask" {
		t.Fatalf("an unreadable bodyFilePath must ask, not silently pass: got %+v", o)
	}
	if !strings.Contains(o.HookSpecificOutput.PermissionDecisionReason, "couldn't read") || !strings.Contains(o.HookSpecificOutput.PermissionDecisionReason, missing) {
		t.Errorf("reason should say the hook couldn't read the file, naming it: got %q", o.HookSpecificOutput.PermissionDecisionReason)
	}
}

func TestStructureDenyReason_Text(t *testing.T) {
	none := structureDenyReason(receiptMatch{coverage: 0, unmatched: 0}, 0)
	for _, s := range []string{"No structure check has passed in the last 60 minutes.", "structure check", "questions", "kill list"} {
		if !strings.Contains(none, s) {
			t.Errorf("missing %q", s)
		}
	}
	// M4: the phrase was backwards ("of this copy" when it's the share of
	// the checked draft found in this copy), and it rounded instead of
	// rounding down.
	if !strings.Contains(structureDenyReason(receiptMatch{coverage: 0.43, unmatched: 0}, 100), "only 43% of the checked draft is in this copy, and it needs 90%.") {
		t.Error("coverage sentence wrong")
	}
	// 26/29 = 89.65...%, which rounds to "90%" but must floor to "89%".
	if !strings.Contains(structureDenyReason(receiptMatch{coverage: 26.0 / 29.0, unmatched: 0}, 100), "only 89% of the checked draft is in this copy") {
		t.Error("M4: coverage percentage must round down, not to the nearest whole number")
	}
	// I1: the copy added words the check never saw must be named plainly,
	// even when forward coverage alone is fine.
	if !strings.Contains(structureDenyReason(receiptMatch{coverage: 1, unmatched: 50}, 100), "this copy has 50 words the check never saw") {
		t.Error("I1: unmatched-words sentence missing")
	}
	if strings.Contains(structureDenyReason(receiptMatch{coverage: 1, unmatched: 5}, 100), "words the check never saw") {
		t.Error("I1: unmatched count inside its budget must not be mentioned")
	}
}

func TestPreTool_SendDecisions(t *testing.T) {
	newHome(t)
	post := func(ch, text string) map[string]any {
		return map[string]any{"tool_name": toolSlackPost, "tool_input": map[string]any{"channel": ch, "text": text}}
	}
	check := func(p map[string]any, want, reason string) {
		t.Helper()
		o, _ := hook(t, "pre-tool", p)
		if dec(o) != want || (reason != "" && !strings.Contains(o.HookSpecificOutput.PermissionDecisionReason, reason)) {
			t.Errorf("want %s %q, got %+v", want, reason, o)
		}
	}
	check(post(person, longUnchecked), "deny", "No structure check has passed")
	check(post(bot, longUnchecked), "allow", slackExemptReason)
	check(post(person, "Thanks, got it."), "ask", slackAskReason)
	// A bot chat on the exempt list goes through even with no text Byline
	// can see: it isn't a send to a person.
	check(map[string]any{"tool_name": toolSlackPost, "tool_input": map[string]any{"channel": bot}}, "allow", slackExemptReason)
	check(map[string]any{"tool_name": toolEmailDraft, "tool_input": silentDraftCall}, "", "")
	addReceipt(t, bodyMD, 0)
	check(post(person, bodySlack), "ask", slackAskReason)
	check(map[string]any{"tool_name": toolEmailSend, "tool_input": map[string]any{"body": bodyHTML()}}, "", "")
	check(post(person, longUnchecked), "deny", "is in this copy") // M4: wording fix, was "matches only"
}

// TestPreTool_C1_ExpandedSlackToolsGetSendChecks reproduces C1's failing
// input: an armed session, nothing read, and any of the chat tools that
// post, schedule, edit or save a draft carrying unchecked content to a
// person. Before the fix only one of them printed anything at all.
func TestPreTool_C1_ExpandedSlackToolsGetSendChecks(t *testing.T) {
	newHome(t)
	for tool := range slackPostTools {
		o, _ := hook(t, "pre-tool", map[string]any{"tool_name": tool, "tool_input": map[string]any{"channel": person, "text": longUnchecked}})
		if dec(o) != "deny" {
			t.Errorf("%s: want deny (no receipt yet), got %+v", tool, o)
		}
		// A post that carries no text of its own (a saved draft) only gets the ask.
		o, _ = hook(t, "pre-tool", map[string]any{"tool_name": tool, "tool_input": map[string]any{"channel": person}})
		if dec(o) != "ask" {
			t.Errorf("%s with no text: want ask, got %+v", tool, o)
		}
	}
	// Once a matching receipt exists, every chat post tool reaches the ask too.
	addReceipt(t, bodyMD, 0)
	for tool := range slackPostTools {
		o, _ := hook(t, "pre-tool", map[string]any{"tool_name": tool, "tool_input": map[string]any{"channel": person, "text": bodySlack}})
		if dec(o) != "ask" {
			t.Errorf("%s after a passing receipt: want ask, got %+v", tool, o)
		}
	}
}

// TestPreTool_C1_BlocksTextCountsForStructureCheck reproduces C1's
// "outgoingText includes every text field inside blocks": a
// post_block_message call with no top-level text field still needs (and
// can satisfy) the structure check from its blocks' own text.
func TestPreTool_C1_BlocksTextCountsForStructureCheck(t *testing.T) {
	newHome(t)
	blocks := []any{
		map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": bodySlack}},
	}
	call := map[string]any{"tool_name": toolSlackBlocks, "tool_input": map[string]any{"channel": person, "blocks": blocks}}
	if o, _ := hook(t, "pre-tool", call); dec(o) != "deny" {
		t.Fatalf("blocks text with no receipt: want deny, got %+v", o)
	}
	addReceipt(t, bodyMD, 0)
	if o, _ := hook(t, "pre-tool", call); dec(o) != "ask" {
		t.Fatalf("blocks text matching a fresh receipt: want ask, got %+v", o)
	}
}

// TestExemptChannel_C1_ChannelsArrayAllOrNothing reproduces C1's
// "a channels array is exempt only if every entry is exempt".
func TestExemptChannel_C1_ChannelsArrayAllOrNothing(t *testing.T) {
	exempt := []string{bot}
	if !exemptChannel(map[string]any{"channels": []any{bot, bot}}, exempt) {
		t.Error("every entry exempt: want exempt")
	}
	if exemptChannel(map[string]any{"channels": []any{bot, person}}, exempt) {
		t.Error("one entry not exempt: want not exempt")
	}
}

// TestCrashAskReason_M5 reproduces M5: the crash reason said "this send"
// even when the call was a polish-pass Skill call, and had no closing
// period.
func TestCrashAskReason_M5(t *testing.T) {
	want := "Byline's checks couldn't run, so approve this step yourself, or reinstall Byline."
	if crashAskReason != want {
		t.Errorf("got %q, want %q", crashAskReason, want)
	}
}

func TestPreTool_PluginPrefixedGraspAndCustomTools(t *testing.T) {
	newHome(t)
	for _, c := range []struct {
		tool string
		in   map[string]any
		want string
	}{
		{inPlugin(toolEmailSend), map[string]any{"body": longUnchecked}, "deny"},
		{inPlugin(toolSlackPost), map[string]any{"channel": bot, "text": longUnchecked}, "allow"},
		{toolDraftAction, map[string]any{"action": "create", "body": longUnchecked}, "deny"},
		// Decision 3, 18 Nov: this action carries no text at all, so it now
		// asks rather than going through silently (it still isn't denied,
		// since there's nothing for the structure check to compare).
		{toolDraftAction, map[string]any{"action": "delete", "messageId": "x"}, "ask"},
	} {
		if o, _ := hook(t, "pre-tool", map[string]any{"tool_name": c.tool, "tool_input": c.in}); dec(o) != c.want {
			t.Errorf("%s: got %q, want %q", c.tool, dec(o), c.want)
		}
	}
	os.WriteFile(paths.SettingsPath(), []byte(`{"format":1,"send_tools":["mcp__x__send"]}`), 0o600)
	for _, name := range []string{"mcp__x__send", "mcp__plugin_SomePlugin_x__send"} {
		if o, _ := hook(t, "pre-tool-extra", map[string]any{"tool_name": name, "tool_input": map[string]any{"text": longUnchecked}}); dec(o) != "deny" {
			t.Errorf("%s: a send tool the person added is gated by pre-tool --extra", name)
		}
	}
	if o, _ := hook(t, "pre-tool", map[string]any{"tool_name": toolSlackPost, "tool_input": map[string]any{"channel": person, "text": longUnchecked}}); dec(o) != "deny" {
		t.Error("adding a tool must not drop a default one from pre-tool")
	}
}

// inPlugin is tool's name as a plugin named SomePlugin loads it.
func inPlugin(tool string) string {
	return "mcp__plugin_SomePlugin_" + strings.TrimPrefix(tool, "mcp__")
}

func TestPreTool_WritingDenyBeatsSlackAllow(t *testing.T) {
	newHome(t)
	hook(t, "prompt", map[string]any{"session_id": "s", "prompt": "draft a slack message to the vendor"})
	o, _ := hook(t, "pre-tool", map[string]any{"session_id": "s", "tool_name": toolSlackPost,
		"tool_input": map[string]any{"channel": bot, "text": longUnchecked}})
	if dec(o) != "deny" || o.HookSpecificOutput.PermissionDecisionReason != writingDenyReason([]string{"brief", "profile", "exemplars"}) {
		t.Fatalf("got %+v", o)
	}
}

func TestGate_NonSendMcpToolIsSilent(t *testing.T) {
	newHome(t)
	hook(t, "prompt", map[string]any{"session_id": "s", "prompt": "draft a slack message to the vendor"}) // armed, nothing read
	call := func(name string) map[string]any {
		return map[string]any{"session_id": "s", "tool_name": name, "transcript_path": "/no/such/log",
			"tool_input": map[string]any{"channel": person, "text": longUnchecked}}
	}
	for _, name := range append(slices.Clone(readTools), toolSlackPost+"_v2", "mcp__x__send") {
		if _, raw := hook(t, "pre-tool-extra", call(name)); raw != "" {
			t.Errorf("%s: not a send tool, so want silence, got %s", name, raw)
		}
	}
	os.WriteFile(paths.SettingsPath(), []byte(`{"format":1,"send_tools":["mcp__x__send"]}`), 0o600)
	for _, name := range []string{"mcp__x__send", "mcp__plugin_SomePlugin_x__send"} {
		if o, _ := hook(t, "pre-tool-extra", call(name)); o.HookSpecificOutput.PermissionDecisionReason != writingDenyReason([]string{"brief", "profile", "exemplars"}) {
			t.Errorf("%s: once added in settings it is a send tool, so the armed session stops it: got %+v", name, o)
		}
	}
}

func TestGate_ExtraModeSkipsDefaultSendTools(t *testing.T) {
	newHome(t)
	os.WriteFile(paths.SettingsPath(), []byte(`{"format":1,"send_tools":["mcp__x__send"]}`), 0o600)
	hook(t, "prompt", map[string]any{"session_id": "s", "prompt": "draft a slack message to the vendor"}) // armed, nothing read
	call := func(name string) map[string]any {
		return map[string]any{"session_id": "s", "tool_name": name, "tool_input": map[string]any{"channel": person, "text": longUnchecked}}
	}
	for _, name := range append(slices.Clone(state.DefaultSendTools), inPlugin(toolSlackPost)) {
		if _, raw := hook(t, "pre-tool-extra", call(name)); raw != "" {
			t.Errorf("%s: a default send tool belongs to pre-tool, so --extra stays silent: got %s", name, raw)
		}
		if o, _ := hook(t, "pre-tool", call(name)); dec(o) != "deny" {
			t.Errorf("%s: pre-tool still stops it", name)
		}
	}
	if _, raw := hook(t, "pre-tool-extra", polish("s")); raw != "" {
		t.Errorf("--extra never handles the polish pass: got %s", raw)
	}
	if _, raw := hook(t, "pre-tool-extra", "not json"); raw != "" {
		t.Errorf("--extra is silent on a payload it can't read: got %s", raw)
	}
	orig := modes["pre-tool-extra"]
	modes["pre-tool-extra"] = func([]byte) *hookOutput { panic("boom") }
	var out bytes.Buffer
	Run("pre-tool-extra", strings.NewReader("{}"), &out)
	modes["pre-tool-extra"] = orig
	if out.Len() != 0 {
		t.Errorf("a panic under --extra stays silent: got %s", out.String())
	}
}

// TestPreTool_I3_SendingSavedDraftWithNoBodyAsks reproduces I3: sending a
// saved draft with no body sends whatever the draft holds, and the gate
// printed nothing because it had no text to check. It must ask the
// person instead. A send that carries a checked body still goes through.
func TestPreTool_I3_SendingSavedDraftWithNoBodyAsks(t *testing.T) {
	newHome(t)
	send := func(extra map[string]any) map[string]any {
		in := maps.Clone(sendDraftInput)
		maps.Copy(in, extra)
		return map[string]any{"tool_name": toolSendDraft, "tool_input": in}
	}
	o, _ := hook(t, "pre-tool", send(nil))
	if dec(o) != "ask" || !strings.Contains(o.HookSpecificOutput.PermissionDecisionReason, "can't see") {
		t.Fatalf("sending a saved draft with no body must ask, saying Byline can't see the text: got %+v", o)
	}
	o, _ = hook(t, "pre-tool", send(map[string]any{"body": ""}))
	if dec(o) != "ask" {
		t.Fatalf("an empty body is still no text to check, so it must ask: got %+v", o)
	}
	o, _ = hook(t, "pre-tool", send(map[string]any{"body": bodyHTML()}))
	if dec(o) != "deny" {
		t.Fatalf("sending with an unchecked body must still be stopped: got %+v", o)
	}
	addReceipt(t, bodyMD, 0)
	if o, _ = hook(t, "pre-tool", send(map[string]any{"body": bodyHTML()})); dec(o) != "" {
		t.Fatalf("sending with a body that passed its check must go through: got %+v", o)
	}
}

// TestPreTool_DraftOperations: a draft tool whose operation field says
// what a call does (toolDraftOps) is only checked when the call creates
// or updates a body, or sends: reading, deleting or retitling a draft
// sends nothing, so it stays silent. Sending the saved draft as is gets
// the saved-draft ask. The settings line makes it a send tool in a copy
// where it isn't a default.
func TestPreTool_DraftOperations(t *testing.T) {
	newHome(t)
	os.WriteFile(paths.SettingsPath(), []byte(`{"format":1,"send_tools":["`+toolDraftOps+`"]}`), 0o600)
	call := func(in map[string]any) (hookOutput, string) {
		return hook(t, "pre-tool", map[string]any{"tool_name": toolDraftOps, "tool_input": in})
	}
	for _, in := range []map[string]any{
		{"operation": "get"},
		{"operation": "delete", "draftId": "d1"},
		{"operation": "update", "draftId": "d1", "subject": "New subject"},
	} {
		if _, raw := call(in); raw != "" {
			t.Errorf("%v sends nothing, so it stays silent: got %s", in, raw)
		}
	}
	if o, _ := call(map[string]any{"operation": "update", "draftId": "d1", "send": true}); dec(o) != "ask" || o.HookSpecificOutput.PermissionDecisionReason != draftSendAskReason {
		t.Errorf("sending the saved draft as is: want the saved-draft ask, got %+v", o)
	}
	if o, _ := call(map[string]any{"operation": "create", "body": longUnchecked}); dec(o) != "deny" {
		t.Errorf("creating a draft with unchecked text: want deny, got %+v", o)
	}
}

// TestPreTool_M2_AddedToolWithUnseenTextAsks: a send tool the person added
// whose text is in a field the gate doesn't read gets an ask, and one
// whose text it can read still gets the structure check.
// TestPreTool_DraftOperations covers a call that sends nothing at all.
func TestPreTool_M2_AddedToolWithUnseenTextAsks(t *testing.T) {
	newHome(t)
	os.WriteFile(paths.SettingsPath(), []byte(`{"format":1,"send_tools":["`+toolAddedUpload+`"]}`), 0o600)
	call := func(input map[string]any) (hookOutput, string) {
		return hook(t, "pre-tool-extra", map[string]any{"tool_name": toolAddedUpload, "tool_input": input})
	}
	if o, _ := call(map[string]any{"channelId": person, "content": "x", "initialComment": longUnchecked}); dec(o) != "ask" || o.HookSpecificOutput.PermissionDecisionReason != unseenTextAskReason {
		t.Errorf("text in a field the gate can't read: want ask, got %+v", o)
	}
	if o, _ := call(map[string]any{"channelId": person, "content": "x", "text": "   ", "initialComment": longUnchecked}); dec(o) != "ask" {
		t.Errorf("whitespace-only text with the real text elsewhere: want ask, got %+v", o)
	}
	if o, _ := call(map[string]any{"channelId": person, "text": longUnchecked}); dec(o) != "deny" {
		t.Errorf("text the gate can read: want the structure check's deny, got %+v", o)
	}
}

// TestPreTool_Decision3_DefaultSendToolWithUnseenTextAsks: decision 3, 18
// Nov. A default send tool with no text the gate can see now asks about it
// instead of going through unchecked -- the same ask an added tool already
// got. A default tool whose text the gate can read is unaffected: it still
// goes through the usual structure check.
func TestPreTool_Decision3_DefaultSendToolWithUnseenTextAsks(t *testing.T) {
	newHome(t)
	send := func(input map[string]any) hookOutput {
		o, _ := hook(t, "pre-tool", map[string]any{"tool_name": toolEmailSend, "tool_input": input})
		return o
	}
	if o := send(map[string]any{"to": []string{"someone@example.com"}, "subject": "x"}); dec(o) != "ask" || o.HookSpecificOutput.PermissionDecisionReason != unseenTextAskReason {
		t.Fatalf("a default tool with no visible text must ask, same as an added tool: got %+v", o)
	}
	if o := send(map[string]any{"to": []string{"someone@example.com"}, "subject": "x", "body": longUnchecked}); dec(o) != "deny" {
		t.Fatalf("a default tool with visible text still goes through the structure check: got %+v", o)
	}
	addReceipt(t, bodyMD, 0)
	if o := send(map[string]any{"to": []string{"someone@example.com"}, "subject": "x", "body": bodyHTML()}); dec(o) != "" {
		t.Fatalf("a default tool with visible text that passed its check still goes through: got %+v", o)
	}
}

// A checked "we will not renew the 14 doors" must not cover a sent "we will
// renew the 41 doors": the negation and the number differ.
func TestPreTool_ReversedClaimIsDenied(t *testing.T) {
	newHome(t)
	const checked = "We will not renew the 14 doors in the Dallas, Houston and Phoenix portfolios before the March contract deadline, and the team will review the remaining sites next quarter."
	const sent = "We will renew the 41 doors in the Dallas, Houston and Phoenix portfolios before the March contract deadline, and the team will review the remaining sites next quarter."
	addReceipt(t, checked, 0)
	send := func(text string) hookOutput {
		o, _ := hook(t, "pre-tool", map[string]any{"tool_name": toolSlackPost,
			"tool_input": map[string]any{"channel": person, "text": text}})
		return o
	}
	if dec(send(checked)) != "ask" {
		t.Fatal("the checked text itself must pass")
	}
	o := send(sent)
	if dec(o) != "deny" || !strings.Contains(o.HookSpecificOutput.PermissionDecisionReason, `"not"`) ||
		!strings.Contains(o.HookSpecificOutput.PermissionDecisionReason, `"41"`) {
		t.Fatalf("a reversed claim must be denied and name the differences: %+v", o)
	}
	// A greeting and a closing line within the allowance still pass.
	if dec(send("Hi there. "+checked+" Thanks again.")) != "ask" {
		t.Fatal("a short greeting and closing must stay inside the allowance")
	}
	// A new number or a new negation never uses the allowance.
	if dec(send(checked+" It is not final.")) != "deny" || dec(send(checked+" Call 555 today.")) != "deny" {
		t.Fatal("an added negation or number must be denied")
	}
}

// Dropping the second of two negations reverses a claim too: the "#2"
// counter on the repeated "not" must not read as a number the writer cut.
func TestPreTool_DroppedSecondNegationIsDenied(t *testing.T) {
	newHome(t)
	const checked = "We will not renew the Dallas portfolio this quarter, and we will not move the Houston team before the March contract deadline, so the plan stays as it is."
	const sent = "We will not renew the Dallas portfolio this quarter, and we will move the Houston team before the March contract deadline, so the plan stays as it is."
	addReceipt(t, checked, 0)
	o, _ := hook(t, "pre-tool", map[string]any{"tool_name": toolSlackPost,
		"tool_input": map[string]any{"channel": person, "text": sent}})
	if dec(o) != "deny" {
		t.Fatalf("a dropped second negation must be denied: %+v", o)
	}
}

// A receipt written in one session must not cover another session's send.
func TestPreTool_ReceiptIsTiedToItsSession(t *testing.T) {
	newHome(t)
	addReceiptFor(t, bodyMD, 0, "", "one")
	payload := func(session string) map[string]any {
		return map[string]any{"session_id": session, "tool_name": toolSlackPost,
			"tool_input": map[string]any{"channel": person, "text": bodySlack}}
	}
	if o, _ := hook(t, "pre-tool", payload("one")); dec(o) != "ask" {
		t.Fatalf("own session's receipt must count: %+v", o)
	}
	if o, _ := hook(t, "pre-tool", payload("two")); dec(o) != "deny" {
		t.Fatalf("another session's receipt must not count: %+v", o)
	}
	if o, _ := hook(t, "pre-tool", payload("")); dec(o) != "deny" {
		t.Fatalf("a receipt with a session must not cover a call with none: %+v", o)
	}
}

// The deny a person sees when the only matching check came from a check
// tool that was replaced on disk while the app stayed open, or from outside
// the app. Neither check counts, and neither text may tell the person that
// no check has passed.
const (
	reconnectSentence = "Byline was updated while this app was open, so its check tool is still the old version; " +
		"reconnect Byline (in Claude Code, type /mcp, pick Byline, choose Reconnect) or restart the app, then run the check again."
	outsideAppSentence = "it ran outside this app (for example from the command line), so it doesn't count here.\n\n" +
		"Run Byline's structure check here, in this conversation, then try the send again."
)

func sendIn(t *testing.T, session string) hookOutput { return sendText(t, session, bodySlack) }

func sendText(t *testing.T, session, text string) hookOutput {
	t.Helper()
	o, _ := hook(t, "pre-tool", map[string]any{"session_id": session, "tool_name": toolSlackPost,
		"tool_input": map[string]any{"channel": person, "text": text}})
	return o
}

// plainCopy has no number and no negation, so an older receipt (which never
// held either) covers it exactly, and only the format skip keeps it out.
const plainCopy = "Hi team, the finance group wants every monthly report copied from the shared drive into the new archive before the quarterly audit review starts. Please share your folder layouts by Friday afternoon."

func reasonOf(o hookOutput) string { return o.HookSpecificOutput.PermissionDecisionReason }

// An older-format receipt never lets a send through, but when it matches the
// copy the deny says what to do: reconnect or restart. 1.2.0 wrote format 0
// and no session.
func TestPreTool_OlderFormatReceiptDeniesWithReconnectReason(t *testing.T) {
	for _, c := range []struct {
		name            string
		format          int
		receiptsSession string
	}{
		{"format 1, this session", 1, "one"},
		{"format 0, this session", 0, "one"},
		{"format 0, no session (1.2.0)", 0, ""},
	} {
		for _, cp := range []struct{ checked, sent string }{{bodyMD, bodySlack}, {plainCopy, plainCopy}} {
			newHome(t)
			addOldReceipt(t, cp.checked, c.format, c.receiptsSession)
			o := sendText(t, "one", cp.sent)
			if dec(o) != "deny" {
				t.Fatalf("%s: an older-format receipt must never let a send through: %+v", c.name, o)
			}
			r := reasonOf(o)
			if !strings.Contains(r, reconnectSentence) {
				t.Errorf("%s: want the reconnect reason, got %q", c.name, r)
			}
			if strings.Contains(r, "No structure check has passed") || strings.Contains(r, "outside this app") {
				t.Errorf("%s: wrong reason: %q", c.name, r)
			}
		}
	}
}

// After a reconnect the new check tool wrote a current receipt in this
// session, so a leftover older receipt must not hide what is really wrong:
// the copy then changed a number, and the deny has to say so, not ask for a
// reconnect the person has already done.
func TestPreTool_OlderReceiptDoesNotMaskARealDifferenceAfterReconnect(t *testing.T) {
	newHome(t)
	addOldReceipt(t, bodyMD, 0, "")
	addReceiptFor(t, bodyMD, 0, "", "one")
	o := sendText(t, "one", strings.Replace(bodySlack, "1,400", "1,500", 1))
	if dec(o) != "deny" {
		t.Fatalf("a changed number must be stopped: %+v", o)
	}
	if r := reasonOf(o); strings.Contains(r, "reconnect") || !strings.Contains(r, `differ on "500"`) {
		t.Errorf("want the reason to name the changed number, not a reconnect: %q", r)
	}
}

// A check run from the command line records no session. It never covers a
// send that has one, but the deny says why.
func TestPreTool_SessionlessReceiptDeniesWithOutsideAppReason(t *testing.T) {
	newHome(t)
	addReceiptFor(t, bodyMD, 0, "", "")
	o := sendIn(t, "one")
	if dec(o) != "deny" {
		t.Fatalf("a receipt with no session must not cover a send that has one: %+v", o)
	}
	r := reasonOf(o)
	if !strings.Contains(r, outsideAppSentence) {
		t.Errorf("want the outside-this-app reason, got %q", r)
	}
	if strings.Contains(r, "No structure check has passed") || strings.Contains(r, "reconnect") {
		t.Errorf("wrong reason: %q", r)
	}
}

// Neither new reason may let anything extra through: a format 2 receipt in
// the session still passes, even beside the older and session-less ones.
func TestPreTool_CurrentReceiptInSessionStillPassesBesideOthers(t *testing.T) {
	newHome(t)
	addOldReceipt(t, bodyMD, 1, "one")
	addReceiptFor(t, bodyMD, 0, "", "")
	if o := sendIn(t, "one"); dec(o) != "deny" {
		t.Fatalf("setup: the older and session-less receipts alone must deny: %+v", o)
	}
	addReceiptFor(t, bodyMD, 0, "", "one")
	if o := sendIn(t, "one"); dec(o) != "ask" {
		t.Fatalf("a format 2 receipt in this session must pass: %+v", o)
	}
}

// A receipt that doesn't match the copy, is too old, or belongs to another
// session keeps today's message, whatever its format.
func TestPreTool_NonMatchingOrOtherSessionReceiptKeepsGenericReason(t *testing.T) {
	generic := "No structure check has passed in the last 60 minutes."
	cases := map[string]func(t *testing.T){
		"older format, other text": func(t *testing.T) { addOldReceipt(t, longUnchecked, 1, "one") },
		"older format, 61 minutes old": func(t *testing.T) {
			addOldReceipt(t, bodyMD, 1, "one")
			entries, _ := os.ReadDir(paths.ReceiptsDir())
			old := time.Now().Add(-61 * time.Minute)
			for _, e := range entries {
				os.Chtimes(filepath.Join(paths.ReceiptsDir(), e.Name()), old, old)
			}
		},
		"older format, another session": func(t *testing.T) { addOldReceipt(t, bodyMD, 1, "two") },
		"session-less, other text":      func(t *testing.T) { addReceiptFor(t, longUnchecked, 0, "", "") },
		"another session, same text":    func(t *testing.T) { addReceiptFor(t, bodyMD, 0, "", "two") },
		"no receipt at all":             func(t *testing.T) {},
	}
	for name, setup := range cases {
		newHome(t)
		setup(t)
		o := sendIn(t, "one")
		if dec(o) != "deny" || !strings.Contains(reasonOf(o), generic) {
			t.Errorf("%s: want today's deny, got %+v", name, o)
		}
		if strings.Contains(reasonOf(o), "reconnect") || strings.Contains(reasonOf(o), "outside this app") {
			t.Errorf("%s: must not give the new advice: %q", name, reasonOf(o))
		}
	}
}
