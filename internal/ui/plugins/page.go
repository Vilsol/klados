package plugins

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// Manager does to the plugins what the user asks for on their page, one thing to
// each at a time. What klados asks before a plugin may do something comes as
// Question, and stays until Answer.
type Manager struct {
	Store *Store
	// Question is what klados asks, nil for nothing; Answering: the yes is on its
	// way.
	Question  *services.PluginQuestion
	Answering bool
	// Installing: something is being fetched. Problem is why the last of them was
	// not installed.
	Installing bool
	Problem    string
	// Login is asked for by a registry, nil for none.
	Login *Login

	ctx  context.Context
	b    backend.Backend
	opt  Options
	busy map[string]bool
}

// Login is what the user types for a registry.
type Login struct {
	Host, Ref string
	backend.RegistryLogin
}

// Options of a Manager.
type Options struct {
	Changed func()
	// Tell shows news. The tone is that of a panel's toast.
	Tell func(tone, text, details string)
	// Asks runs when there is a Question.
	Asks func()
}

// Manage is a Manager until ctx, that of the window, ends.
func Manage(ctx context.Context, b backend.Backend, store *Store, opt Options) *Manager {
	return &Manager{Store: store, ctx: ctx, b: b, opt: opt, busy: map[string]bool{}}
}

// Busy says whether something is being done to a plugin.
func (m *Manager) Busy(name string) bool { return m.busy[name] }

const oci = "oci://"

// InstallFrom installs from a registry, as somebody typed it.
func (m *Manager) InstallFrom(ref string) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return
	}
	m.install(oci+strings.TrimPrefix(ref, oci), nil)
}

// InstallFile installs an archive or a folder.
func (m *Manager) InstallFile(path string) { m.install(path, nil) }

// LogIn tries the registry again with what was typed.
func (m *Manager) LogIn() {
	if l := m.Login; l != nil {
		m.install(l.Ref, &l.RegistryLogin)
	}
}

func (m *Manager) install(from string, login *backend.RegistryLogin) {
	if m.Installing {
		return
	}
	m.Installing, m.Problem = true, ""
	m.b.InstallPlugin(m.ctx, from, login, func(a services.PluginAnswer, err error) {
		m.Installing = false
		switch {
		case errors.Is(err, plugin.ErrAuthRequired) && login == nil:
			host, _, _ := strings.Cut(plugin.Repository(from), "/")
			m.Login = &Login{Host: host, Ref: from}
		case errors.Is(err, plugin.ErrAuthRequired):
			m.Problem = m.Login.Host + " did not accept this login."
		case err != nil:
			m.Problem = "It was not installed: " + err.Error()
		default:
			m.Login = nil
			m.took(a)
		}
		m.opt.Changed()
	})
	m.opt.Changed()
}

// Review shows what a plugin may do, for the user to agree.
func (m *Manager) Review(name string) {
	m.do(name, func(done func(error)) {
		m.b.ReviewPlugin(m.ctx, name, func(a services.PluginAnswer, err error) {
			if done(err); err == nil {
				m.took(a)
			}
		})
	})
}

// Change does op to a plugin.
func (m *Manager) Change(op backend.PluginOp, name string) {
	m.do(name, func(done func(error)) { m.b.ChangePlugin(m.ctx, op, name, done) })
}

func (m *Manager) do(name string, begin func(done func(error))) {
	if m.busy[name] {
		return
	}
	m.busy[name] = true
	begin(func(err error) {
		delete(m.busy, name)
		if err != nil {
			m.opt.Tell("error", "That did not work for the plugin "+name, err.Error())
		}
		m.opt.Changed()
	})
	m.opt.Changed()
}

// Answer is the user's yes or no to the Question.
func (m *Manager) Answer(yes bool) {
	q := m.Question
	if q == nil || m.Answering {
		return
	}
	if !yes {
		m.Question = nil
	}
	m.Answering = yes
	m.b.AnswerPlugin(m.ctx, q, yes, func(a services.PluginAnswer, err error) {
		if !yes {
			return
		}
		m.Answering, m.Question = false, nil
		if err != nil {
			m.opt.Tell("error", "The plugin "+q.Name+" was not changed", err.Error())
		} else {
			m.took(a)
		}
		m.opt.Changed()
	})
}

func (m *Manager) took(a services.PluginAnswer) {
	if i := a.Installed; i != nil {
		text := "Installed the plugin " + i.Name + " " + i.Version
		if i.From != "" {
			text = "Upgraded the plugin " + i.Name + " from " + i.From + " to " + i.Version
		}
		m.opt.Tell("ok", text, "")
	}
	if a.Question != nil {
		m.Question = a.Question
		m.opt.Asks()
	}
}

// Asked is a Question in klados' words, around what the plugin says.
type Asked struct {
	Title, Yes string
	// Components is said of a plugin that has JavaScript, "" for none.
	Components string
	// Said is what the plugin says of itself.
	Said string
}

// Asked are the words of the Question.
func Words(q *services.PluginQuestion) Asked {
	out := map[services.QuestionKind]Asked{
		services.QuestionInstall:   {Title: fmt.Sprintf("Install the plugin %s %s?", q.Name, q.Version), Yes: "Agree and install"},
		services.QuestionUpgrade:   {Title: fmt.Sprintf("Upgrade the plugin %s from %s to %s?", q.Name, q.From, q.Version), Yes: "Agree and upgrade"},
		services.QuestionDowngrade: {Title: fmt.Sprintf("Replace the plugin %s %s with %s?", q.Name, q.From, q.Version), Yes: "Agree and replace"},
		services.QuestionReview:    {Title: fmt.Sprintf("May the plugin %s %s do this?", q.Name, q.Version), Yes: "Agree"},
	}[q.Kind]
	if out.Said = "“" + q.DisplayName + "”"; q.Description != "" {
		out.Said += ": " + q.Description
	}
	if c := q.Components; c != nil {
		out.Components = parts(c.Count) + " JavaScript. This client runs none of it, so that is missing here, whatever you answer."
	}
	return out
}

func parts(n int) string {
	if n == 1 {
		return "A part of its UI is"
	}
	return fmt.Sprintf("%d parts of its UI are", n)
}

// Card is an installed plugin on the page.
type Card struct {
	plugin.PluginInfo
	// Title is what the plugin calls itself; its Name stands beside it when that
	// is another one.
	Title  string
	Status string
	Tone   list.Tone
	Tags   []string
	// Lines say what is wrong or missing, in klados' words.
	Lines      []Line
	Operations []services.Operation
	// Reviews: the user can look at what it may do and agree.
	Reviews, Disabled bool
	// Develops: that it is under development can be said of it.
	Develops bool
}

// Line is a text of a tone.
type Line struct {
	Text string
	Tone list.Tone
}

// said is a text that a plugin has a part in, on one line and as it reads.
func said(s string, most int) string { return panelview.Head(panelview.Plain(s), most) }

const (
	statusActive   = string(plugin.StatusActive)
	statusDisabled = string(plugin.StatusDisabled)
	statusErrored  = string(plugin.StatusErrored)
	statusAsks     = string(plugin.StatusAsks)
	// cardOperations is how many operations a card has.
	cardOperations = 5
)

// Cards are the installed plugins, in the order of klados.
func (s *Store) Cards() []Card {
	out := make([]Card, 0, len(s.Now.List))
	for _, p := range s.Now.List {
		c := Card{PluginInfo: p, Title: said(p.DisplayName, 80), Disabled: p.Status == statusDisabled}
		if c.Title == "" {
			c.Title = p.Name
		}
		c.Description, c.Version = said(p.Description, 300), said(p.Version, 40)
		c.Reviews = p.Status == statusAsks || p.Status == statusActive && !p.Confirmed
		c.Develops = p.Status != statusErrored && p.Status != statusAsks || p.Development
		say := func(tone list.Tone, text string) { c.Lines = append(c.Lines, Line{said(text, 2000), tone}) }
		switch p.Status {
		case statusActive:
			if c.Status, c.Tone = "Active", list.OK; !p.Confirmed {
				c.Tags = append(c.Tags, "Not confirmed")
				say(list.NoTone, "It was installed before klados asked what it may do. Look at that and agree.")
			}
		case statusDisabled:
			c.Status = "Disabled"
		case statusAsks:
			c.Status, c.Tone = "Off until you agree", list.Warn
			say(list.NoTone, p.Error)
		default:
			c.Status, c.Tone = "Error", list.Bad
			say(list.Bad, p.Error)
		}
		if p.Reloading {
			c.Status, c.Tone = "Reloading", list.Info
		}
		if p.Development {
			c.Tags = append(c.Tags, "Development")
		}
		if p.Components > 0 && p.Status == statusActive {
			say(list.NoTone, parts(p.Components)+" JavaScript, which this client does not run. That is missing here; the desktop app has it, if you trust it there.")
		}
		for _, l := range p.LeavesOut {
			say(list.NoTone, l)
		}
		for _, w := range p.ConflictWarnings {
			say(list.Warn, w)
		}
		for _, op := range s.Now.Operations {
			if op.Plugin == p.Name && len(c.Operations) < cardOperations {
				c.Operations = append(c.Operations, op)
			}
		}
		out = append(out, c)
	}
	return out
}

// Summary says how many plugins do not run, "" for none.
func Summary(cards []Card) (errored, asking string) {
	broken, asks := 0, 0
	for _, c := range cards {
		switch c.PluginInfo.Status {
		case statusErrored:
			broken++
		case statusAsks:
			asks++
		}
	}
	number := func(n int, one, more string) string {
		if n == 1 {
			return "1 plugin " + one
		}
		return fmt.Sprintf("%d plugins %s", n, more)
	}
	if broken > 0 {
		errored = number(broken, "is", "are") + " switched off because of an error. The message on each one says what to do; reload it once that is done."
	}
	if asks > 0 {
		asking = number(asks, "is off until you agree to what it may do.", "are off until you agree to what they may do.")
	}
	return errored, asking
}
