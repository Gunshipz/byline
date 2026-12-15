package version

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// staleCheckTimeout is how long StaleServerNotice waits for the binary on
// disk to name its version.
var staleCheckTimeout = 2 * time.Second

// StaleServerNotice is StaleServer plus a period when the byline-mcp binary
// now at exe (the running server's own path) names a newer version than
// ours, the running one: the plugin was updated on disk while this process
// kept running, so its checks are the old version's, and the send gate may
// refuse what they write. "" when it is not newer, can't be run or read, or
// exe isn't a byline-mcp binary (a go test binary is named <package>.test,
// and running it with "version" would run its tests).
//
// shortcut: this only sees a binary replaced in place at exe's own path; a
// plugin that installs each version in a new folder leaves the old binary
// where it was, so this stays silent there and the send gate's deny says it.
// It is also silent on Windows: a running .exe can't be replaced in place, so
// the notice could almost never fire, and a console child under a GUI host
// can flash a window.
func StaleServerNotice(exe, ours string) string {
	// On Linux a binary replaced by a rename install is reported as "<path> (deleted)".
	exe = strings.TrimSuffix(exe, " (deleted)")
	base := filepath.Base(exe)
	if runtime.GOOS == "windows" || !strings.HasPrefix(base, "byline-mcp") || strings.Contains(base, ".test") || !versionRe.MatchString(ours) {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), staleCheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "version")
	// A child that keeps stdout open must not hold us past the limit.
	cmd.WaitDelay = 500 * time.Millisecond
	out, err := cmd.Output()
	f := strings.Fields(string(out))
	if err != nil || len(f) != 2 || f[0] != "byline-mcp" || !versionRe.MatchString(f[1]) || Compare(f[1], ours) <= 0 {
		return ""
	}
	return StaleServer + "."
}
