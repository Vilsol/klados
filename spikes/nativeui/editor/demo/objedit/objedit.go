// Package objedit is the klados side of editing one object in the native
// editor, the Go counterpart of LiveYamlEditor.svelte and YAMLEditor's
// save, conflict and refresh logic: it reads the object from the API server
// (GetResourceRaw), saves it as a full replace (UpdateResourceRaw), and
// turns a lost optimistic-concurrency check into the same conflict flow
// the product has. It knows klados' services but not go-gui.
//
// Safety: an edit only ever starts from an object read from the API server
// (Full), never from the realtime cache, whose copies blank Secret values
// and binaryData and drop last-applied-configuration (the rule
// frontend/src/lib/realtime/cache-marks.ts enforces there). Nothing here
// logs object contents.
package objedit

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	sigsyaml "sigs.k8s.io/yaml"
)

// Backend reads and replaces objects; the klados implementation calls
// services.ResourceService in process.
type Backend interface {
	GetRaw(gvr, namespace, name string) (map[string]any, error)
	UpdateRaw(gvr, namespace string, obj map[string]any) (map[string]any, error)
}

// Object is one object open in the editor.
type Object struct {
	GVR, Kind, Namespace, Name string

	be Backend
	// Full is the object as last read from (or returned by) the API
	// server. EditFrom is the version the edited text derives from; it
	// stays put while the object moves on, until Refresh rebases.
	Full, EditFrom map[string]any
	Editing        bool
	// Conflict is the banner text after a save lost to a newer version.
	Conflict string
	// HideManagedFields drops metadata.managedFields from the text, as
	// the current editor does by default.
	HideManagedFields bool
}

// ErrConflict is returned by Save when the object changed at the source.
var ErrConflict = errors.New("conflict: the object was modified at the source")

// Open reads the object from the API server.
func Open(be Backend, gvr, kind, namespace, name string) (*Object, error) {
	o := &Object{GVR: gvr, Kind: kind, Namespace: namespace, Name: name, be: be, HideManagedFields: true}
	if err := o.Reload(); err != nil {
		return nil, err
	}
	return o, nil
}

// Reload reads the latest version (a newer one was announced while not
// editing).
func (o *Object) Reload() error {
	got, err := o.be.GetRaw(o.GVR, o.Namespace, o.Name)
	if err != nil {
		return fmt.Errorf("reading %s from the cluster: %w", o.Name, err)
	}
	if got == nil {
		return fmt.Errorf("%s was not found", o.Name)
	}
	o.Full = got
	return nil
}

// ResourceVersion of an object.
func ResourceVersion(obj map[string]any) string {
	md, _ := obj["metadata"].(map[string]any)
	rv, _ := md["resourceVersion"].(string)
	return rv
}

// YAML is the object as the editor shows it: two-space indentation,
// sequences indented under their key, managedFields hidden when asked.
func (o *Object) YAML(obj map[string]any) string {
	if obj == nil {
		obj = o.Full
	}
	if o.HideManagedFields {
		if md, ok := obj["metadata"].(map[string]any); ok && md["managedFields"] != nil {
			cp := make(map[string]any, len(obj))
			for k, v := range obj {
				cp[k] = v
			}
			mdc := make(map[string]any, len(md))
			for k, v := range md {
				if k != "managedFields" {
					mdc[k] = v
				}
			}
			cp["metadata"] = mdc
			obj = cp
		}
	}
	return Marshal(obj)
}

// Marshal writes YAML the way the current editor does (yaml's stringify
// with indent 2 and indented sequences): keys in the order the server's
// JSON gave them, which is alphabetical after Go's map, as today.
func Marshal(v any) string {
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return "# " + err.Error()
	}
	_ = enc.Close()
	return b.String()
}

// StartEdit switches to editing and returns the text to edit.
func (o *Object) StartEdit() string {
	o.Editing = true
	o.Conflict = ""
	o.EditFrom = o.Full
	return o.YAML(o.Full)
}

// Cancel leaves editing; the text to show is YAML(nil) (the latest read).
func (o *Object) Cancel() {
	o.Editing = false
	o.Conflict = ""
}

// Parse reads the edited text as an object, the way the save does.
func Parse(text string) (map[string]any, error) {
	var obj map[string]any
	if err := sigsyaml.Unmarshal([]byte(text), &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, errors.New("the document is empty")
	}
	return obj, nil
}

// Save replaces the object with the edited text. On a conflict it reads
// the latest version, sets Conflict (both resourceVersions and the
// top-level fields someone else changed), keeps the text untouched, and
// returns ErrConflict.
func (o *Object) Save(text string) error {
	obj, err := Parse(text)
	if err != nil {
		return fmt.Errorf("not saved: the YAML does not parse: %w", err)
	}
	if o.EditFrom == nil {
		return errors.New("not saved: the edit did not start from an object read from the cluster")
	}
	res, err := o.be.UpdateRaw(o.GVR, o.Namespace, obj)
	if err == nil {
		o.Full, o.EditFrom, o.Editing, o.Conflict = res, nil, false, ""
		return nil
	}
	if !apierrors.IsConflict(err) {
		return err
	}
	o.Conflict = "Conflict: resource was modified on the server."
	latest, rerr := o.be.GetRaw(o.GVR, o.Namespace, o.Name)
	if rerr == nil && latest != nil {
		o.Conflict = fmt.Sprintf("Conflict: resourceVersion %s → %s.", orQ(ResourceVersion(o.EditFrom)), orQ(ResourceVersion(latest)))
		if ch := ChangedFields(o.EditFrom, latest); len(ch) > 0 {
			o.Conflict += " Changed: " + strings.Join(ch, ", ") + "."
		}
		o.Full = latest // Cancel then shows the object as it is now
	}
	return ErrConflict
}

func orQ(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

// ChangedFields lists the top-level fields that differ, ignoring what
// every write changes in metadata (resourceVersion, managedFields,
// generation).
func ChangedFields(a, b map[string]any) []string {
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	var out []string
	for k := range keys {
		if comparable(k, a[k]) != comparable(k, b[k]) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func comparable(k string, v any) string {
	if md, ok := v.(map[string]any); ok && k == "metadata" {
		cp := map[string]any{}
		for mk, mv := range md {
			switch mk {
			case "resourceVersion", "managedFields", "generation":
			default:
				cp[mk] = mv
			}
		}
		v = cp
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// Refresh reads the latest version and rebases the edit on it: the caller
// keeps the user's text and moves only its resourceVersion (SetScalar),
// then shows the diff of LatestYAML against the text. It returns the
// latest resourceVersion.
func (o *Object) Refresh() (string, error) {
	latest, err := o.be.GetRaw(o.GVR, o.Namespace, o.Name)
	if err != nil {
		return "", err
	}
	if latest == nil {
		return "", fmt.Errorf("%s was not found", o.Name)
	}
	o.Full, o.EditFrom, o.Conflict = latest, latest, ""
	return ResourceVersion(latest), nil
}

// Format re-serialises the text (the toolbar's Format), or an error when
// it does not parse.
func Format(text string) (string, error) {
	var v any
	if err := yaml.Unmarshal([]byte(text), &v); err != nil {
		return "", err
	}
	return Marshal(v), nil
}
