package yamlsyn

import (
	"strings"
	"testing"

	"github.com/Vilsol/klados/internal/ui/editor/text"
)

func TestBody(t *testing.T) {
	src := `apiVersion: v1
metadata:
  name: web
  labels: {}

  # about what follows
  annotations:
    note: |
      a: b

      c
spec:
  # nothing under a comment
  containers:
  - name: app
    args: [a,
      b
    ]
    text: "over
      lines"

  - name: sidecar
  replicas: 3

# the end
---
kind: Pod
`
	h := NewHighlighter(text.New(src))
	lines := strings.Split(src, "\n")
	want := map[string]string{ // the line, and the last one of its body
		"metadata:":       "      c",
		"  annotations:":  "      c",
		"    note: |":     "      c",
		"spec:":           "  replicas: 3",
		"  containers:":   "  - name: sidecar",
		"  - name: app":   `      lines"`,
		"    args: [a,":   "    ]",
		`    text: "over`: `      lines"`,
	}
	for i, s := range lines {
		body, has := h.Body(i), h.HasBody(i)
		last, foldable := want[s]
		if has != foldable || (body > i) != foldable {
			t.Errorf("line %d %q: body to %d, HasBody %v, want %v", i, s, body, has, foldable)
		}
		if foldable && lines[body] != last {
			t.Errorf("line %d %q: the body ends with %q, want %q", i, s, lines[body], last)
		}
	}
}
