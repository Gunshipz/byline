package rules

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// Set is the merged rule set: the core rules Byline ships plus a person's
// own my-rules.json on top.
type Set struct {
	CoreVersion    string
	PersonalSaved  string
	Families       []Family
	Rules          []Rule
	SignatureLines []string
	KnownNames     []string
	Warnings       []string
	// Document is set by the check tool on a copy of the set when the draft's
	// kind is document: a document has a byline, not a sign-off, so only an
	// ending made of SignatureLines is a signature (textutil.ClosingBlock).
	Document bool
	// TeamName is the base name of the team rules file merged between core
	// and the person's rules; empty when there is none.
	TeamName string
	core     []Rule
	voice    Object
}

// Active returns the merged rules with Retired false, in order.
func (s *Set) Active() []Rule {
	var out []Rule
	for _, r := range s.Rules {
		if !r.Retired {
			out = append(out, r)
		}
	}
	return out
}

// Core returns the core rules exactly as loaded, retired rules included.
func (s *Set) Core() []Rule {
	return s.core
}

// VoiceTarget returns the merged voice target, decoded; an empty map
// (never nil) for a zero Set.
func (s *Set) VoiceTarget() map[string]any {
	out := map[string]any{}
	for _, kv := range s.voice {
		var v any
		if err := json.Unmarshal(kv.Value, &v); err != nil {
			continue
		}
		out[kv.Key] = v
	}
	return out
}

// Merge builds the merged Set from core and a person's my-rules.json. It
// validates my, not core; a nil my means empty.
func Merge(core *Core, my *MyRules) (*Set, error) {
	return MergeLayers(core, nil, my)
}

// ValidateTeamRules checks a team rules file. It has the same schema as
// my-rules.json, except that signature_lines belong to one writer and are
// refused here.
func ValidateTeamRules(core *Core, team *MyRules) error {
	err := ValidateMyRules(core, team)
	if len(team.SignatureLines) > 0 {
		err = errors.Join(err, errors.New("signature_lines: a team file can't set a writer's sign-off; put it in my-rules.json"))
	}
	return err
}

// MergeLayers builds the merged Set in the order core, team, personal. A
// nil team or my means empty. Both layers are validated; the personal layer
// is validated against the core rules plus the ones the team added, so it
// can switch off or extend a team rule.
func MergeLayers(core *Core, team, my *MyRules) (*Set, error) {
	if my == nil {
		my = &MyRules{}
	}
	if team != nil {
		if err := ValidateTeamRules(core, team); err != nil {
			return nil, fmt.Errorf("team rules: %w", err)
		}
		view := *core
		view.Rules = append(append([]Rule(nil), core.Rules...), team.AddRules...)
		if err := ValidateMyRules(&view, my); err != nil {
			return nil, err
		}
	} else if err := ValidateMyRules(core, my); err != nil {
		return nil, err
	}

	// 1. Copy the core rules in core order, each with its own Strings
	// slice so later steps never mutate core's.
	rules := make([]Rule, len(core.Rules))
	for i, r := range core.Rules {
		rules[i] = r
		rules[i].Strings = append([]string(nil), r.Strings...)
	}

	var warnings []string

	layers := []*MyRules{my}
	if team != nil {
		layers = []*MyRules{team, my}
	}
	for _, layer := range layers {
		rules, warnings = applyLayer(rules, layer, warnings)
	}

	sort.Strings(warnings)

	voice := core.VoiceTarget
	if team != nil {
		voice = mergeVoiceTarget(voice, team.VoiceTarget)
	}
	voice = mergeVoiceTarget(voice, my.VoiceTarget)

	s := &Set{
		CoreVersion:    core.Version,
		Families:       core.Families,
		Rules:          rules,
		SignatureLines: my.SignatureLines,
		KnownNames:     mergeNames(team, my),
		Warnings:       warnings,
		core:           core.Rules,
		voice:          voice,
	}
	return s, nil
}

// applyLayer applies one layer's add_rules, add_strings, switch_off and
// replace_examples, in that order, to rules.
func applyLayer(rules []Rule, my *MyRules, warnings []string) ([]Rule, []string) {
	// add_rules: append in file order.
	for _, r := range my.AddRules {
		r.Strings = append([]string(nil), r.Strings...)
		rules = append(rules, r)
	}

	// 3. add_strings: append to the target rule, skipping strings
	// already there (case-insensitive). A retired core rule loses its
	// core strings and is no longer retired.
	for i := range rules {
		strs, ok := my.AddStrings[rules[i].ID]
		if !ok {
			continue
		}
		wasRetired := rules[i].Retired
		if wasRetired {
			rules[i].Strings = nil
			rules[i].Retired = false
		}
		for _, s := range strs {
			if indexFold(rules[i].Strings, s) < 0 {
				rules[i].Strings = append(rules[i].Strings, s)
			}
		}
		if len(rules[i].Strings) > 0 {
			rules[i].offAsWhole = false
		}
		if wasRetired {
			warnings = append(warnings, fmt.Sprintf(`rule %q is retired in core; only your own strings for it still apply`, rules[i].ID))
		}
	}

	// 4. switch_off: remove the string from the target rule
	// (case-insensitive); a no-op on a retired rule.
	for i := range rules {
		offs, ok := my.SwitchOff[rules[i].ID]
		if !ok || rules[i].Retired {
			continue
		}
		hadStrings := len(rules[i].Strings) > 0
		for _, o := range offs {
			j := indexFold(rules[i].Strings, o.String)
			if j < 0 {
				warnings = append(warnings, fmt.Sprintf(`switch_off: rule %q has no string %q`, rules[i].ID, o.String))
				continue
			}
			rules[i].Strings = append(rules[i].Strings[:j], rules[i].Strings[j+1:]...)
		}
		// Every string switched off: a string-only rule is off as a whole,
		// so the brief mustn't list it by name as a judgment ban.
		if hadStrings && len(rules[i].Strings) == 0 && rules[i].Structural == "" {
			rules[i].offAsWhole = true
		}
	}

	// 5. replace_examples: replace bad and/or good, each only when
	// non-empty.
	for i := range rules {
		ex, ok := my.ReplaceExamples[rules[i].ID]
		if !ok {
			continue
		}
		if ex.Bad != "" {
			rules[i].Bad = ex.Bad
		}
		if ex.Good != "" {
			rules[i].Good = ex.Good
		}
	}

	return rules, warnings
}

// mergeNames joins the team's known names and the person's, team first.
func mergeNames(team, my *MyRules) []string {
	var out []string
	if team != nil {
		out = append(out, team.KnownNames...)
	}
	return append(out, my.KnownNames...)
}

// mergeVoiceTarget merges my over core, per key: core keys keep core
// order, with the person's value where given; the person's new keys
// follow in file order.
func mergeVoiceTarget(core, my Object) Object {
	override := map[string]json.RawMessage{}
	for _, kv := range my {
		override[kv.Key] = kv.Value
	}

	seen := map[string]bool{}
	var out Object
	for _, kv := range core {
		v := kv.Value
		if ov, ok := override[kv.Key]; ok {
			v = ov
		}
		out = append(out, KV{Key: kv.Key, Value: v})
		seen[kv.Key] = true
	}
	for _, kv := range my {
		if seen[kv.Key] {
			continue
		}
		out = append(out, kv)
		seen[kv.Key] = true
	}
	return out
}

// indexFold returns the index of the first string in list that equals s
// case-insensitively, or -1.
func indexFold(list []string, s string) int {
	for i, v := range list {
		if strings.EqualFold(v, s) {
			return i
		}
	}
	return -1
}

// load reads core rules from fsys and personal (nil meaning empty) and
// returns the merged Set. Task 1.4's Load wraps this.
func load(core fs.FS, personal []byte) (*Set, error) {
	return loadLayers(core, nil, "", personal)
}

// loadLayers is load with a team layer: team is the team file's bytes (nil
// meaning none) and teamName its base name, shown in the brief.
func loadLayers(core fs.FS, team []byte, teamName string, personal []byte) (*Set, error) {
	c, err := LoadCore(core)
	if err != nil {
		return nil, err
	}
	var my *MyRules
	if personal != nil {
		my, err = ParseMyRules(personal)
		if err != nil {
			return nil, err
		}
	}
	var tm *MyRules
	if team != nil {
		tm, err = ParseMyRules(team)
		if err != nil {
			return nil, fmt.Errorf("team rules: %w", err)
		}
	}
	set, err := MergeLayers(c, tm, my)
	if err == nil && tm != nil {
		set.TeamName = teamName
	}
	return set, err
}
