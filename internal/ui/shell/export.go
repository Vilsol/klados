package shell

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// Exporting is an export that goes on.
type Exporting struct {
	// Kind is what is exported, and At where its list is.
	Kind string
	At   Place
}

// Exports are those that go on.
func (s *Shell) Exports() []*Exporting { return s.exports }

// Export writes what the filter of the list on screen finds into the file that
// choose names, and says so. failed is told why it could not.
func (s *Shell) Export(format string, choose func(ctx context.Context, name string) (string, error), failed func(error)) {
	l := s.List()
	q := l.src.Query()
	s.Say("Exporting " + s.Label(l.GVR) + "…")
	e := &Exporting{Kind: s.Label(l.GVR), At: Place{Context: s.Place().Context, GVR: l.GVR}}
	s.exports = append(s.exports, e)
	s.b.Export(s.ctx, s.Place().Context, l.GVR, q, format, choose, func(done backend.Exported, err error) {
		s.exports = slices.DeleteFunc(s.exports, func(o *Exporting) bool { return o == e })
		s.opt.Changed()
		if err != nil || done.Path == "" {
			s.Say("")
		}
		if err != nil {
			failed(err)
		} else if done.Path != "" {
			s.Say("Saved to " + AtHome(done.Path) + notes(l.GVR, done))
		}
	})
}

// SaveText writes a text into the file that choose names, and says so. The file
// is for the user alone, as the text may have the values of Secrets.
func (s *Shell) SaveText(name, text string, choose func(ctx context.Context, name string) (string, error), failed func(error)) {
	go func() {
		defer caught.Panic(s.ctx, "saving a text to a file", nil)
		path, err := choose(s.ctx, name)
		if err == nil && path != "" {
			if err = os.WriteFile(path, []byte(text), 0o600); err == nil {
				err = os.Chmod(path, 0o600) // it may have been there
			}
		}
		s.post(func() {
			switch {
			case s.ctx.Err() != nil:
			case err != nil:
				failed(err)
			case path != "":
				s.Say("Saved to " + AtHome(path))
			}
		})
	}()
}

// AtHome is a path as a shell writes it.
func AtHome(path string) string {
	home, err := os.UserHomeDir()
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); err == nil && ok {
		return filepath.Join("~", rest)
	}
	return path
}

// notes says what is missing in an export, in the words of the web app
// (download.ts).
func notes(gvr string, done backend.Exported) string {
	var out []string
	if n := done.Redacted; n > 0 {
		values, kind, s := "values", "Secret", "s"
		if gvr == "core.v1.configmaps" {
			values, kind = "binary values", "ConfigMap"
		}
		if n == 1 {
			s = ""
		}
		out = append(out, fmt.Sprintf("%s of %d %s%s redacted", values, n, kind, s))
	}
	if done.Skipped > 0 {
		out = append(out, fmt.Sprint(done.Skipped, " skipped"))
	}
	if done.Partial > 0 {
		out = append(out, fmt.Sprint(done.Partial, " metadata only"))
	}
	states := map[realtime.SourceState]string{
		realtime.StatePartial: "partial", realtime.StateDisconnected: "disconnected", realtime.StateError: "error", realtime.StateForbidden: "forbidden", realtime.StateTooLarge: "too large", realtime.StateUnsupported: "unsupported",
	}
	if why := states[done.Details]; why != "" {
		out = append(out, "details "+why)
	}
	if why := states[done.State]; why != "" {
		out = append(out, "list was "+why)
	}
	if len(out) == 0 {
		return ""
	}
	return " (" + strings.Join(out, ", ") + ")"
}
