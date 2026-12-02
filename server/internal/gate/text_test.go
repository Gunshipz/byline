package gate

import (
	"regexp"
	"strings"
	"testing"
)

// TestPromptContext_SortsRequestFirst is the design's own addition: one
// sentence, right after the first, telling the assistant to sort the
// request into a quick reply, a structured message or a document before
// anything else, and for a document to read the byline skill's document
// rules and that document type's guide before planning. It names no tool.
func TestPromptContext_SortsRequestFirst(t *testing.T) {
	pc := promptContext()
	sentences := strings.SplitN(pc, ". ", 3)
	if len(sentences) < 2 {
		t.Fatalf("promptContext has fewer than two sentences: %q", pc)
	}
	second := sentences[1]
	for _, want := range []string{"quick reply", "structured message", "document"} {
		if !strings.Contains(second, want) {
			t.Errorf("second sentence missing %q: %q", want, second)
		}
	}
	if !strings.Contains(second, "guide") {
		t.Errorf("second sentence must mention the document type's guide: %q", second)
	}
	if m := regexp.MustCompile(`(?i)\bRead tool\b`).FindString(second); m != "" {
		t.Errorf("second sentence names a tool (%q): %q", m, second)
	}
}
