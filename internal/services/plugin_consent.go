package services

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"
	"github.com/blang/semver/v4"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
)

type QuestionKind string

const (
	// QuestionInstall: no plugin of the name is installed.
	QuestionInstall QuestionKind = "install"
	QuestionUpgrade QuestionKind = "upgrade"
	// QuestionDowngrade: it is older than the installed one, or klados cannot
	// tell.
	QuestionDowngrade QuestionKind = "downgrade"
	// QuestionReview: it is in the plugins folder already.
	QuestionReview QuestionKind = "review"
)

// PluginQuestion is what klados asks before a plugin may do what it asks for.
// Name, DisplayName, Version and Description are the plugin's own words, on one
// line and without what a user cannot see; the rest is klados'.
type PluginQuestion struct {
	ID          string       `json:"id"`
	Kind        QuestionKind `json:"kind"`
	Name        string       `json:"name"`
	DisplayName string       `json:"displayName"`
	Version     string       `json:"version"`
	Description string       `json:"description,omitempty"`
	// Source is where it comes from: a registry repository, or "a file".
	Source string `json:"source,omitempty"`
	// From is the version that is installed.
	From string `json:"from,omitempty"`
	// Reasons say why klados asks.
	Reasons []string       `json:"reasons,omitempty"`
	Scope   string         `json:"scope"`
	Grants  []plugin.Grant `json:"grants"`
	// Components: parts of it are JavaScript of its own.
	Components *ComponentsQuestion `json:"components,omitempty"`
}

// ComponentsQuestion asks whether a plugin's JavaScript may run in klados.
type ComponentsQuestion struct {
	Count int `json:"count"`
	// Trusted: the user trusts it already.
	Trusted bool   `json:"trusted"`
	Text    string `json:"text"`
}

// componentsText says what it means to trust a plugin's JavaScript.
const componentsText = "Parts of it are JavaScript that runs in klados' own window, where nothing limits it. It can do all that you can do in klados: read every secret, change and delete everything on every cluster, open shells, and agree to other plugins, whatever its permissions above say. Trust it only if you would run a program of its author on this computer."

// InstalledPlugin is what InstallPlugin or AgreeToPlugin installed.
type InstalledPlugin struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	From    string `json:"from,omitempty"`
}

// PluginAnswer has the question to ask first, or what was installed, or neither:
// it is done.
type PluginAnswer struct {
	Question  *PluginQuestion
	Installed *InstalledPlugin
}

// pluginQuestion waits for the user. The files of a plugin that is not
// installed are staged for as long.
type pluginQuestion struct {
	PluginQuestion
	p      *plugin.LoadedPlugin
	staged *plugin.Staged
	source string
	// about is what the answer holds for: the manifest, the JavaScript, and what is
	// installed.
	about string
}

// maxQuestions is how many questions wait at most; the oldest is forgotten.
const maxQuestions = 8

var errQuestionGone = errors.New("this question is not open any more; start again")

// ErrAsks is of a plugin that is off until the user agrees to it.
var ErrAsks = errors.New("it is off until you agree to it on the plugins page")

const (
	asksFirst = "Nobody has agreed yet to what it may do."
	asksMore  = "It asks for more than you agreed to."
)

// asks is why the plugin in dir may not run, "" when it may.
func (s *PluginService) asks(dir string, m *types.ManifestV1Json) string {
	c, ok := s.consent(m.Name)
	switch {
	case !ok || c.Dir != filepath.Base(dir):
		return asksFirst
	case !c.Covers(dir, m):
		return asksMore
	}
	return ""
}

func (s *PluginService) consent(name string) (plugin.Consent, bool) {
	if s.consents == nil {
		return plugin.Consent{}, false
	}
	return s.consents.Get(name)
}

// offEntry is the entry of the plugin in dir when it is not to run, else nil: it
// is disabled, or asks first. Nothing but its manifest is read.
func (s *PluginService) offEntry(dir string) *plugin.LoadedPlugin {
	p := s.loader.Disabled(dir)
	if slices.Contains(s.disabledPlugins(), p.Manifest.Name) {
		p.Status = plugin.StatusDisabled
		return p
	}
	if p.Status == plugin.StatusErrored {
		return nil // loading it says why
	}
	if why := s.asks(dir, p.Manifest); why != "" {
		p.Status, p.ErrorMessage = plugin.StatusAsks, why
		return p
	}
	return nil
}

// settle decides what of a loaded plugin runs. An error says that nothing does,
// and it is listed as off then. The caller holds lc.
func (s *PluginService) settle(p *plugin.LoadedPlugin) error {
	switch {
	case p.Status == plugin.StatusDisabled || slices.Contains(s.disabledPlugins(), p.Manifest.Name):
		p.Status, p.ErrorMessage = plugin.StatusDisabled, ""
	case p.Status != plugin.StatusAsks:
		why := s.asks(p.Dir, p.Manifest)
		if why == "" {
			s.settleComponents(p)
			return nil
		}
		p.Status, p.ErrorMessage = plugin.StatusAsks, why
	}
	off := errDisabled
	if p.Status == plugin.StatusAsks {
		off = ErrAsks
	}
	s.listOff(p)
	return off
}

func (s *PluginService) listOff(p *plugin.LoadedPlugin) {
	status, why := p.Status, p.ErrorMessage
	if s.registry.RegisterFailed(p) != nil {
		// Another folder has the name. Its plugin stays what it is.
		s.listFailed(s.registry, p.Dir, fmt.Errorf("another plugin is called %q; remove one of the two folders", p.Manifest.Name))
		return
	}
	name := p.Manifest.Name
	s.registry.SetStatus(name, status, why)
	s.mu.Lock()
	s.pluginDirs[name] = p.Dir
	s.mu.Unlock()
}

// settleComponents decides whether the JavaScript of a loaded plugin runs.
func (s *PluginService) settleComponents(p *plugin.LoadedPlugin) {
	c, _ := s.consent(p.Manifest.Name)
	p.NoComponents = c.Components == ""
	if p.NoComponents || c.Development || p.Components() == 0 {
		return
	}
	if digest, err := plugin.ComponentsDigest(p.Dir); err != nil || digest != c.Components {
		p.NoComponents, p.ComponentsChanged = true, true
	}
}

// ComponentsDir is the folder of a plugin whose JavaScript klados serves to its
// window: one that runs, and that the user trusts.
func (s *PluginService) ComponentsDir(name string) (string, bool) {
	if s.registry == nil {
		return "", false
	}
	return s.registry.ComponentsDir(name)
}

// InstallPlugin installs a plugin from an OCI reference (oci://...), a directory
// path, or an OCI archive (.oci.tar / .oci.tar.gz). One that asks for more than
// the user agreed to is not installed: the answer has the question.
func (s *PluginService) InstallPlugin(path string) (PluginAnswer, error) {
	return s.InstallPluginWith(path, plugin.RemoteOpts{})
}

// InstallPluginWith is InstallPlugin with credentials for the registry.
func (s *PluginService) InstallPluginWith(path string, opts plugin.RemoteOpts) (PluginAnswer, error) {
	if s.loader == nil {
		return PluginAnswer{}, errors.New("plugin loader not initialized")
	}
	var source string
	var fetch func(into string) error
	if strings.HasPrefix(path, "oci://") {
		source = plugin.Repository(path)
		host, _, _ := strings.Cut(source, "/")
		s.appService.Config().Read(func(c *config.Config) { opts.Insecure = opts.Insecure || slices.Contains(c.InsecureRegistries, host) })
		pull := s.pullFn
		if pull == nil {
			pull = plugin.PullFromRegistry
		}
		fetch = func(into string) error { return pull(path, into, opts) }
	} else {
		var err error
		if fetch, err = plugin.FetchLocal(path); err != nil {
			return PluginAnswer{}, err
		}
	}
	staged, err := plugin.Stage(s.pluginsDir, fetch)
	if err != nil {
		return PluginAnswer{}, err
	}
	p, err := s.loadWithin(staged.Dir)
	if err != nil {
		staged.Discard()
		return PluginAnswer{}, fmt.Errorf("it was not installed: %w", err)
	}
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.closed {
		staged.Discard()
		return PluginAnswer{}, errQuitting
	}
	q, err := s.question(p, staged, source)
	if err != nil {
		staged.Discard()
		return PluginAnswer{}, err
	}
	if len(q.Reasons) == 0 {
		return s.install(q, false)
	}
	return s.open(q), nil
}

// NewPluginInstaller is a PluginService for the command line, which installs
// plugins and asks about them, and loads none.
func NewPluginInstaller(ctx context.Context, cfg *config.Config) (*PluginService, error) {
	s := NewPluginService(NewAppService(cfg, nil, ctx, nil, nil), nil)
	s.ctx, s.installs, s.registry = ctx, true, plugin.NewRegistry(ctx)
	s.pluginsDir = pluginsFolder()
	var err error
	if s.loader, err = plugin.NewLoader(s.pluginsDir); err != nil {
		return nil, err
	}
	err = s.adoptConsents()
	return s, err
}

func pluginsFolder() string { return filepath.Join(xdg.DataHome, "klados", "plugins") }

// adoptConsents reads what the user agreed to. The plugins that are there when
// klados asks for the first time count as agreed to.
func (s *PluginService) adoptConsents() error {
	s.consents = plugin.NewConsents(filepath.Join(xdg.ConfigHome, "klados"))
	dirs, err := s.loader.Dirs()
	if err != nil {
		return err
	}
	if err := s.consents.Adopt(s.loader, dirs); err != nil {
		return err
	}
	var disabled []string
	s.appService.Config().Read(func(c *config.Config) { disabled = slices.Clone(c.DisabledPlugins) })
	return s.consents.AdoptDisabled(disabled)
}

func (s *PluginService) open(q *pluginQuestion) PluginAnswer {
	q.ID = rand.Text()
	s.questions = append(s.questions, q)
	if len(s.questions) > maxQuestions {
		s.close(s.questions[0])
	}
	return PluginAnswer{Question: &q.PluginQuestion}
}

// close forgets a question, and what was fetched for it.
func (s *PluginService) close(q *pluginQuestion) {
	s.questions = slices.DeleteFunc(s.questions, func(o *pluginQuestion) bool { return o == q })
	if q.staged != nil {
		q.staged.Discard()
	}
}

// question compares a loaded plugin with the installed one of its name. Without
// a reason there is nothing to ask. The caller holds lc.
func (s *PluginService) question(p *plugin.LoadedPlugin, staged *plugin.Staged, source string) (*pluginQuestion, error) {
	m := p.Manifest
	had, agreed := s.consent(m.Name)
	dir, old, err := s.installedAs(m.Name)
	if err != nil {
		return nil, err
	}
	installed := old != nil
	if agreed = agreed && (!installed || had.Dir == filepath.Base(dir)); !agreed {
		had = plugin.Consent{}
	}
	digest, err := plugin.ManifestDigest(p.Dir)
	if err != nil {
		return nil, err
	}
	now := ""
	if installed {
		if now, err = plugin.ManifestDigest(dir); err != nil {
			now = err.Error()
		}
	}
	code := ""
	if p.Components() > 0 {
		if code, err = plugin.ComponentsDigest(p.Dir); err != nil {
			code = err.Error()
		}
	}
	about, err := json.Marshal([]any{digest, code, dir, now, had})
	if err != nil {
		return nil, err
	}
	q := &pluginQuestion{p: p, staged: staged, source: source, about: string(about)}
	q.PluginQuestion = PluginQuestion{
		Kind: QuestionInstall, Name: m.Name, DisplayName: plainLine(m.DisplayName, 80), Version: versionWords(m.Version), Source: plainLine(source, 200), Scope: plugin.GrantScope,
	}
	if m.Description != nil {
		q.Description = plainLine(*m.Description, 300)
	}
	keys := plugin.PermissionKeys(m.Permissions)
	if staged == nil && slices.Contains(had.Permissions, plugin.KeyBackgroundWrites) && !slices.Contains(keys, plugin.KeyBackgroundWrites) {
		keys = append(keys, plugin.KeyBackgroundWrites)
	}
	q.Grants = plugin.Grants(p, keys, had.Permissions)
	trusted := had.Components != ""
	if n := p.Components(); n > 0 {
		trusted = trusted && (code == had.Components || had.Development && staged == nil)
		q.Components = &ComponentsQuestion{Count: n, Trusted: trusted, Text: componentsText}
	}
	says := func(format string, args ...any) { q.Reasons = append(q.Reasons, fmt.Sprintf(format, args...)) }
	switch {
	case staged == nil:
		q.Kind = QuestionReview
		switch {
		case !agreed:
			says("It is in the plugins folder, and nobody has agreed yet to what it may do.")
		case !had.Covers(dir, m):
			says("Its files changed on disk, and it asks for more than you agreed to.")
		case !had.Confirmed:
			says("It was installed before klados asked, and runs with all of this until you say otherwise.")
		}
		return q, nil
	case !installed:
		says("klados asks before a plugin runs for the first time.")
		if left, _ := os.ReadDir(plugin.DataDir(m.Name)); len(left) > 0 && slices.Contains(keys, "wasi.filesystem") {
			says("It gets the files that an earlier plugin of its name left in its folder.")
		}
		return q, nil
	}
	q.Kind = QuestionUpgrade
	q.From = versionWords(old.Version)
	from, errFrom := semver.ParseTolerant(old.Version)
	to, errTo := semver.ParseTolerant(m.Version)
	switch {
	case (errFrom != nil || errTo != nil) && m.Version != old.Version:
		q.Kind = QuestionDowngrade
		says("klados cannot tell whether it is newer than the installed version %s.", q.From)
	case errFrom == nil && errTo == nil && to.LT(from):
		q.Kind = QuestionDowngrade
		says("It is older than the installed version %s.", q.From)
	}
	switch {
	case !agreed:
		says("%s", asksFirst)
	case len(had.Asks(m)) > 0:
		says("%s", asksMore)
	}
	if agreed && source != had.Source {
		says("It comes from %s. The installed one came from %s.", sourceWords(source), sourceWords(had.Source))
	}
	if agreed && m.DisplayName != had.DisplayName {
		says("It calls itself %q. The installed one is called %q.", q.DisplayName, plainLine(had.DisplayName, 80))
	}
	if had.Components != "" && q.Components != nil && !trusted {
		says("It has other JavaScript than you trusted.")
	}
	if len(q.Reasons) > 0 {
		if _, err := os.Stat(filepath.Join(dir, "storage.json")); err == nil && slices.Contains(keys, plugin.KeyStorage) {
			says("It gets what the installed one stored.")
		}
	}
	return q, nil
}

// installedAs is the folder that a plugin of the name has, or would get, and the
// manifest of the one in it, if there is one.
func (s *PluginService) installedAs(name string) (dir string, m *types.ManifestV1Json, err error) {
	if dir, ok := s.dir(name); ok {
		return dir, s.registry.GetLoadedPlugin(name).Manifest, nil
	}
	// Not listed: it came while klados runs, or is still loading, or nothing is
	// ever listed (NewPluginInstaller).
	dir = filepath.Join(s.pluginsDir, name)
	c, _ := s.consent(name)
	dirs, err := s.loader.Dirs()
	if err != nil {
		return "", nil, err
	}
	for _, d := range append([]string{filepath.Join(s.pluginsDir, c.Dir), dir}, dirs...) {
		if slices.Contains(dirs, d) {
			if m := s.loader.Disabled(d).Manifest; m.Name == name {
				return d, m, nil
			}
		}
	}
	if _, err := os.Lstat(dir); err == nil {
		return "", nil, fmt.Errorf("the folder %s has something else in it; remove that first", dir)
	}
	return dir, nil, nil
}

var plainVersion = regexp.MustCompile(`^[0-9A-Za-z.+~_-]*$`)

// versionWords is a version as it stands in klados' own sentences. A manifest may
// have any text there, which is quoted.
func versionWords(version string) string {
	version = plainLine(version, 40)
	if plainVersion.MatchString(version) {
		return version
	}
	return strconv.Quote(version)
}

func sourceWords(source string) string {
	if source == "" {
		return "a file"
	}
	return plainLine(source, 200)
}

// ReviewPlugin gives the question about a plugin in the plugins folder.
func (s *PluginService) ReviewPlugin(name string) (PluginAnswer, error) {
	s.lc.Lock()
	defer s.lc.Unlock()
	q, err := s.review(name)
	if err != nil {
		return PluginAnswer{}, err
	}
	return s.open(q), nil
}

func (s *PluginService) review(name string) (*pluginQuestion, error) {
	dir, ok := s.dir(name)
	if !ok {
		return nil, fmt.Errorf("plugin dir not found for %q", name)
	}
	p, err := s.loadWithin(dir)
	if err != nil {
		return nil, err
	}
	if p.Manifest.Name != name {
		if other, taken := s.dir(p.Manifest.Name); taken && other != dir {
			return nil, fmt.Errorf("another plugin is called %q; remove one of the two folders", p.Manifest.Name)
		}
	}
	c, _ := s.consent(p.Manifest.Name)
	return s.question(p, nil, c.Source)
}

// AgreeToPlugin is the user's yes to a question, with components also to the
// plugin's JavaScript. When what it was about changed, the answer is the
// question as it is now.
func (s *PluginService) AgreeToPlugin(id string, components bool) (PluginAnswer, error) {
	s.lc.Lock()
	defer s.lc.Unlock()
	i := slices.IndexFunc(s.questions, func(q *pluginQuestion) bool { return q.ID == id })
	if i < 0 {
		return PluginAnswer{}, errQuestionGone
	}
	q := s.questions[i]
	var now *pluginQuestion
	var err error
	if q.staged != nil {
		var p *plugin.LoadedPlugin
		if p, err = s.loadWithin(q.staged.Dir); err == nil {
			now, err = s.question(p, q.staged, q.source)
		}
	} else {
		now, err = s.review(q.Name)
	}
	if err != nil {
		s.close(q)
		return PluginAnswer{}, err
	}
	s.questions = slices.Delete(s.questions, i, i+1)
	if now.about != q.about {
		now.Reasons = append([]string{"What this is about changed since you were asked. Look at it again."}, now.Reasons...)
		return s.open(now), nil
	}
	if q.staged != nil {
		return s.install(now, components)
	}
	return PluginAnswer{}, s.agreeInPlace(now, components)
}

// agreeInPlace keeps the consent to a plugin that is installed already, and has
// it run when that changes anything.
func (s *PluginService) agreeInPlace(q *pluginQuestion, components bool) error {
	name := q.p.Manifest.Name
	had, _ := s.consent(name)
	c, err := s.agreed(q, components)
	if err != nil {
		return err
	}
	if had.Dir == c.Dir {
		c.Development = had.Development
	}
	s.keep(func(all map[string]plugin.Consent) { all[name] = c })
	if _, _, active := s.registry.Active(q.Name); active && had.Components == c.Components {
		s.announce()
		return nil
	}
	if slices.Contains(s.disabledPlugins(), name) {
		s.announce()
		return nil
	}
	return s.reloadLocked(q.Name)
}

// agreed is the consent that the user's yes to q gives.
func (s *PluginService) agreed(q *pluginQuestion, components bool) (plugin.Consent, error) {
	c, err := plugin.NewConsent(q.p.Dir, q.p.Manifest)
	if err != nil {
		return c, err
	}
	c.Confirmed, c.Source = true, q.source
	for _, g := range q.Grants {
		for _, key := range g.Keys {
			if !slices.Contains(c.Permissions, key) {
				c.Permissions = append(c.Permissions, key)
			}
		}
	}
	if components && q.Components != nil {
		c.Components, err = plugin.ComponentsDigest(q.p.Dir)
	}
	return c, err
}

func (s *PluginService) keep(fn func(all map[string]plugin.Consent)) {
	if err := s.consents.Update(fn); err != nil {
		slox.Error(s.ctx, "the consent to a plugin could not be saved; it is asked for again after the next start", "error", err)
	}
}

// install puts a staged plugin in the place of the installed one, and has it
// run. The caller holds lc.
func (s *PluginService) install(q *pluginQuestion, components bool) (PluginAnswer, error) {
	name := q.p.Manifest.Name
	had, hadAny := s.consent(name)
	c, err := s.agreed(q, components)
	if err != nil {
		q.staged.Discard()
		return PluginAnswer{}, err
	}
	if len(q.Reasons) == 0 {
		// Nobody was asked, so nothing is confirmed that was not.
		c.Confirmed = had.Confirmed
		if q.Components != nil {
			c.Components = had.Components
		}
	}
	dir, old, err := s.installedAs(name)
	if err != nil {
		q.staged.Discard()
		return PluginAnswer{}, err
	}
	c.Dir = filepath.Base(dir)
	delete(s.unadopted, dir)
	reloaded := s.registry.Reloading(name)
	defer reloaded()
	if _, listed := s.dir(name); listed {
		s.appService.Emit("plugin:reloading", map[string]string{"name": name})
		s.unlist(name)
		s.mu.Lock()
		delete(s.storages, name)
		s.mu.Unlock()
	}
	// Before the files: a klados that finds them must find the consent.
	s.keep(func(all map[string]plugin.Consent) { all[name] = c })
	failed := q.staged.Install(dir)
	if failed != nil {
		s.keep(func(all map[string]plugin.Consent) {
			if delete(all, name); hadAny {
				all[name] = had
			}
		})
		if old == nil {
			return PluginAnswer{}, failed
		}
	}
	err = s.bringUp(dir)
	reloaded()
	s.appService.Emit("plugins:loaded", len(s.registry.GetPlugins()))
	switch {
	case failed != nil:
		return PluginAnswer{}, fmt.Errorf("the installed version stays: %w", failed)
	case err != nil:
		return PluginAnswer{}, fmt.Errorf("loading plugin: %w", err)
	}
	return PluginAnswer{Installed: &InstalledPlugin{Name: name, Version: q.Version, From: q.From}}, nil
}

// bringUp loads and starts what is in dir, or lists it as off.
func (s *PluginService) bringUp(dir string) error {
	if s.installs {
		return nil
	}
	p, err := s.registerDir(dir)
	if errors.Is(err, ErrAsks) || errors.Is(err, errDisabled) {
		return nil
	}
	if err != nil {
		return err
	}
	s.initPluginRuntime(p)
	s.watch(p.Manifest.Name, dir)
	s.columnsChanged(s.registry.ColumnGVRs(p.Manifest.Name))
	return nil
}

var errDisabled = errors.New("it is disabled")

// DeclinePlugin is the user's no.
func (s *PluginService) DeclinePlugin(id string) {
	s.lc.Lock()
	defer s.lc.Unlock()
	for _, q := range slices.Clone(s.questions) {
		if q.ID == id {
			s.close(q)
		}
	}
}

// TrustPluginComponents lets the plugin's JavaScript run in klados as it is now,
// or not.
func (s *PluginService) TrustPluginComponents(name string, on bool) error {
	return s.change(name, func(dir string, c *plugin.Consent) error {
		c.Components = ""
		if !on {
			return nil
		}
		var err error
		c.Components, err = plugin.ComponentsDigest(dir)
		return err
	})
}

// DevelopPlugin has the plugin run whatever its files on disk come to ask for,
// or not.
func (s *PluginService) DevelopPlugin(name string, on bool) error {
	return s.change(name, func(_ string, c *plugin.Consent) error {
		c.Development = on
		return nil
	})
}

// change changes a consent and loads the plugin anew under it.
func (s *PluginService) change(name string, fn func(dir string, c *plugin.Consent) error) error {
	s.lc.Lock()
	defer s.lc.Unlock()
	dir, ok := s.dir(name)
	c, agreed := s.consent(name)
	if !ok || !agreed || c.Dir != filepath.Base(dir) {
		return fmt.Errorf("agree to what the plugin %q may do first", name)
	}
	if err := fn(dir, &c); err != nil {
		return err
	}
	s.keep(func(all map[string]plugin.Consent) { all[name] = c })
	if slices.Contains(s.disabledPlugins(), name) {
		s.announce()
		return nil
	}
	if err := s.reloadLocked(name); !errors.Is(err, ErrAsks) {
		return err
	}
	return nil
}
