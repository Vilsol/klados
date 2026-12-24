package helm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	chartutil "helm.sh/helm/v4/pkg/chart/common/util"
	release "helm.sh/helm/v4/pkg/release/v1"
	"sigs.k8s.io/yaml"
)

// ErrRevisionNotFound is returned when a requested revision cannot be located
// in the underlying Secrets.
var ErrRevisionNotFound = errors.New("helm: revision not found")

// RevisionDiff carries the three textual diffs surfaced to the UI.
type RevisionDiff struct {
	Values         string
	ComputedValues string
	Manifest       string
}

// DiffRevisions builds a per-section unified diff between two revisions of
// the same release. Values and the data of Secrets are
// masked before diffing so secrets never leak into the UI.
func (b *Backend) DiffRevisions(ctx context.Context, contextName, namespace, releaseName string, from, to int) (RevisionDiff, error) {
	secrets, _, err := b.secretLister.ListSecrets(ctx, contextName, namespace, "", "name="+releaseName)
	if err != nil {
		return RevisionDiff{}, fmt.Errorf("helm diff: %w", err)
	}
	flat, err := ReassembleContinuation(secrets)
	if err != nil {
		flat = secrets
	}
	byRev := map[int]*release.Release{}
	for i := range flat {
		rel, err := DecodeRelease(&flat[i])
		if err != nil {
			continue
		}
		byRev[rel.Version] = rel
	}
	relFrom, okFrom := byRev[from]
	if !okFrom {
		return RevisionDiff{}, fmt.Errorf("%w: %d", ErrRevisionNotFound, from)
	}
	relTo, okTo := byRev[to]
	if !okTo {
		return RevisionDiff{}, fmt.Errorf("%w: %d", ErrRevisionNotFound, to)
	}
	out := RevisionDiff{}
	mask := tagged()
	out.Values = diffYAMLValues(relFrom.Config, relTo.Config, mask)
	out.ComputedValues = diffComputedValues(relFrom, relTo, mask)
	out.Manifest = unifiedDiff(strings.TrimSpace(maskSecrets(relFrom.Manifest, mask)), strings.TrimSpace(maskSecrets(relTo.Manifest, mask)))
	return out, nil
}

func diffYAMLValues(a, b map[string]any, mask func(any) string) string {
	am := maskValues(deepCopyMap(a), mask)
	bm := maskValues(deepCopyMap(b), mask)
	aYAML, _ := yaml.Marshal(am)
	bYAML, _ := yaml.Marshal(bm)
	return unifiedDiff(strings.TrimRight(string(aYAML), "\n"), strings.TrimRight(string(bYAML), "\n"))
}

func diffComputedValues(a, b *release.Release, mask func(any) string) string {
	am := computeValues(a)
	bm := computeValues(b)
	aYAML, _ := yaml.Marshal(maskValues(am, mask))
	bYAML, _ := yaml.Marshal(maskValues(bm, mask))
	return unifiedDiff(strings.TrimRight(string(aYAML), "\n"), strings.TrimRight(string(bYAML), "\n"))
}

func computeValues(rel *release.Release) map[string]any {
	if rel == nil || rel.Chart == nil {
		return map[string]any{}
	}
	// Merge chart defaults with release config; ignore CoalesceValues errors
	// — diff is best-effort.
	merged, err := chartutil.CoalesceValues(rel.Chart, rel.Config)
	if err != nil {
		cp, _ := deepCopyMap(rel.Config).(map[string]any)
		if cp == nil {
			return map[string]any{}
		}
		return cp
	}
	return map[string]any(merged)
}

// deepCopyMap returns a deep copy of a values-style map so masking doesn't
// mutate the original.
func deepCopyMap(in any) any {
	switch t := in.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, v := range t {
			out[k] = deepCopyMap(v)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, v := range t {
			out[i] = deepCopyMap(v)
		}
		return out
	default:
		return t
	}
}

// unifiedDiff is a tiny line-by-line diff using LCS. The output mimics the
// classic unified-diff "+ "/"- " prefix style; we don't emit hunk headers
// because the UI renders side-by-side. Equal inputs return an empty string.
func unifiedDiff(a, b string) string {
	if a == b {
		return ""
	}
	la := splitLines(a)
	lb := splitLines(b)
	ops := lcsDiff(la, lb)
	var buf strings.Builder
	for _, op := range ops {
		switch op.kind {
		case 0:
			buf.WriteString("  ")
			buf.WriteString(op.line)
			buf.WriteByte('\n')
		case -1:
			buf.WriteString("- ")
			buf.WriteString(op.line)
			buf.WriteByte('\n')
		case 1:
			buf.WriteString("+ ")
			buf.WriteString(op.line)
			buf.WriteByte('\n')
		}
	}
	return buf.String()
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

type diffOp struct {
	kind int // -1 delete, 0 equal, 1 insert
	line string
}

// maxDiffCells bounds the table of lcsDiff, which is as large as the product of
// what differs.
const maxDiffCells = 16 << 20

func lcsDiff(a, b []string) []diffOp {
	var head, tail []diffOp
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		head = append(head, diffOp{line: a[0]})
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		tail = append(tail, diffOp{line: a[len(a)-1]})
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if len(a)*len(b) > maxDiffCells {
		for _, l := range a {
			head = append(head, diffOp{kind: -1, line: l})
		}
		for _, l := range b {
			head = append(head, diffOp{kind: 1, line: l})
		}
	} else {
		head = append(head, lcsTable(a, b)...)
	}
	slices.Reverse(tail)
	return append(head, tail...)
}

func lcsTable(a, b []string) []diffOp {
	n, m := len(a), len(b)
	// LCS table.
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			if a[i-1] == b[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else if dp[i-1][j] >= dp[i][j-1] {
				dp[i][j] = dp[i-1][j]
			} else {
				dp[i][j] = dp[i][j-1]
			}
		}
	}
	var ops []diffOp
	i, j := n, m
	for i > 0 && j > 0 {
		if a[i-1] == b[j-1] {
			ops = append(ops, diffOp{kind: 0, line: a[i-1]})
			i--
			j--
		} else if dp[i-1][j] >= dp[i][j-1] {
			ops = append(ops, diffOp{kind: -1, line: a[i-1]})
			i--
		} else {
			ops = append(ops, diffOp{kind: 1, line: b[j-1]})
			j--
		}
	}
	for i > 0 {
		ops = append(ops, diffOp{kind: -1, line: a[i-1]})
		i--
	}
	for j > 0 {
		ops = append(ops, diffOp{kind: 1, line: b[j-1]})
		j--
	}
	slices.Reverse(ops)
	return ops
}
