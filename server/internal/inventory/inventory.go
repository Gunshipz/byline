// Package inventory implements "byline-mcp inventory [--json]": a read-only
// report of every Byline copy on this computer, so a tester can run it before
// and after an install and send the output instead of a screenshot. It
// changes nothing. It never reads a voice file, and from a config file it
// reads only Byline's own command path and entry name, never another
// server's entry.
package inventory

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"

	"byline/internal/version"
)

// Env is everything Run needs from the computer, so tests never touch the
// real one. Nothing in this package reads the real home folder or
// environment except RunCLI, which fills Env in.
type Env struct {
	Getenv  func(string) string
	Home    string
	GOOS    string // "windows" picks the Windows helper path
	Self    string // path of the running byline-mcp
	Version string // its version
}

// Item is one line of the report.
type Item struct {
	Name    string `json:"name"`
	Found   bool   `json:"found"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// RunCLI is the "inventory" mode against the real computer.
func RunCLI(args []string, stdout, stderr io.Writer) int {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(stderr, "byline: can't find your home folder, so there's nothing to report on")
		return 1
	}
	self, err := os.Executable()
	if err != nil {
		self = os.Args[0]
	}
	return Run(args, Env{Getenv: os.Getenv, Home: home, GOOS: runtime.GOOS, Self: self, Version: version.Version()}, stdout, stderr)
}

// Run prints the report, one line per item or, with --json, one JSON
// object. It exits 0 whenever the report printed, however much is missing.
func Run(args []string, e Env, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("byline-mcp inventory", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print one JSON object instead of one line per item")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "usage: byline-mcp inventory [--json]")
		return 2
	}
	items := Collect(e)
	if err := printReport(stdout, items, *asJSON); err != nil {
		fmt.Fprintln(stderr, "byline: could not write the report:", err)
		return 1
	}
	return 0
}

// printReport prints the report, and returns the first write error so a closed or
// full stdout is not mistaken for a report that printed.
func printReport(w io.Writer, items []Item, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Items []Item `json:"items"`
		}{items})
	}
	for _, it := range items {
		if _, err := fmt.Fprintln(w, line(it)); err != nil {
			return err
		}
	}
	return nil
}

// line renders an item as "name: found|not found[, version V][, detail][, path]".
func line(it Item) string {
	s := it.Name + ": not found"
	if it.Found {
		s = it.Name + ": found"
	}
	if it.Version != "" {
		s += ", version " + it.Version
	}
	if it.Detail != "" {
		s += ", " + it.Detail
	}
	if it.Path != "" {
		s += ", " + it.Path
	}
	return s
}

// Collect gathers every item, reading only metadata, Byline's own skill.json
// versions, and Byline's own command path and entry key from config files.
func Collect(e Env) []Item {
	if e.Version == "" {
		e.Version = "unknown"
	}
	items := []Item{{Name: "this binary", Found: true, Path: e.Self, Version: e.Version}}
	items = append(items, pluginItems(e)...)
	items = append(items, voiceItems(e)...)
	return items
}

func skillRel() string { return filepath.Join("skills", version.SkillID, "skill.json") }

// isFile is true only for a regular file (a link to one counts), so a named
// pipe or device a person left at one of these paths is never opened: opening
// a pipe with no writer would hang the report.
func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// readJSON reads a JSON file (a leading UTF-8 BOM is allowed) into v.
func readJSON(path string, v any) bool {
	if !isFile(path) {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), v) == nil
}

// skillVersion is the "version" in a skill.json, or "unknown".
func skillVersion(path string) string {
	var m struct {
		Version string `json:"version"`
	}
	if !readJSON(path, &m) || m.Version == "" {
		return "unknown"
	}
	return m.Version
}

// skillItem reports a skill.json file and its version.
func skillItem(name, path string) Item {
	if !isFile(path) {
		return Item{Name: name, Path: path}
	}
	return Item{Name: name, Found: true, Path: path, Version: skillVersion(path)}
}

// pluginItems reports every copy of the plugin Claude Code installed from
// this repo's marketplace, one per version folder, oldest first. Claude
// Code keeps its folder at CLAUDE_CONFIG_DIR when that is set.
func pluginItems(e Env) []Item {
	cfg := filepath.Join(e.Home, ".claude")
	if v := e.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		cfg = v
	}
	pattern := filepath.Join(cfg, "plugins", "cache", "byline", "byline", "*", skillRel())
	paths, _ := filepath.Glob(pattern)
	sort.Strings(paths)
	if len(paths) == 0 {
		return []Item{{Name: "Claude Code plugin", Path: pattern}}
	}
	items := make([]Item, 0, len(paths))
	for _, p := range paths {
		items = append(items, skillItem("Claude Code plugin", p))
	}
	return items
}

// voiceItems reports the voice folder and which of its three files exist.
// It only asks whether each exists; it never opens one.
func voiceItems(e Env) []Item {
	dir := filepath.Join(e.Home, ".byline")
	if v := e.Getenv("BYLINE_HOME"); v != "" { // same rule as paths.Home
		if abs, err := filepath.Abs(v); err == nil {
			dir = abs
		} else {
			dir = filepath.Clean(v)
		}
	}
	items := []Item{{Name: "Voice folder", Found: isDir(dir), Path: dir}}
	for _, f := range []string{"brief.md", "profile.md", "exemplars.md"} {
		p := filepath.Join(dir, f)
		items = append(items, Item{Name: "Voice file " + f, Found: isFile(p), Path: p})
	}
	return items
}
