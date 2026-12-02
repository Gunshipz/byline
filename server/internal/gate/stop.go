// stop.go is the Stop-hook check that blocks a Claude Code turn once when
// a document request is still pending with no newer passing structure
// check: documents don't go out through a send tool the way messages do,
// so nothing else forces that check to run on one before the person sees
// it.
package gate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"byline/internal/paths"
)

// documentStopReason is shown to Claude Code as the Stop hook's block
// reason, in plain words with no tool names.
const documentStopReason = "Byline: this conversation asked for a document, and its structure check hasn't passed on it yet. " +
	"Write the document's spec -- kind \"document\", and its genre -- and pass Byline's structure check on the full text before showing it. " +
	"If you've only shown an outline and are waiting for the person's yes, say nothing more and end your turn."

// stopBlock is the Stop hook's one blocking reply: Claude Code's own
// shape for this event, a top-level "decision":"block" and "reason",
// never the hookSpecificOutput every other mode writes (gate.go's
// hookOutput.MarshalJSON switches on Decision being set).
func stopBlock(reason string) *hookOutput {
	return &hookOutput{Decision: "block", Reason: reason}
}

// documentCheckToolSuffixes names byline-mcp's own check tools whose
// spec can carry a document plan: the plan check, the combined check
// and the structure check, each called with the plan's "spec" argument.
var documentCheckToolSuffixes = []string{"__byline_plan_check", "__byline_check", "__byline_draftcheck"}

// recordDocumentCheckAttempt notes, from a PreToolUse call to one of
// Byline's own check tools (preToolExtra sees every mcp__ call), that
// this session just asked about a document plan. The plan check alone
// never produces a structure-check receipt, so it marks
// markDocumentPlanAttempt instead of markDocumentAttempt: stop's own
// receipt match is only ever for the combined check or the structure
// check, the two that can actually pass one (review finding). Any
// other tool, or a spec that isn't kind "document", does nothing.
func recordDocumentCheckAttempt(p map[string]any) {
	name := str(field(p, "tool_name", "toolName"))
	isPlanCheck, isCheck := false, false
	for _, suf := range documentCheckToolSuffixes {
		if !strings.HasSuffix(name, suf) {
			continue
		}
		isCheck = true
		isPlanCheck = suf == "__byline_plan_check"
		break
	}
	if !isCheck {
		return
	}
	spec, _ := toolInput(p)["spec"].(map[string]any)
	if kind, _ := spec["kind"].(string); kind != "document" {
		return
	}
	slug := sessionSlug(str(field(p, "session_id", "sessionId")))
	if isPlanCheck {
		markDocumentPlanAttempt(slug)
		return
	}
	markDocumentAttempt(slug)
}

// documentAttemptWindow is how long after this session's own recorded
// attempt (markDocumentAttempt) a document receipt still counts as the
// one it wrote: generous for a single check call's round trip, the same
// margin send.go's receiptLifetime already gives a message's own check.
const documentAttemptWindow = receiptLifetime

// stop runs on Claude Code's Stop hook. stop_hook_active true means Claude
// Code is already re-invoking after a previous block from this same hook,
// so it returns nothing rather than loop. Otherwise: a session with no
// document pending (prompt's isDocumentRequest mark, state.go) gets
// nothing. Once this session has itself attempted the combined check or
// the structure check (markDocumentAttempt, never the plan check -- see
// below), a receipt lands within documentAttemptWindow of that attempt
// clears the mark -- a receipt has no session of its own, so tying the
// match to this session's own attempt, not just to any receipt after
// pendingAt, keeps a document passed in another conversation sharing
// this voice folder from clearing this one's mark (W11) -- otherwise it
// blocks once.
//
// With no such attempt yet, a plan-check-only attempt (markDocumentPlan-
// Attempt) earns one paused turn-end instead: a plan check can never
// produce a matching receipt, so treating it like any other unmet
// attempt would block the model from doing exactly what
// documentStopReason tells it to on an outline turn -- end its turn and
// wait for the person's yes (review finding). The pending mark survives
// that pause, so the turn that actually drafts the document still has
// to pass its own check; the grace itself is spent once
// (outlineGraceUsed), so a second pause with no new check in between
// blocks like any other unmet attempt. Nothing pending on a document at
// all, with no attempt of either kind recorded since then, is Byline's
// own false arm, not a document still waiting on its check: the marks
// are dropped and the turn goes through, rather than holding it for
// days.
func stop(raw []byte) *hookOutput {
	p, ok := parsePayload(raw)
	if !ok {
		return nil
	}
	if active, _ := field(p, "stop_hook_active", "stopHookActive").(bool); active {
		return nil
	}
	slug := sessionSlug(str(field(p, "session_id", "sessionId")))
	pendingAt, pending := documentPendingAt(slug)
	if !pending {
		return nil
	}
	if attemptAt, attempted := documentAttemptAt(slug); attempted && !attemptAt.Before(pendingAt) {
		if t, ok := latestReceiptTime(); ok && !t.Before(attemptAt) && t.Sub(attemptAt) <= documentAttemptWindow {
			clearDocumentPending(slug)
			clearDocumentAttempt(slug)
			clearDocumentPlanAttempt(slug)
			clearOutlineGrace(slug)
			return nil
		}
		return stopBlock(documentStopReason)
	}
	if planAt, planned := documentPlanAttemptAt(slug); planned && !planAt.Before(pendingAt) {
		if !outlineGraceUsed(slug) {
			markOutlineGraceUsed(slug)
			return nil
		}
		return stopBlock(documentStopReason)
	}
	clearDocumentPending(slug)
	clearDocumentPlanAttempt(slug)
	clearOutlineGrace(slug)
	return nil
}

// latestReceiptTime returns the time of the most recent structure-check
// receipt for a document (kind "document") under paths.ReceiptsDir(), read
// from each file name's leading "<UnixMilli()>-" digits. A check passed on
// a message doesn't count. ok is false when there's no such receipt.
// shortcut: receipts aren't tied to a session, so a document check passed in
// another conversation after the mark also clears it; tie receipts to a
// session if that ever lets an unchecked document through.
func latestReceiptTime() (latest time.Time, ok bool) {
	dir := paths.ReceiptsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return time.Time{}, false
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		t, found := receiptTime(e.Name())
		if !found || (ok && !t.After(latest)) || !isDocumentReceipt(filepath.Join(dir, e.Name())) {
			continue
		}
		latest, ok = t, true
	}
	return latest, ok
}

// isDocumentReceipt reports whether the receipt at path was written for a
// spec of kind "document". An unreadable receipt doesn't count.
func isDocumentReceipt(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var r struct {
		Kind string `json:"kind"`
	}
	return json.Unmarshal(b, &r) == nil && r.Kind == "document"
}

// receiptTime parses a receipt file name's leading "<UnixMilli()>-" digits,
// the timestamp draftcheck.WriteReceipt names every receipt with.
func receiptTime(name string) (time.Time, bool) {
	i := strings.IndexByte(name, '-')
	if i <= 0 {
		return time.Time{}, false
	}
	ms, err := strconv.ParseInt(name[:i], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.UnixMilli(ms), true
}
