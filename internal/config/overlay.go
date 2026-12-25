package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/Vilsol/slox"
)

// Overlay is what a klados that never writes config.json (LoadDetached) keeps
// over it, value by value: by context id, "" for all, and by the path of a value,
// the value that holds instead. The path is that in config.json, with a "/"
// between its parts ("volumeBrowser/image"), and for a context that in its entry
// of "clusters". null is a value too: nothing is set there.
type Overlay map[string]map[string]json.RawMessage

// protects are the paths of settings that keep the user from doing harm. An
// Overlay can switch them on, and off only where config.json does not have them on.
var protects = []string{"readOnly", "volumeBrowser/readOnly", "volumeBrowser/promptBeforeSpawn"}

// exposes are paths of settings that take protection away: an Overlay can switch
// them off, and on only where config.json has them on.
var exposes = []string{"insecureSkipTLSVerify"}

// kept are the parts of config.json that hold what protects a context, or
// contexts of a name; an Overlay has no values there.
var kept = []string{"clusters", "legacyContexts", "heldContextNames", "heldContexts", "parkedOutcomes"}

// around says whether path is another way to what protects: to what holds it, or
// in another spelling, as config.json is read in any.
func around(id, path string) bool {
	is := func(s string) bool {
		return strings.EqualFold(s, path) || len(path) > len(s) && strings.EqualFold(s+"/", path[:len(s)+1])
	}
	return id == "" && slices.ContainsFunc(kept, is) || slices.ContainsFunc(slices.Concat(protects, exposes), func(p string) bool {
		return p != path && (is(p) || len(p) > len(path) && strings.EqualFold(p[:len(path)+1], path+"/"))
	})
}

// columns is before a kind whose columns are set. null there hides also those that
// are for all contexts.
const columns = "columnPrefs/"

// Layered is a Config with an Overlay over it. The Config has the values that
// hold, so whoever reads it needs to know nothing of this.
type Layered struct {
	cfg *Config

	mu   sync.Mutex
	file map[string]any
	over Overlay
	// theirs is what the klados that writes config.json had in it as of seen, the
	// file's text.
	theirs, seen []byte
}

// Layer puts over on cfg, which is as config.json has it. What cannot be used of
// it is left out.
func Layer(cfg *Config, over Overlay) (*Layered, error) {
	l := &Layered{cfg: cfg, over: Overlay{}}
	cfg.mu.Lock()
	file, err := cfg.treeLocked()
	cfg.layers = l
	l.theirs, l.seen = cfg.loaded, cfg.seen
	cfg.mu.Unlock()
	if err != nil {
		return nil, err
	}
	l.file = file
	for _, id := range slices.Sorted(maps.Keys(over)) {
		for _, path := range slices.Sorted(maps.Keys(over[id])) {
			if err := l.hold(id, path, over[id][path]); err != nil {
				slox.Warn(context.Background(), "a setting of this client cannot be used", "context", id, "path", path, "error", err)
			}
		}
	}
	return l, nil
}

// Follow takes in what the klados that writes config.json saved there since the last
// time, and says whether that was anything. The Overlay stays over it, but for what
// config.json protects from by now. The port-forwards of the Config stay: they are
// not those of the file.
func (l *Layered) Follow() (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	data, err := os.ReadFile(l.cfg.path)
	if errors.Is(err, fs.ErrNotExist) || err == nil && bytes.Equal(data, l.seen) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	fresh, err := LoadDetached()
	if err != nil {
		return false, err
	}
	if l.seen = data; fresh.raw == nil || fresh.writeBlocked != nil {
		return false, nil // it cannot be read, or a newer klados wrote it
	}
	l.seen = fresh.raw
	c := l.cfg
	c.mu.Lock()
	defer c.mu.Unlock()
	ofFile := func(id, path string, _ json.RawMessage) json.RawMessage { return raw(find(l.file, at(id, path))) }
	// Without the Overlay, or what that changed would keep what the file has no more.
	if err := l.layAllLocked(ofFile); err != nil {
		return false, err
	}
	forwards := c.PortForwards
	theirs, err := c.mergeLocked(l.theirs, fresh, false)
	if err != nil {
		return false, err
	}
	c.PortForwards = forwards
	if err := l.changeFileLocked(func(file *Config) error {
		_, err := file.mergeLocked(l.theirs, fresh, false)
		return err
	}); err != nil {
		return false, err
	}
	l.theirs = theirs
	if err := l.layAllLocked(func(id, path string, own json.RawMessage) json.RawMessage {
		if l.refuses(id, path, own) == nil {
			return own
		}
		delete(l.over[id], path)
		return ofFile(id, path, nil)
	}); err != nil {
		return false, err
	}
	return true, c.saveLocked()
}

// layAllLocked has the Config have a value at each path of the Overlay.
func (l *Layered) layAllLocked(value func(id, path string, own json.RawMessage) json.RawMessage) error {
	return l.cfg.changeTreeLocked(func(tree map[string]any) error {
		for id, values := range l.over {
			for path, own := range values {
				if err := lay(tree, id, path, value(id, path, own)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// changeFile does with what is known of config.json what was done with the Config.
func (l *Layered) changeFile(change func(*Config) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.changeFileLocked(change)
}

func (l *Layered) changeFileLocked(change func(*Config) error) error {
	data, err := json.Marshal(l.file)
	if err != nil {
		return err
	}
	file := &Config{path: l.cfg.path, detached: true}
	if err := file.replaceLocked(data); err != nil {
		return err
	}
	if err := change(file); err != nil {
		return err
	}
	l.file, err = file.treeLocked()
	return err
}

// Value is what is known of one setting.
type Value struct {
	// Now is the one that holds, and File that of config.json; nil for none.
	Now, File json.RawMessage
	// Own: the Overlay has one.
	Own bool
	// Locked: config.json protects with it (protects, exposes), which the Overlay
	// cannot undo.
	Locked bool
}

// Get is the setting at path of a context, or, with "", of all.
func (l *Layered) Get(id, path string) Value {
	l.mu.Lock()
	defer l.mu.Unlock()
	own, has := l.over[id][path]
	v := Value{File: raw(find(l.file, at(id, path))), Own: has, Locked: l.locked(id, path)}
	if v.Now = v.File; has {
		v.Now = own
	}
	if string(v.Now) == "null" {
		v.Now = nil
	}
	return v
}

// Set has value hold from now on, nil for that nothing is set. What config.json has
// too is not kept, so that it goes on to follow that. It is refused if config.json
// protects from it, or if it is no value for that path.
func (l *Layered) Set(id, path string, value any) error {
	text, err := json.Marshal(value)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.hold(id, path, text); err != nil {
		return err
	}
	if file := raw(find(l.file, at(id, path))); bytes.Equal(file, text) || file == nil && string(text) == "null" && !strings.HasPrefix(path, columns) {
		delete(l.over[id], path)
	}
	return nil
}

func (l *Layered) hold(id, path string, value json.RawMessage) error {
	if err := l.refuses(id, path, value); err != nil {
		return err
	}
	if err := l.put(id, path, value); err != nil {
		return err
	}
	if l.over[id] == nil {
		l.over[id] = map[string]json.RawMessage{}
	}
	l.over[id][path] = value
	return nil
}

// refuses says why the Overlay may not have the value, nil if it may.
func (l *Layered) refuses(id, path string, value json.RawMessage) error {
	if around(id, path) {
		return fmt.Errorf("%s is no setting of its own", path)
	}
	if l.locked(id, path) {
		switch exposing := slices.Contains(exposes, path); {
		case exposing && string(value) != "false" && string(value) != "null":
			return fmt.Errorf("config.json does not have %s on", path)
		case !exposing && string(value) != "true":
			return fmt.Errorf("config.json has %s on", path)
		}
	}
	return nil
}

// Reset goes back to what config.json has.
func (l *Layered) Reset(id, path string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.put(id, path, raw(find(l.file, at(id, path)))); err != nil {
		return err
	}
	delete(l.over[id], path)
	return nil
}

// Paths are those that have a value below a path of one or more parts, or had one
// in config.json.
func (l *Layered) Paths(id, below string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	all := map[string]bool{}
	in, _ := find(l.file, at(id, below)).(map[string]any)
	for name := range in {
		all[below+"/"+name] = true
	}
	for path := range l.over[id] {
		if strings.HasPrefix(path, below+"/") {
			all[path] = true
		}
	}
	return slices.Sorted(maps.Keys(all))
}

// locked says whether config.json has a protection on: its own value for the
// context, or else that for all.
func (l *Layered) locked(id, path string) bool {
	if slices.Contains(exposes, path) {
		return find(l.file, at(id, path)) != true
	}
	if !slices.Contains(protects, path) {
		return false
	}
	on := find(l.file, at(id, path))
	if on == nil {
		on = find(l.file, at("", path))
	}
	return on == true
}

func (l *Layered) put(id, path string, value json.RawMessage) error {
	l.cfg.mu.Lock()
	defer l.cfg.mu.Unlock()
	if err := l.cfg.changeTreeLocked(func(tree map[string]any) error { return lay(tree, id, path, value) }); err != nil {
		return err
	}
	return l.cfg.saveLocked()
}

// lay places a value of an Overlay in tree, nil for that there is none.
func lay(tree map[string]any, id, path string, value json.RawMessage) error {
	var v any
	if value != nil {
		if err := decode(value, &v); err != nil {
			return err
		}
	}
	place(tree, at(id, path), v)
	if name, ok := strings.CutPrefix(path, columns); ok && string(value) == "null" {
		place(tree, at(id, "columnPrefs"), withNull(find(tree, at(id, "columnPrefs")), name))
	}
	return nil
}

func (c *Config) changeTreeLocked(change func(tree map[string]any) error) error {
	tree, err := c.treeLocked()
	if err != nil {
		return err
	}
	if err := change(tree); err != nil {
		return err
	}
	data, err := json.Marshal(tree)
	if err != nil {
		return err
	}
	return c.replaceLocked(data)
}

func (c *Config) treeLocked() (map[string]any, error) {
	data, err := c.currentLocked()
	if err != nil {
		return nil, err
	}
	tree := map[string]any{}
	err = decode(data, &tree)
	return tree, err
}

func decode(data []byte, to any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return d.Decode(to)
}

func at(id, path string) []string {
	parts := strings.Split(path, "/")
	if id != "" {
		return append([]string{"clusters", id}, parts...)
	}
	return parts
}

func find(in any, path []string) any {
	for _, name := range path {
		object, _ := in.(map[string]any)
		in = object[name]
	}
	return in
}

// place puts v there, or, if it is nil, nothing, and no object around it that has
// nothing else.
func place(in map[string]any, path []string, v any) {
	if len(path) == 1 {
		if in[path[0]] = v; v == nil {
			delete(in, path[0])
		}
		return
	}
	next, _ := in[path[0]].(map[string]any)
	if next == nil {
		next = map[string]any{}
	}
	in[path[0]] = next
	if place(next, path[1:], v); len(next) == 0 {
		delete(in, path[0])
	}
}

func withNull(in any, name string) map[string]any {
	object, _ := in.(map[string]any)
	if object == nil {
		object = map[string]any{}
	}
	object[name] = nil
	return object
}

func raw(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	data, _ := json.Marshal(v) // it was JSON
	return data
}
