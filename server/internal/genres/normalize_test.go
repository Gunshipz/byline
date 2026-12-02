package genres

import "testing"

func TestNormalizeHeading(t *testing.T) {
	cases := map[string]string{
		"Purpose":                     "purpose",
		"  Purpose  ":                 "purpose",
		"1. Purpose":                  "purpose",
		"2) Background":               "background",
		"a. Scope":                    "scope",
		"iv. Risks and Mitigations":   "risks and mitigations",
		"Problem/Opportunity":         "problem/opportunity",
		"Problem / Opportunity":       "problem/opportunity",
		"Appendix A: Supporting Data": "appendix a supporting data",
		"Executive Summary!!":         "executive summary",
		"Civil works":                 "civil works",
		"Mill. Road":                  "mill road",
		"E.g. the plan":               "e g the plan",
		"1.Purpose":                   "purpose",
		"v. Plan":                     "plan",
		"3.2 Metrics":                 "metrics",
		"1.5 Release":                 "release",
		"2027 Goals":                  "2027 goals",
		"xx. Scope":                   "scope",
		"xxx. Timeline":               "timeline",
	}
	for in, want := range cases {
		if got := NormalizeHeading(in); got != want {
			t.Errorf("NormalizeHeading(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatchesAlias(t *testing.T) {
	cases := []struct {
		heading, alias string
		want           bool
	}{
		{"Purpose", "purpose", true},
		{"1. Purpose", "purpose", true},
		{"Purpose and context", "purpose", true},
		{"Purposeful", "purpose", false}, // not a word boundary after the alias
		{"Background", "purpose", false},
		{"Appendix A: Supporting Data", "appendix", true},
		{"Appendices", "appendix", false}, // "appendices" != "appendix" and doesn't start with "appendix "
		{"", "purpose", false},
		{"Purpose", "", false},
	}
	for _, c := range cases {
		if got := MatchesAlias(c.heading, c.alias); got != c.want {
			t.Errorf("MatchesAlias(%q, %q) = %v, want %v", c.heading, c.alias, got, c.want)
		}
	}
}
