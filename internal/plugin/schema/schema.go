// Package schema embeds the plugin JSON Schemas. The files are copies of
// schemas/ that `mise run generate:plugin-types` refreshes; a test fails when
// a copy drifts from its source.
package schema

import (
	"bytes"
	_ "embed"
	"fmt"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

var (
	//go:embed manifest.v1.json
	Manifest []byte
	//go:embed ui.v1.json
	UI []byte
	//go:embed ui-model.v1.json
	UIModel []byte
)

// Resource names the compiler knows the schemas by. A subschema compiles as
// UIName + "#/$defs/<Name>".
const (
	ManifestName = "manifest.v1.json"
	UIName       = "ui.v1.json"
	UIModelName  = "ui-model.v1.json"
)

// NewCompiler returns a compiler that holds all three schemas.
func NewCompiler() (*jsonschema.Compiler, error) {
	c := jsonschema.NewCompiler()
	for name, doc := range map[string][]byte{ManifestName: Manifest, UIName: UI, UIModelName: UIModel} {
		v, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", name, err)
		}
		if err := c.AddResource(name, v); err != nil {
			return nil, fmt.Errorf("adding %s: %w", name, err)
		}
	}
	return c, nil
}
