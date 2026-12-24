package inproc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
)

var pluginTopics = []string{"plugins:loaded", "plugin:loaded", "plugin:error", "plugin:asks", "plugin:reloading", "plugin:operations"}

func (b *Backend) LoadsPlugins() bool { return b.plugins }

func (b *Backend) WatchPlugins(ctx context.Context, fn func(backend.Plugins)) {
	b.watch(ctx, func(ctx context.Context) {
		p := newPoker()
		for _, name := range pluginTopics {
			defer b.hub.On(name, func([]byte) { p.poke() })()
		}
		p.poke()
		follow(ctx, b, p, func() backend.Plugins {
			list, schemas := b.plugin.DescribePlugins(), map[string]string{}
			for _, p := range list {
				if schema, err := b.plugin.GetPluginSettingsSchema(p.Name); err == nil && schema != "" && p.Status == string(plugin.StatusActive) {
					schemas[p.Name] = schema
				}
			}
			return backend.Plugins{List: list, Schemas: schemas, Commands: b.plugin.GetPluginCommands(), Sidebar: b.plugin.GetPluginSidebarEntries(), Operations: b.plugin.Operations()}
		}, sameJSON, fn)
	})
}

// sameJSON: a list may be nil or empty.
func sameJSON[T any](a, b T) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && string(x) == string(y)
}

func (b *Backend) ReadPluginSettings(ctx context.Context, name string, fn func(string, error)) {
	type answer struct {
		values string
		err    error
	}
	once(ctx, b, func(context.Context) (a answer) {
		a.values, a.err = b.plugin.GetPluginSettings(name)
		return a
	}, func(a answer) { fn(a.values, a.err) })
}

func (b *Backend) SavePluginSettings(ctx context.Context, name, values string, fn func(error)) {
	once(ctx, b, func(context.Context) error { return services.SettingsRefusal(b.plugin.SetPluginSettings(name, values)) }, fn)
}

type pluginAnswer struct {
	answer services.PluginAnswer
	err    error
}

func (b *Backend) answers(ctx context.Context, do func() (services.PluginAnswer, error), fn func(services.PluginAnswer, error)) {
	once(ctx, b, func(context.Context) pluginAnswer {
		answer, err := do()
		return pluginAnswer{answer, err}
	}, func(a pluginAnswer) { fn(a.answer, a.err) })
}

func (b *Backend) InstallPlugin(ctx context.Context, from string, login *backend.RegistryLogin, fn func(services.PluginAnswer, error)) {
	b.answers(ctx, func() (services.PluginAnswer, error) {
		if login != nil {
			host, _, _ := strings.Cut(plugin.Repository(from), "/")
			if login.User != "" || login.Password != "" {
				if err := b.plugin.SaveRegistryCredentials(host, login.User, login.Password); err != nil {
					return services.PluginAnswer{}, fmt.Errorf("the login could not be kept: %w", err)
				}
			}
			if login.Insecure {
				if err := b.plugin.AddInsecureRegistry(host); err != nil {
					return services.PluginAnswer{}, err
				}
			}
		}
		return b.plugin.InstallPlugin(from)
	}, fn)
}

func (b *Backend) ReviewPlugin(ctx context.Context, name string, fn func(services.PluginAnswer, error)) {
	b.answers(ctx, func() (services.PluginAnswer, error) { return b.plugin.ReviewPlugin(name) }, fn)
}

func (b *Backend) AnswerPlugin(ctx context.Context, q *services.PluginQuestion, yes bool, fn func(services.PluginAnswer, error)) {
	b.answers(ctx, func() (services.PluginAnswer, error) {
		if yes {
			return b.plugin.AgreeToPlugin(q.ID, q.Components != nil && q.Components.Trusted)
		}
		b.plugin.DeclinePlugin(q.ID)
		return services.PluginAnswer{}, nil
	}, fn)
}

func (b *Backend) ChangePlugin(ctx context.Context, op backend.PluginOp, name string, fn func(error)) {
	once(ctx, b, func(context.Context) error {
		switch op {
		case backend.ReloadPlugin:
			return b.plugin.ReloadPluginManual(name)
		case backend.EnablePlugin:
			return b.plugin.EnablePlugin(name)
		case backend.DisablePlugin:
			return b.plugin.DisablePlugin(name)
		case backend.UninstallPlugin:
			return b.plugin.UninstallPlugin(name)
		}
		return b.plugin.DevelopPlugin(name, op == backend.DevelopPlugin)
	}, fn)
}

func (b *Backend) RunCommand(ctx context.Context, id cluster.ContextID, plugin, command string, fn func(error)) {
	once(ctx, b, func(context.Context) error { return b.plugin.InvokeCommand(string(id), plugin, command) }, fn)
}

func (b *Backend) CancelOperation(id string) {
	b.spawn(func() { _ = b.plugin.CancelOperation(id) }) // one that is not known any more has ended
}

func (b *Backend) UseKladosColumns(gvr string, on bool) {
	b.spawn(func() { _ = b.plugin.UseKladosColumns(gvr, on) }) // nothing is saved here, which is all that could fail
}
