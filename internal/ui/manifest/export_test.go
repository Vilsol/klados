package manifest

import (
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
)

const AtOnce = atOnce

var (
	Filled     = filled
	FieldNames = fieldNames
)

func (d *Draft) Text() string                                  { return d.text() }
func (d *Draft) Lint(text string) ([]editor.Diagnostic, error) { return d.lint(text) }
func (d *Draft) Schemas() map[string]*schema.Schema            { return d.known.Load().schemas }

// Knows reports whether it is known what the cluster serves.
func (d *Draft) Knows() bool {
	k := d.known.Load()
	return k.kinds != nil && k.namespaces != nil
}

// Forget has the Draft know nothing of the cluster until again is called.
func (d *Draft) Forget() (again func()) {
	kinds := d.known.Load().kinds
	d.known.Store(&known{namespace: d.opt.Namespace})
	return func() { d.learn(func(k *known) { k.kinds = kinds }) }
}

// SetBackend changes who answers from now on.
func (d *Draft) SetBackend(change func(Backend) Backend) { d.opt.Backend = change(d.opt.Backend) }

type Known = map[backend.KindName]backend.Found
