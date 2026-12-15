package draftcheck

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"byline/internal/paths"
	"byline/internal/textutil"
)

// Receipt is what WriteReceipt writes on a pass, and what the PreToolUse
// gate later reads back to prove this exact draft was checked: the gate
// matches on >=90% of these words being present in the outgoing message,
// within a 60-minute lifetime, requiring at least 6 words, and on every
// negation and number in the receipt being in the message too, with none
// added. The words are textutil.ReceiptWords of MessageText, the same
// text the gate reads from the outgoing message, so markup and a
// signature never count. Session is the session the check ran in; the
// gate accepts only a receipt from its own session.
type Receipt struct {
	Format  int    `json:"format,omitempty"`
	Session string `json:"session,omitempty"`
	// Findings are the phrase and fact findings still open when the check
	// passed; recorded, never a reason to withhold the receipt.
	Findings []string `json:"findings,omitempty"`
	Draft    string   `json:"draft"`
	Spec     string   `json:"spec"`
	At       string   `json:"at"`
	Words    []string `json:"words"`
	Kind     string   `json:"kind,omitempty"` // the spec's kind; the Stop check clears a pending document only on "document"
}

// WriteReceipt writes a receipt for text under paths.ReceiptsDir()
// (folder mode 0700, file mode 0600), named
// "<now.UnixMilli()>-<6 random digits>.json", and returns its path.
// draftPath and specPath are empty when Run wrote it, filled in when the
// CLI did.
func WriteReceipt(draftPath, specPath, text, kind string, now time.Time) (string, error) {
	return WriteSessionReceipt(draftPath, specPath, text, kind, "", nil, now)
}

// ReceiptFormat is the current Receipt.Format. The gate ignores a receipt
// of an older format: its words dropped negations and numbers.
const ReceiptFormat = 2

// WriteSessionReceipt is WriteReceipt for a check that ran in session
// (a gate session slug; "" when the app gives none), recording findings.
func WriteSessionReceipt(draftPath, specPath, text, kind, session string, findings []string, now time.Time) (string, error) {
	dir := paths.ReceiptsDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	rec := Receipt{Draft: draftPath, Spec: specPath, At: now.UTC().Format("2006-01-02T15:04:05.000Z"), Words: textutil.ReceiptWords(MessageText(text)), Kind: kind, Format: ReceiptFormat, Session: session, Findings: findings}
	b, err := json.Marshal(rec)
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("%d-%06d.json", now.UnixMilli(), rand.Intn(1000000))
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return "", err
	}
	return p, nil
}
