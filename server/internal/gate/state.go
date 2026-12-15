package gate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"byline/internal/paths"
)

// stateMaxAge is how long a session's state files live before pruneState
// removes them.
const stateMaxAge = 7 * 24 * time.Hour

// slugMaxLen is the longest sessionSlug returns before hashing: short
// enough to leave room for a ".read-exemplars" suffix on every
// filesystem's name-length limit.
const slugMaxLen = 100

// slugDisallowed matches every character sessionSlug replaces.
var slugDisallowed = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

// sessionSlug turns a session id into a safe file-name component: every
// character outside [A-Za-z0-9_.-] becomes "_"; a result over slugMaxLen
// characters is replaced by its SHA-256 hex hash, so a long id still arms
// instead of silently failing to fit on disk (M8).
func sessionSlug(id string) string {
	slug := slugDisallowed.ReplaceAllString(id, "_")
	if len(slug) <= slugMaxLen {
		return slug
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// armedFile and readMarkFile name a session's state files under
// paths.StateDir().
func armedFile(slug string) string {
	return filepath.Join(paths.StateDir(), slug+".armed")
}

func readMarkFile(slug, key string) string {
	return filepath.Join(paths.StateDir(), slug+".read-"+key)
}

// setupOfferedFile names the mark that records prompt has already added
// its setup-offer context to this session, so it fires once per session.
func setupOfferedFile(slug string) string {
	return filepath.Join(paths.StateDir(), slug+".setup-offered")
}

// documentPendingFile names the mark that records a document request has
// been detected in this session (prompt's isDocumentRequest check) and
// not yet confirmed by a newer structure-check receipt -- stop.go's Stop
// check reads it.
func documentPendingFile(slug string) string {
	return filepath.Join(paths.StateDir(), slug+".document-pending")
}

// promptLogSuffix names the file prompt's recordPrompt call appends every
// real user turn to: the session's own running transcript of what the
// person actually typed, so byline_check can use it as a source Byline
// captured itself (change 2), never the model's own retelling.
const promptLogSuffix = ".prompt-log"

func promptLogFile(slug string) string {
	return filepath.Join(paths.StateDir(), slug+promptLogSuffix)
}

// RecordPrompt appends text to the session's own prompt-log file, so it
// can grow across turns within one conversation. Does nothing when slug
// or text is empty. Every error is ignored, per writeStateFile's own
// contract.
func RecordPrompt(slug, text string) {
	if slug == "" || text == "" {
		return
	}
	existing, _ := os.ReadFile(promptLogFile(slug))
	data := text
	if len(existing) > 0 {
		data = string(existing) + "\n\n" + text
	}
	writeStateFile(promptLogFile(slug), []byte(data))
}

// LatestPersonRequest returns the prompt-log transcript RecordPrompt has
// built for the session whose check tool is running now: the person's own
// words, never anything the model wrote. ok is false when that session
// isn't known (CurrentCheckSession) or has no prompt log, so another
// session's request never supports this session's draft.
func LatestPersonRequest() (string, bool) {
	slug := CurrentCheckSession()
	if slug == "" {
		return "", false
	}
	b, err := os.ReadFile(promptLogFile(slug))
	if err != nil || len(b) == 0 {
		return "", false
	}
	return string(b), true
}

// noHeadingsRe matches a decline word (no, without, skip, drop, omit, avoid, don't/do not use/include, leave out), then optional the/any/all and "section", then headings/headers/subheadings/subheads.
var noHeadingsRe = regexp.MustCompile(`(?i)\b(?:no|without|skip|drop|omit|avoid|(?:don['’]t|do\s+not)\s+(?:use|include)|leave\s+out)\s+(?:(?:the|any|all)\s+)?(?:section\s+)?(?:headings|headers|subheadings|subheads)\b`)

// PersonRequestedNoHeadings reports whether this session's own recorded
// request (LatestPersonRequest -- never the model's retelling) matches
// noHeadingsRe: a drafting model declaring spec.NoHeadings on its own
// say never skips a genre's required sections. False when there's no
// recorded request at all.
func PersonRequestedNoHeadings() bool {
	req, ok := LatestPersonRequest()
	if !ok {
		return false
	}
	for _, m := range noHeadingsRe.FindAllStringIndex(req, -1) {
		if !negatedDeclineRe.MatchString(req[:m[0]]) {
			return true
		}
	}
	return false
}

// negatedDeclineRe matches a "don't", "do not", "never" or "not" right
// before a noHeadingsRe match: "don't skip the headings" asks to keep them.
// shortcut: only a negation right before the decline word counts, so "I do not want to skip the headings"
// still matches; the first guard is the drafting model's own spec.noHeadings, which it sets only for a real decline.
var negatedDeclineRe = regexp.MustCompile(`(?i)\b(?:don['’]t|do\s+not|never|not)\s+$`)

// checkSessionFile names the one file recordCheckSession writes: which
// session's call to a Byline check tool is about to run.
func checkSessionFile() string {
	return filepath.Join(paths.StateDir(), "check-session.json")
}

// checkSessionWindow is how long a recorded check call stays current. The
// tool runs right after the hook that recorded it, so a short window is
// enough, and it keeps a stale mark from naming the wrong session later.
const checkSessionWindow = 2 * time.Minute

// recordCheckSession notes, from the PreToolUse hook of a call to one of
// Byline's own check tools, which session made it. byline-mcp's stdio
// server is not given the session id, so this is how a receipt and the
// prompt log get tied to the session that asked for the check. A hook
// payload with no session id records "", and a receipt then carries none.
//
// shortcut: one file, so two sessions calling a check tool within the
// same instant can swap marks. The window is one tool call wide; a
// per-call id would need the app to pass one to the MCP server.
func recordCheckSession(p map[string]any) {
	name := str(field(p, "tool_name", "toolName"))
	for _, suf := range documentCheckToolSuffixes {
		if suf == "__byline_plan_check" || !strings.HasSuffix(name, suf) {
			continue
		}
		b, err := json.Marshal(map[string]string{
			"session": sessionSlug(str(field(p, "session_id", "sessionId"))),
			"at":      time.Now().UTC().Format(time.RFC3339Nano),
		})
		if err == nil {
			writeStateFile(checkSessionFile(), b)
		}
		return
	}
}

// CurrentCheckSession returns the session slug recordCheckSession last
// recorded, when that was within checkSessionWindow; "" when none was, or
// when the call carried no session id.
func CurrentCheckSession() string {
	b, err := os.ReadFile(checkSessionFile())
	if err != nil {
		return ""
	}
	var m struct {
		Session string `json:"session"`
		At      string `json:"at"`
	}
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	at, err := time.Parse(time.RFC3339Nano, m.At)
	if err != nil || time.Since(at) > checkSessionWindow || time.Since(at) < -checkSessionWindow {
		return ""
	}
	return m.Session
}

// documentAttemptFile names the mark that records this session (not
// another one sharing the same voice folder) has itself asked one of
// Byline's own check tools about a document plan, with the time --
// stop.go's Stop check reads it so a receipt only clears this session's
// own pending mark (W11), and so a pending mark with no attempt at all
// by the end of the next turn can be dropped rather than held for days.
func documentAttemptFile(slug string) string {
	return filepath.Join(paths.StateDir(), slug+".document-attempt")
}

// writeStateFile creates the state folder (0o700) and writes data to path
// (0o600). It ignores every error, per the state layout's contract.
func writeStateFile(path string, data []byte) {
	if err := os.MkdirAll(paths.StateDir(), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// arm marks a session as having had a draft request detected. Does
// nothing when slug is empty.
func arm(slug string) {
	if slug == "" {
		return
	}
	writeStateFile(armedFile(slug), []byte(fmt.Sprintf(`{"at":%q}`, time.Now().Format(time.RFC3339))))
}

// isArmed reports whether arm(slug) has been called and not since reset.
func isArmed(slug string) bool {
	if slug == "" {
		return false
	}
	return fileExists(armedFile(slug))
}

// recordRead marks that a session's hook has seen a real Read of the file
// named by key (one of "brief", "profile", "exemplars"). Does nothing
// when slug is empty.
func recordRead(slug, key string) {
	if slug == "" {
		return
	}
	writeStateFile(readMarkFile(slug, key), nil)
}

// hasRead reports whether recordRead(slug, key) has been called and not
// since reset.
func hasRead(slug, key string) bool {
	if slug == "" {
		return false
	}
	return fileExists(readMarkFile(slug, key))
}

// markSetupOffered records that this session's first prompt has already
// added prompt's setup-offer context, so later prompts in the same
// session don't repeat it. Does nothing when slug is empty.
func markSetupOffered(slug string) {
	if slug == "" {
		return
	}
	writeStateFile(setupOfferedFile(slug), nil)
}

// setupOffered reports whether markSetupOffered(slug) has been called and
// not since reset.
func setupOffered(slug string) bool {
	if slug == "" {
		return false
	}
	return fileExists(setupOfferedFile(slug))
}

// documentPendingTimeFormat is receipt.go's own millisecond-precision
// format, not arm's plain time.RFC3339 (seconds only): stop.go compares
// this mark against a receipt's millisecond-precision file-name
// timestamp, and a mark and a receipt landing in the same second would
// otherwise compare equal or backwards.
const documentPendingTimeFormat = "2006-01-02T15:04:05.000Z"

// markDocumentPending records that a document request has been detected
// in this session, with the time, so stop.go's Stop check can tell
// whether a later structure-check receipt covers it. Does nothing when
// slug is empty.
func markDocumentPending(slug string) {
	if slug == "" {
		return
	}
	// A new document starts fresh: without this, the attempt and
	// plan-attempt marks are safe either way (stop.go time-guards both
	// against this new pendingAt), but outlineGraceUsed is a plain flag
	// with no time of its own, so an earlier document's spent grace
	// would otherwise block this one's own first, legitimate outline
	// pause instead of granting it (review finding).
	clearDocumentAttempt(slug)
	clearDocumentPlanAttempt(slug)
	clearOutlineGrace(slug)
	writeStateFile(documentPendingFile(slug), []byte(fmt.Sprintf(`{"at":%q}`, time.Now().UTC().Format(documentPendingTimeFormat))))
}

// documentPendingAt reports the time markDocumentPending(slug) last ran,
// and whether it has (and not since reset or clearDocumentPending).
func documentPendingAt(slug string) (time.Time, bool) {
	if slug == "" {
		return time.Time{}, false
	}
	b, err := os.ReadFile(documentPendingFile(slug))
	if err != nil {
		return time.Time{}, false
	}
	var v struct {
		At string `json:"at"`
	}
	if json.Unmarshal(b, &v) != nil {
		return time.Time{}, false
	}
	t, err := time.Parse(documentPendingTimeFormat, v.At)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// clearDocumentPending removes the pending-document mark: on reset, and
// once stop.go finds a structure-check receipt newer than it.
func clearDocumentPending(slug string) {
	if slug == "" {
		return
	}
	os.Remove(documentPendingFile(slug))
}

// markDocumentAttempt records that this session itself just called one
// of Byline's own check tools about a document plan, with the time.
// Does nothing when slug is empty.
func markDocumentAttempt(slug string) {
	if slug == "" {
		return
	}
	writeStateFile(documentAttemptFile(slug), []byte(fmt.Sprintf(`{"at":%q}`, time.Now().UTC().Format(documentPendingTimeFormat))))
}

// documentAttemptAt reports the time markDocumentAttempt(slug) last ran,
// and whether it has (and not since reset or clearDocumentAttempt).
func documentAttemptAt(slug string) (time.Time, bool) {
	if slug == "" {
		return time.Time{}, false
	}
	b, err := os.ReadFile(documentAttemptFile(slug))
	if err != nil {
		return time.Time{}, false
	}
	var v struct {
		At string `json:"at"`
	}
	if json.Unmarshal(b, &v) != nil {
		return time.Time{}, false
	}
	t, err := time.Parse(documentPendingTimeFormat, v.At)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// clearDocumentAttempt removes the document-attempt mark: on reset, and
// once stop.go has used it to clear a pending mark.
func clearDocumentAttempt(slug string) {
	if slug == "" {
		return
	}
	os.Remove(documentAttemptFile(slug))
}

// documentPlanAttemptFile names the mark that records this session has
// called the plan check (only) about a document, with the time. Unlike
// documentAttemptFile, a plan-check call never produces a matching
// structure-check receipt, so stop.go tracks it separately: on its own
// it earns one paused turn-end, not the usual false-arm clear (review
// finding).
func documentPlanAttemptFile(slug string) string {
	return filepath.Join(paths.StateDir(), slug+".document-plan-attempt")
}

// markDocumentPlanAttempt records that this session itself just called
// Byline's plan-check tool about a document, with the time. Does
// nothing when slug is empty.
func markDocumentPlanAttempt(slug string) {
	if slug == "" {
		return
	}
	writeStateFile(documentPlanAttemptFile(slug), []byte(fmt.Sprintf(`{"at":%q}`, time.Now().UTC().Format(documentPendingTimeFormat))))
}

// documentPlanAttemptAt reports the time markDocumentPlanAttempt(slug)
// last ran, and whether it has (and not since reset or
// clearDocumentPlanAttempt).
func documentPlanAttemptAt(slug string) (time.Time, bool) {
	if slug == "" {
		return time.Time{}, false
	}
	b, err := os.ReadFile(documentPlanAttemptFile(slug))
	if err != nil {
		return time.Time{}, false
	}
	var v struct {
		At string `json:"at"`
	}
	if json.Unmarshal(b, &v) != nil {
		return time.Time{}, false
	}
	t, err := time.Parse(documentPendingTimeFormat, v.At)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// clearDocumentPlanAttempt removes the plan-attempt mark: on reset, and
// whenever stop.go clears the pending mark it belongs to.
func clearDocumentPlanAttempt(slug string) {
	if slug == "" {
		return
	}
	os.Remove(documentPlanAttemptFile(slug))
}

// documentOutlineGraceFile names the mark that records stop.go has
// already let one turn end on a plan-check-only attempt (the model
// pausing after an outline, per documentStopReason). One grace per
// pending document: a second plan-check pause without a real check in
// between blocks like any other unmet attempt.
func documentOutlineGraceFile(slug string) string {
	return filepath.Join(paths.StateDir(), slug+".document-outline-grace")
}

// markOutlineGraceUsed records that this session's one plan-check pause
// has been spent. Does nothing when slug is empty.
func markOutlineGraceUsed(slug string) {
	if slug == "" {
		return
	}
	writeStateFile(documentOutlineGraceFile(slug), nil)
}

// outlineGraceUsed reports whether markOutlineGraceUsed(slug) has been
// called and not since reset.
func outlineGraceUsed(slug string) bool {
	if slug == "" {
		return false
	}
	return fileExists(documentOutlineGraceFile(slug))
}

// clearOutlineGrace removes the outline-grace mark: on reset, and
// whenever stop.go clears the pending mark it belongs to.
func clearOutlineGrace(slug string) {
	if slug == "" {
		return
	}
	os.Remove(documentOutlineGraceFile(slug))
}

// resetSession clears a session's armed mark, its pending-document mark
// and its three read marks, on startup and clear.
func resetSession(slug string) {
	if slug == "" {
		return
	}
	os.Remove(armedFile(slug))
	os.Remove(setupOfferedFile(slug))
	os.Remove(promptLogFile(slug))
	clearDocumentPending(slug)
	clearDocumentAttempt(slug)
	clearDocumentPlanAttempt(slug)
	clearOutlineGrace(slug)
	for _, key := range []string{"brief", "profile", "exemplars"} {
		os.Remove(readMarkFile(slug, key))
	}
}

// isSessionMark reports whether name is one of the gate's own session
// marks under paths.StateDir(): an armed file (slug+".armed"), a read
// mark (slug+".read-"+key), a setup-offered file
// (slug+".setup-offered"), a pending-document file
// (slug+".document-pending"), a document-attempt file
// (slug+".document-attempt"), a plan-attempt file
// (slug+".document-plan-attempt"), an outline-grace file
// (slug+".document-outline-grace"), or a prompt-log file
// (slug+promptLogSuffix). pruneState touches only these, never another
// file something else in Byline put in state/, such as rules-saved (M1).
func isSessionMark(name string) bool {
	return strings.HasSuffix(name, ".armed") || strings.Contains(name, ".read-") ||
		strings.HasSuffix(name, ".setup-offered") || strings.HasSuffix(name, ".document-pending") ||
		strings.HasSuffix(name, ".document-attempt") || strings.HasSuffix(name, ".document-plan-attempt") ||
		strings.HasSuffix(name, ".document-outline-grace") || strings.HasSuffix(name, promptLogSuffix)
}

// pruneDir removes every entry in dir older than maxAge for which
// prunable reports true. Does nothing, without error, when dir doesn't
// exist yet.
func pruneDir(dir string, maxAge time.Duration, prunable func(name string) bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		if !prunable(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// pruneState removes the gate's own session marks (see isSessionMark)
// under paths.StateDir() older than maxAge, and nothing else (M1).
func pruneState(maxAge time.Duration) {
	pruneDir(paths.StateDir(), maxAge, isSessionMark)
}

// pruneReceipts removes every structure-check receipt older than maxAge,
// so ~/.byline/receipts doesn't keep every checked message's words
// forever when only the last receiptLifetime is ever read back (M7).
func pruneReceipts(maxAge time.Duration) {
	pruneDir(paths.ReceiptsDir(), maxAge, func(string) bool { return true })
}
