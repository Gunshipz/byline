package version

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// fakeBinary writes a shell script named name that stands in for the
// byline-mcp binary on disk, and returns its path.
func fakeBinary(t *testing.T, name, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in binary is a shell script")
	}
	p := filepath.Join(t.TempDir(), name)
	writeFile(t, p, "#!/bin/sh\n"+body+"\n")
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStaleServerNotice(t *testing.T) {
	// The first exec of a new file can take over 2 s under load; the short
	// limit is tested on its own below.
	old := staleCheckTimeout
	staleCheckTimeout = 30 * time.Second
	defer func() { staleCheckTimeout = old }()
	const sentence = "Byline was updated while this app was open, so its check tool is still the old version; " +
		"reconnect Byline (in Claude Code, type /mcp, pick Byline, choose Reconnect) or restart the app."
	say := func(v string) string { return "echo 'byline-mcp " + v + "'" }
	for _, c := range []struct {
		name, bin, body, ours, want string
	}{
		{"binary on disk is newer", "byline-mcp-darwin-arm64", say("1.4.0"), "1.3.1", sentence},
		{"same version", "byline-mcp", say("1.3.1"), "1.3.1", ""},
		{"binary on disk is older", "byline-mcp", say("1.3.0"), "1.3.1", ""},
		{"unreadable answer", "byline-mcp", "echo hello", "1.3.1", ""},
		{"the binary fails", "byline-mcp", "exit 3", "1.3.1", ""},
		{"our own version unknown", "byline-mcp", say("1.4.0"), "", ""},
		// A go test binary is named <pkg>.test; running it with "version" would run the tests.
		{"not a byline-mcp binary", "mcp.test", say("1.4.0"), "1.3.1", ""},
		{"byline-mcp's own test binary", "byline-mcp.test", say("1.4.0"), "1.3.1", ""},
	} {
		want(t, StaleServerNotice(fakeBinary(t, c.bin, c.body), c.ours), c.want)
	}
	want(t, StaleServerNotice(filepath.Join(t.TempDir(), "byline-mcp"), "1.3.1"), "") // gone from disk
	// Linux names a running binary that an install replaced "<path> (deleted)".
	want(t, StaleServerNotice(fakeBinary(t, "byline-mcp", say("1.4.0"))+" (deleted)", "1.3.1"), sentence)
}

// A stuck binary's child can keep stdout open after the binary itself is
// killed at the limit; the call must still return soon after the limit, not
// when that child exits (review-gate.md, second pass).
func TestStaleServerNotice_ChildHoldingStdoutIsGivenUp(t *testing.T) {
	old := staleCheckTimeout
	// The limit leaves the shell time to start both sleeps before it is killed.
	staleCheckTimeout = 500 * time.Millisecond
	defer func() { staleCheckTimeout = old }()
	start := time.Now()
	want(t, StaleServerNotice(fakeBinary(t, "byline-mcp", "sleep 6 &\nsleep 6"), "1.3.1"), "")
	if time.Since(start) > 3*time.Second {
		t.Fatalf("status waited %v on a child that holds stdout open", time.Since(start))
	}
}

func TestStaleServerNotice_SlowBinaryIsGivenUp(t *testing.T) {
	old := staleCheckTimeout
	staleCheckTimeout = 100 * time.Millisecond
	defer func() { staleCheckTimeout = old }()
	start := time.Now()
	want(t, StaleServerNotice(fakeBinary(t, "byline-mcp", "exec sleep 5"), "1.3.1"), "")
	if time.Since(start) > 3*time.Second {
		t.Fatal("status must not wait on a stuck binary")
	}
}
