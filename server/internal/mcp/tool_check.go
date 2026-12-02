package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"byline/internal/gate"
)

func lintTool() Tool {
	return Tool{
		Name:        "byline_lint",
		Description: "Checks text against Byline's writing rules: banned strings and structural patterns.",
		Args:        []Arg{{"text", "string", true}},
		Handler: func(args map[string]any) (any, error) {
			set, warning, err := currentRules()
			if err != nil {
				return nil, friendlyStateError(err)
			}
			violations := runLint(set, args["text"].(string))
			var out any = violations
			if len(violations) == 0 {
				out = []any{}
			}
			return withWarning(map[string]any{"clean": len(violations) == 0, "violations": out}, warning), nil
		},
	}
}

func factlintTool() Tool {
	return Tool{
		Name:        "byline_factlint",
		Description: "Checks a draft's claims (numbers, counts, quotes, names) against its source, flagging ones the source doesn't support.",
		Args:        []Arg{{"draft", "string", true}, {"source", "string", true}},
		Handler: func(args map[string]any) (any, error) {
			set, warning, err := currentRules()
			if err != nil {
				return nil, friendlyStateError(err)
			}
			flags := runFactlint(set, args["draft"].(string), args["source"].(string))
			var out any = flags
			if len(flags) == 0 {
				out = []any{}
			}
			return withWarning(map[string]any{"clean": len(flags) == 0, "flags": out}, warning), nil
		},
	}
}

func draftcheckTool() Tool {
	return Tool{
		Name:        "byline_draftcheck",
		Description: "Checks a drafted comm or document against its plan: cut content revived, a section answering no reader question, over budget, added persuasion, and, for a document, its genre's required sections, length and bullet rules.",
		Args:        []Arg{{"draft", "string", true}, {"spec", "object", true}},
		Handler: func(args map[string]any) (any, error) {
			specBytes, err := json.Marshal(args["spec"])
			if err != nil {
				return nil, err
			}
			r, err := runDraftcheck(args["draft"].(string), specBytes)
			if err != nil {
				return nil, err
			}
			checks := make([]map[string]any, len(r.Checks))
			for i, c := range r.Checks {
				checks[i] = map[string]any{"name": c.Name, "pass": c.Pass, "detail": c.Detail, "advisory": c.Advisory}
			}
			return map[string]any{
				"pass":            r.Pass,
				"reader":          r.Reader,
				"words":           r.Words,
				"checks":          checks,
				"receipt_written": r.Pass,
			}, nil
		},
	}
}

// readCappedFile reads path the way byline_check's draft_path and
// source_paths both do: a regular file, UTF-8, no larger than
// MaxMessageBytes (the server's own per-message cap, so one file can
// never carry more than a single JSON-RPC message itself could), and
// carrying no hidden character -- the same check checkStringsIn already
// runs on an inline string argument (byline_draftcheck's own "draft"),
// so a drafted file can't clear the combined check and the send gate by
// going through the file path instead of the string one (review
// finding). Every failure is a plain sentence naming path, never a raw
// os.PathError.
func readCappedFile(path string) (string, error) {
	info, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		return "", fmt.Errorf("%s doesn't exist.", path)
	case err != nil:
		return "", fmt.Errorf("Byline can't read %s: %v.", path, err)
	case !info.Mode().IsRegular():
		return "", fmt.Errorf("%s isn't a regular file.", path)
	case info.Size() > MaxMessageBytes:
		return "", fmt.Errorf("%s is too large for Byline to read (over %d bytes).", path, MaxMessageBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("Byline can't read %s: %v.", path, err)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%s isn't valid UTF-8 text.", path)
	}
	text := string(data)
	if r := hiddenChar(text); r != 0 {
		return "", fmt.Errorf("%s holds a hidden character (U+%04X) that can disguise what it says. Remove it and try again.", path, r)
	}
	return text, nil
}

func checkTool() Tool {
	return Tool{
		Name:        "byline_check",
		Description: "Checks a drafted file in one pass -- the combined check: the phrase check, the fact check against source files, Byline's own record of the person's request, and source_text (when given), and the structure check against plan -- the one pass record byline_draftcheck itself would write, written exactly the same way. source_text is the model's own notes, not a real source: a finding that rests only on it comes back tagged model_supplied.",
		Args:        []Arg{{"draft_path", "string", true}, {"spec", "object", true}, {"source_paths", "array", false}, {"source_text", "string", false}},
		Handler: func(args map[string]any) (any, error) {
			set, warning, err := currentRules()
			if err != nil {
				return nil, friendlyStateError(err)
			}

			draft, err := readCappedFile(args["draft_path"].(string))
			if err != nil {
				return nil, err
			}

			var sourcePaths []string
			if raw, ok := args["source_paths"]; ok {
				if !isStringList(raw) {
					return nil, fmt.Errorf(`"source_paths" must be a list of strings.`)
				}
				sourcePaths = stringsFromAny(raw)
			}
			var realSources []string
			for _, p := range sourcePaths {
				text, err := readCappedFile(p)
				if err != nil {
					return nil, err
				}
				realSources = append(realSources, text)
			}
			// Byline's own prompt hook already saw the person's real
			// request; add it as a source itself (change 2), rather than
			// trust the model's own retelling of it in source_text, which
			// let the model launder an invented "decision" as support for
			// itself (W3).
			if req, ok := gate.LatestPersonRequest(); ok {
				realSources = append(realSources, req)
			}
			var modelNotes string
			if t, ok := args["source_text"].(string); ok {
				modelNotes = strings.TrimSpace(t)
			}

			violations := runLint(set, draft)
			var violationsOut any = violations
			if len(violations) == 0 {
				violationsOut = []any{}
			}
			phrase := map[string]any{"clean": len(violations) == 0, "violations": violationsOut}

			var facts any
			if len(realSources) == 0 && modelNotes == "" {
				facts = map[string]any{"skipped": "no sources given"}
			} else {
				flags := runFactlintWithSource(set, draft, strings.Join(realSources, "\n\n"), modelNotes)
				var flagsOut any = flags
				if len(flags) == 0 {
					flagsOut = []any{}
				}
				facts = map[string]any{"clean": len(flags) == 0, "flags": flagsOut}
				// On a document the fact check's literal matching raises many
				// false alarms, so its findings are notes to review once, not
				// something to fix and re-check (the writer's own trace of
				// each fact is the real check).
				if spec, ok := args["spec"].(map[string]any); ok && spec["kind"] == "document" {
					facts.(map[string]any)["notes_only"] = true
				}
			}

			specBytes, err := json.Marshal(args["spec"])
			if err != nil {
				return nil, err
			}
			r, err := runDraftcheck(draft, specBytes)
			if err != nil {
				return nil, err
			}

			return withWarning(map[string]any{
				"pass":            r.Pass,
				"receipt_written": r.Pass,
				"words":           r.Words,
				"phrase":          phrase,
				"facts":           facts,
				"structure":       map[string]any{"pass": r.Pass, "checks": checksToJSON(r.Checks)},
			}, warning), nil
		},
	}
}

func planCheckTool() Tool {
	return Tool{
		Name:        "byline_plan_check",
		Description: "Checks a plan before any draft exists: kind and genre, reader, reader questions, the section map, and the budget -- so a planning mistake byline_draftcheck would otherwise only catch after a full draft is caught here first. Never writes a pass record.",
		Args:        []Arg{{"spec", "object", true}},
		Handler: func(args map[string]any) (any, error) {
			specBytes, err := json.Marshal(args["spec"])
			if err != nil {
				return nil, err
			}
			pass, checks, err := runPlanCheck(specBytes)
			if err != nil {
				return nil, err
			}
			return map[string]any{"pass": pass, "checks": checksToJSON(checks)}, nil
		},
	}
}

// notMeasuredMsg is voice/cli.go's own line for a Result.NotMeasured
// score (I3): never zeros presented as a score, before setup has run.
const notMeasuredMsg = "Byline hasn't measured this person's voice yet; setup does that."

func voicecheckTool() Tool {
	return Tool{
		Name:        "byline_voicecheck",
		Description: "Scores text against the person's voice target: contractions, I/you rate, sentence rhythm, comma chains.",
		Args:        []Arg{{"text", "string", true}},
		Handler: func(args map[string]any) (any, error) {
			set, warning, err := currentRules()
			if err != nil {
				return nil, friendlyStateError(err)
			}
			r := runVoiceScore(set, args["text"].(string))
			if r.NotMeasured {
				return withWarning(map[string]any{"not_measured": true, "message": notMeasuredMsg}, warning), nil
			}
			return withWarningOn(r, warning), nil
		},
	}
}
