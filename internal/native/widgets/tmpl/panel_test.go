package tmpl

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func (r *rig) click(id string) {
	r.Helper()
	testza.AssertNoError(r, r.w.TestClick(id))
	r.frames(2)
}

func (r *rig) key(id string, k gui.KeyCode) {
	r.Helper()
	testza.AssertNoError(r, r.w.TestKey(id, k, gui.ModNone))
	r.frames(2)
}

// hears finds what a screen reader is told of an element by its name.
func (r *rig) hears(role gui.AccessRole, name string) *gui.A11yNode {
	for i := range r.desk.nodes {
		if n := &r.desk.nodes[i]; n.Role == role && n.Label == name {
			return n
		}
	}
	return nil
}

func (r *rig) reads(text string) bool { return r.hears(gui.AccessRoleStaticText, text) != nil }

func page(blocks string) string { return `{"model":"model/1.0","blocks":[` + blocks + `]}` }

func fieldsOf(k string, pairs ...string) string {
	var items []string
	for i := 0; i < len(pairs); i += 2 {
		items = append(items, fmt.Sprintf(`{"label":%q,"value":%s}`, pairs[i], pairs[i+1]))
	}
	return fmt.Sprintf(`{"t":"fields","k":%q,"items":[%s]}`, k, strings.Join(items, ","))
}

// A card folds to its header, by mouse and keyboard, and stays so.
func TestFoldACard(t *testing.T) {
	model := func(phase string) string {
		return page(`{"t":"card","k":"0","title":"web","collapsible":true,"badge":{"t":"badge","text":"` + phase + `"},"actions":[{"kind":"copy","label":"Copy"}],"blocks":[{"t":"text","k":"0.0","text":"inside"}]},
			{"t":"card","k":"1","title":"db","collapsible":true,"collapsed":true,"onClick":{"kind":"navigate","label":"Open"},"blocks":[{"t":"text","k":"1.0","text":"hidden"}]}`)
	}
	r := newRig(t, 600, 400, model("Waiting"))
	testza.AssertTrue(t, r.reads("inside"))
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "web").State.Has(gui.AccessStateExpanded))
	r.click("panel:0:fold")
	testza.AssertFalse(t, r.reads("inside"))
	testza.AssertNil(t, r.hears(gui.AccessRoleButton, "Copy"))
	testza.AssertFalse(t, r.hears(gui.AccessRoleButton, "web").State.Has(gui.AccessStateExpanded))
	r.set(model("Running"))
	r.frames(2)
	testza.AssertTrue(t, r.reads("Running"))
	testza.AssertFalse(t, r.reads("inside"))
	r.key("panel:0:fold", gui.KeyEnter)
	testza.AssertTrue(t, r.reads("inside"))

	testza.AssertFalse(t, r.reads("hidden"))
	testza.AssertNotNil(t, r.hears(gui.AccessRoleLink, "db")) // the title still leads there
	r.key("panel:1:fold", gui.KeySpace)
	testza.AssertTrue(t, r.reads("hidden"))
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Details of db").State.Has(gui.AccessStateExpanded))
	testza.AssertEqual(t, 0, len(r.done))
}

// The badge of a card takes what it needs, and its title the rest.
func TestTheTitleOfACardBesideItsBadge(t *testing.T) {
	r := newRig(t, 380, 300, page(`{"t":"card","k":"0","title":"pods.guard.example.com","collapsible":true,"badge":{"t":"badge","text":"Fail"},"blocks":[]}`))
	fold, ok := r.w.TestRender(nil).FindByID("panel:0:fold")
	testza.AssertTrue(t, ok)
	testza.AssertLess(t, fold.Shape.Height, float32(28), "one line")
}

// An update leaves what the user did, and works out only what is new.
func TestUpdate(t *testing.T) {
	model := func(phase string) string {
		return page(fieldsOf("0", "Phase", `{"t":"text","text":"`+phase+`","copy":"`+phase+`"}`) + `,
			{"t":"code","k":"1","language":"yaml","text":"a: 1\nb: 2"},
			{"t":"markdown","k":"2","doc":{"blocks":[{"kind":"paragraph","inlines":[{"kind":"text","text":"About"}]}]}},
			{"t":"section","k":"3","title":"More","collapsible":true,"blocks":[{"t":"text","k":"3.0","text":"inside"}]},
			{"t":"tabs","k":"4","tabs":[{"id":"a","label":"A","blocks":[{"t":"text","k":"4.0","text":"first"}]},{"id":"b","label":"B","blocks":[{"t":"text","k":"4.1","text":"second"}]}]}`)
	}
	r := newRig(t, 600, 260, model("Pending"))
	testza.AssertTrue(t, r.reads("inside"))
	r.click("panel:3:fold")
	testza.AssertFalse(t, r.reads("inside"))
	r.key("panel:4:tab-a", gui.KeyRight)
	testza.AssertTrue(t, r.reads("second"))
	testza.AssertTrue(t, r.w.IsFocus("panel:4:tab-b"))
	testza.AssertNoError(t, r.w.TestScroll("page", 0, -40))
	_, before, err := r.w.TestScrollOffset("page")
	testza.AssertNoError(t, err)

	made := r.p.Made
	r.set(model("Running"))
	r.frames(2)
	testza.AssertTrue(t, r.reads("Running"))
	testza.AssertFalse(t, r.reads("inside"))
	testza.AssertTrue(t, r.reads("second"))
	testza.AssertTrue(t, r.w.IsFocus("panel:4:tab-b"))
	_, after, err := r.w.TestScrollOffset("page")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, before, after)
	testza.AssertEqual(t, made, r.p.Made) // neither the code nor the paragraph

	// The same model again draws nothing.
	shown := r.p.model
	r.set(model("Running"))
	testza.AssertTrue(t, shown == r.p.model)
	testza.AssertFalse(t, r.w.FrameFn())
}

// A frame is drawn when a text of the last one turns, not before.
func TestTicks(t *testing.T) {
	r := newRig(t, 600, 300, page(fieldsOf("0", "Age", `{"t":"time","at":"2026-12-20T11:58:30Z"}`, "Left", `{"t":"duration","until":"2026-12-20T14:00:00Z"}`)))
	testza.AssertTrue(t, r.reads("1 minute ago"))
	testza.AssertEqual(t, noon.Add(time.Millisecond), r.p.wake.Truncate(time.Millisecond)) // "2h" turns to "1h59m"
	r.now = noon.Add(time.Second)
	r.w.InvalidateLayout()
	r.frames(1)
	testza.AssertEqual(t, noon.Add(30*time.Second), r.p.wake)
	r.now = noon.Add(30 * time.Second)
	r.w.InvalidateLayout()
	r.frames(2)
	testza.AssertTrue(t, r.reads("2 minutes ago"))
	r.p.Close()
	testza.AssertFalse(t, r.p.timer.Stop())
}

func TestSkeletonWaits(t *testing.T) {
	r := newRig(t, 600, 300, page(`{"t":"fields","k":"0","state":"pending"},{"t":"text","k":"1","text":"below"}`))
	bars := func() (n int) {
		for _, c := range r.w.Renderers() {
			if c.Color == look.Current().Placeholder {
				n++
			}
		}
		return n
	}
	below := func() float32 { return r.hears(gui.AccessRoleStaticText, "below").Y }
	testza.AssertEqual(t, 0, bars())
	y := below()
	testza.AssertEqual(t, noon.Add(flash), r.p.wake)
	r.now = noon.Add(flash)
	r.w.InvalidateLayout()
	r.frames(2)
	testza.AssertGreater(t, bars(), 3)
	testza.AssertEqual(t, y, below())
}

// A block that cannot be drawn costs that block, until it is another one.
func TestPanicIsContained(t *testing.T) {
	old := drawn["chart"]
	defer func() { drawn["chart"] = old }()
	Register("chart", func(_ Place, b *panelview.Block) gui.View { panic("boom " + b.Key) })
	r := newRig(t, 600, 300, page(`{"t":"text","k":"0","text":"before"},{"t":"chart","k":"1"},{"t":"text","k":"2","text":"after"}`))
	testza.AssertTrue(t, r.reads("before"))
	testza.AssertTrue(t, r.reads("after"))
	n := r.hears(gui.AccessRoleGroup, "This part could not be shown")
	testza.AssertEqual(t, caught.Err.Error(), n.Description, "the value of a panic may quote an object")
	Register("chart", func(at Place, _ *panelview.Block) gui.View { return at.Text("a chart", Ink{}) })
	r.w.InvalidateLayout()
	r.frames(2)
	testza.AssertFalse(t, r.reads("a chart"))
	r.set(page(`{"t":"text","k":"0","text":"before"},{"t":"chart","k":"1","unit":"bytes"}`))
	r.frames(2)
	testza.AssertTrue(t, r.reads("a chart"))

	// In the toolkit, while it lays out what the panel gave it.
	Register("chart", func(Place, *panelview.Block) gui.View {
		return gui.ViewFunc(func(*gui.Window) gui.View { panic("late") })
	})
	r.set(page(`{"t":"chart","k":"1","unit":"cpu"}`))
	r.frames(2)
	testza.AssertEqual(t, caught.Err.Error(), r.hears(gui.AccessRoleGroup, "This part could not be shown").Description)
}

func TestCopyAndLinks(t *testing.T) {
	r := newRig(t, 900, 400, page(fieldsOf("0",
		"Name", `{"t":"text","text":"web","copy":"web-0"}`,
		"Node", `{"t":"ref","ref":{"gvr":"core.v1.nodes","name":"n1","kind":"Node"}}`,
		"Gone", `{"t":"ref","ref":{"gvr":"x.v1.ys","name":"y1","kind":"Y","served":false}}`,
		"Docs", `{"t":"link","url":"https://example.com/a","text":"docs"}`,
		"Bad", `{"t":"link","url":"javascript:alert(1)","text":"docs"}`,
		"Lies", `{"t":"link","url":"file:///etc/passwd","safe":true}`,
		"Do", `{"t":"text","text":"open it","onClick":{"t":"action","id":"1","k":"1","kind":"open","ref":{"name":"n2"},"label":"Open","mutates":false}}`,
		"Labels", `{"t":"labels","gvr":"core.v1.pods","items":[{"key":"app","value":"web"}]}`)+`,
		{"t":"markdown","k":"1","doc":{"blocks":[{"kind":"paragraph","inlines":[{"kind":"text","text":"See "},{"kind":"link","href":"https://evil.net/x","inlines":[{"kind":"text","text":"https://bank.com"}]},{"kind":"link","href":"javascript:x()","inlines":[{"kind":"text","text":"this"}]}]}]}}`))
	r.click("panel:0:f-Name:copy")
	r.click("panel:0:f-Node:open")
	r.key("panel:0:f-Docs:open", gui.KeyEnter)
	r.click("panel:0:f-Do:do")
	r.click("panel:0:f-Labels:app:filter")
	r.click("panel:0:f-Labels:app:copy")
	r.click("panel:1:p1:link0")
	testza.AssertEqual(t, []string{"copy web-0", "open n1", "external https://example.com/a", "open Open", "filter core.v1.pods app=web", "copy app=web", "external https://evil.net/x"}, r.done)
	testza.AssertNoError(t, r.w.TestFocus("panel:1:p1:link0"))
	r.frames(3)
	r.shoot("focus-link")
	// The target of a link is there to read, whatever its text says.
	testza.AssertTrue(t, r.reads("See https://bank.com (evil.net)this (javascript:x())"))
	for _, n := range r.desk.nodes {
		if n.Role == gui.AccessRoleLink {
			testza.AssertContains(t, []string{"n1", "docs", "open it", "https://bank.com"}, n.Label)
			testza.AssertFalse(t, strings.Contains(n.Description, "javascript") || strings.Contains(n.Description, "file:"))
		}
	}
	testza.AssertEqual(t, "Kind Y is not served by this cluster", r.hears(gui.AccessRoleStaticText, "y1").Description)
}

func TestSecret(t *testing.T) {
	const at = `{"t":"secret","key":"password","name":"db","namespace":"shop","rev":"%s"}`
	of := func(rev string) string { return page(fieldsOf("0", "Password", fmt.Sprintf(at, rev))) }
	r := newRig(t, 600, 300, of("1"))
	id := "panel:0:f-Password"
	reveal := func(b64 string) {
		t.Helper()
		r.click(id + ":reveal")
		testza.AssertFalse(t, r.copies)
		r.reveal(b64, nil)
		r.frames(2)
	}
	r.click(id + ":reveal")
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Reveal value of password").State.Has(gui.AccessStateBusy))
	r.reveal("aHVudGVyMg==", nil)
	r.frames(2)
	testza.AssertTrue(t, r.reads("hunter2"))
	// It shows for as long as the user wants, and is copied as it is by then.
	r.now = noon.Add(time.Hour)
	r.w.InvalidateLayout()
	r.frames(2)
	testza.AssertTrue(t, r.reads("hunter2"))
	r.click(id + ":copy")
	testza.AssertTrue(t, r.copies)
	r.reveal("bmV3ZXI=", nil)
	r.frames(2)
	testza.AssertEqual(t, []string{"copy newer"}, r.done)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleButton, "Copied value of password"))
	r.click(id + ":reveal")
	r.frames(2)
	testza.AssertFalse(t, r.reads("hunter2"))
	testza.AssertEqual(t, "", r.p.secrets[id].text.Text)

	r.click(id + ":reveal")
	r.reveal("", errors.New("not allowed"))
	r.frames(2)
	testza.AssertEqual(t, "not allowed", r.hears(gui.AccessRoleImage, "Error").Description)

	// Gone with a change of the Secret, and when nobody looks.
	reveal("aHVudGVyMg==")
	r.set(of("2"))
	r.frames(2)
	testza.AssertFalse(t, r.reads("hunter2"))
	reveal("aHVudGVyMg==")
	r.p.Rest()
	testza.AssertLen(t, r.p.secrets, 0)
	r.w.InvalidateLayout()
	r.frames(2)
	testza.AssertFalse(t, r.reads("hunter2"))

	reveal("")
	testza.AssertTrue(t, r.reads("(empty)"))
	r.click(id + ":reveal")
	r.frames(2)
	reveal("/wA=")
	testza.AssertTrue(t, r.reads("ff 00"))
	testza.AssertTrue(t, r.reads("Not text, 2 bytes. Copy gives its base64"))

	// An answer that comes when the value is gone is not kept.
	r.click(id + ":reveal")
	r.frames(2)
	r.click(id + ":reveal")
	r.set(page(`{"t":"text","k":"0","text":"other"}`))
	r.frames(2)
	r.reveal("aHVudGVyMg==", nil)
	testza.AssertLen(t, r.p.secrets, 0)
}

// Icons, images, labels and Secrets are in no model of the conformance suite.
func TestIconsAndImages(t *testing.T) {
	dir := t.TempDir()
	for name, width := range map[string]int{"logo.png": 16, "bomb.png": maxPixels + 1} {
		var data bytes.Buffer
		testza.AssertNoError(t, png.Encode(&data, image.NewGray(image.Rect(0, 0, width, 8))))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, name), data.Bytes(), 0o600))
	}
	model := page(fieldsOf("0",
		"Icon", `{"t":"icon","icon":"box","label":"Rolling out","tone":"info"}`,
		"New", `{"t":"icon","icon":"hologram","label":"Later"}`,
		"Logo", `{"t":"image","src":"/plugins/x/assets/logo.png","alt":"Logo","size":"l"}`,
		"Bomb", `{"t":"image","src":"/plugins/x/assets/bomb.png","alt":"Bomb"}`,
		"Remote", `{"t":"image","src":"https://evil.net/a.png","alt":"Remote"}`,
		"Outside", `{"t":"image","src":"/plugins/../../etc/a.png","alt":"Outside"}`,
		"Secret", `{"t":"secret","key":"tls.crt"}`,
		"Labels", `{"t":"labels","gvr":"core.v1.pods","items":[{"key":"app","value":"web"},{"key":"app.kubernetes.io/managed-by","value":"Helm"}],"more":3}`))
	r := newRig(t, 700, 300, model)
	var asked []string
	r.p.opt.Handlers.Asset = func(src string) string {
		asked = append(asked, src)
		return filepath.Join(dir, filepath.Base(src))
	}
	r.w.InvalidateLayout()
	r.frames(3)
	r.shoot("own-values")
	for _, src := range asked {
		testza.AssertTrue(t, strings.HasPrefix(src, "/plugins/x/assets/"), src)
	}
	logo := r.hears(gui.AccessRoleImage, "Logo")
	testza.AssertEqual(t, []float32{128, 64}, []float32{logo.W, logo.H})
	for _, name := range []string{"Rolling out", "Later", "Logo"} {
		testza.AssertNotNil(t, r.hears(gui.AccessRoleImage, name), name)
	}
	for _, text := range []string{"Bomb", "Remote", "Outside", "••••••", "+3 more"} {
		testza.AssertTrue(t, r.reads(text), text)
	}
	testza.AssertEqual(t, "List core.v1.pods with app=web", r.hears(gui.AccessRoleButton, "app=web").Description)
}

// An SVG file of a plugin is a stranger's too: go-gui makes 100,000 shapes of
// this one of 10 KB, which holds up the window for 20 seconds.
func TestImages_HostileSVG(t *testing.T) {
	shape := `<path id="a0" d="M0 0`
	for i := range 900 {
		shape += fmt.Sprintf("L%d %d", i*7919%997, i*104729%991)
	}
	shape += `Z"/>`
	for i := range 3 {
		shape += fmt.Sprintf(`<g id="a%d">`, i+1) + strings.Repeat(fmt.Sprintf(`<use href="#a%d"/>`, i), 40) + `</g>`
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"logo": `<path fill="#00f" d="M200 200h200v200H200z"/>`, "tangle": `<use href="#a3"/><defs>` + shape + `</defs>`,
	} {
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, name+".svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1000 1000">`+body+`</svg>`), 0o600))
	}
	r := newRig(t, 700, 300, page(fieldsOf("0", "a", `{"t":"text","text":"b"}`)))
	r.p.opt.Handlers.Asset = func(src string) string { return filepath.Join(dir, filepath.Base(src)) }
	took := testenv.CPU(t, func() {
		r.set(page(fieldsOf("0", "Logo", `{"t":"image","src":"/plugins/x/assets/logo.svg","alt":"Logo"}`, "Tangle", `{"t":"image","src":"/plugins/x/assets/tangle.svg","alt":"Tangle"}`)))
		r.frames(3)
	})
	testza.AssertTrue(t, took < 5*time.Second, took)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleImage, "Logo"))
	testza.AssertTrue(t, r.reads("Tangle"))
	r.set(page(fieldsOf("0", "Logo", `{"t":"image","src":"/plugins/x/assets/logo.svg","alt":"Logo"}`, "Again", `{"t":"image","src":"/plugins/x/assets/logo.svg","alt":"Again"}`)))
	r.frames(3)
	testza.AssertLen(t, r.p.drawings, 2)
}

func TestTabs(t *testing.T) {
	r := newRig(t, 600, 300, page(`{"t":"tabs","k":"0","tabs":[{"id":"a","label":"A","blocks":[]},{"id":"b","label":"B"},{"id":"c","label":"C"}]}`))
	r.key("panel:0:tab-a", gui.KeyLeft)
	r.frames(3)
	testza.AssertEqual(t, []string{"tab 0 c"}, r.done) // once, while it is on its way
	testza.AssertNotNil(t, r.hears(gui.AccessRoleImage, "Loading"))
	testza.AssertTrue(t, r.hears(gui.AccessRoleTabItem, "C").State.Has(gui.AccessStateSelected))
	r.key("panel:0:tab-c", gui.KeyHome)
	testza.AssertTrue(t, r.w.IsFocus("panel:0:tab-a"))
}

// A tab that somebody opened the panel at is chosen once, over an earlier choice.
func TestTabThatIsWanted(t *testing.T) {
	r := newRig(t, 600, 300, page(`{"t":"tabs","k":"0","tabs":[{"id":"a","label":"A","blocks":[]},{"id":"b","label":"B","blocks":[]}]}`))
	memory := panelview.NewSession()
	r.p.opt.Memory = memory.Memory(panelview.Scope{Kind: "p/page/all/"})
	chosen := func(name string) bool {
		r.w.InvalidateLayout()
		r.frames(3)
		return r.hears(gui.AccessRoleTabItem, name).State.Has(gui.AccessStateSelected)
	}
	memory.WantTab("p/page/all/", "nowhere")
	testza.AssertTrue(t, chosen("A"))
	memory.WantTab("p/page/all/", "b")
	testza.AssertTrue(t, chosen("B"))
	r.key("panel:0:tab-b", gui.KeyHome)
	testza.AssertTrue(t, chosen("A"), "the user's choice stays")
}

// The tooltip is there for the keyboard, and for a pointer that rests.
func TestTooltip(t *testing.T) {
	r := newRig(t, 600, 300, page(fieldsOf("0", "IP", `{"t":"text","text":"10.0.0.1","tooltip":"IPv4"}`)))
	testza.AssertFalse(t, r.reads("IPv4"))
	testza.AssertNoError(t, r.w.TestFocus("panel:0:f-IP:more"))
	r.w.InvalidateLayout()
	r.frames(3)
	testza.AssertTrue(t, r.reads("IPv4"))
}

// hostile is a model that means harm.
func hostile() string {
	long := strings.Repeat("x", 200_000)
	points := strings.TrimSuffix(strings.Repeat("1e308,-1e308,", 5000), ",")
	chips := strings.TrimSuffix(strings.Repeat(`{"text":"c","tone":"purple"},`, 5000), ",")
	deep := strings.Repeat(`{"t":"section","k":"s","title":"d","blocks":[`, 300) + strings.Repeat(`]}`, 300)
	quotes := strings.Repeat(`{"kind":"quote","blocks":[`, 300) + strings.Repeat(`]}`, 300)
	return page(`{"t":"text","k":"0","text":"` + long + `"},
		{"t":"section","k":"0","title":"` + long + `","description":"\u202e\u0000\u001b[31m","blocks":[]},
		{"t":"stats","k":"1","items":[{"label":"","value":{"t":"number","value":1e308}},{"label":"` + long + `","value":{"t":"sparkline","points":[` + points + `]}}]},
		` + fieldsOf("2", "a", `{"t":"meter","value":1,"max":0,"markers":[{"at":1e308,"label":"m"},{"at":-1e308,"label":"n"}]}`, "a", `{"t":"progress","fraction":-1e308}`,
		"b", `{"t":"chips","items":[`+chips+`],"more":-5}`, "c", `{"t":"duration","seconds":1e308,"precision":-7}`, "d", `{"t":"text","maxLines":-3,"text":"`+long+`"}`, "e", `{"t":"text","maxLines":3,"text":"`+long+`"}`,
		"f", `{"t":"hologram"}`, "g", `{"t":"icon","icon":"<script>"}`, "h", `{"t":"image","src":"/plugins/../../etc/passwd","alt":"a"}`, "i", `{"t":"time"}`, "j", `{"t":"ref"}`) + `,
		{"t":"columns","k":"3","columns":[{"width":100000,"blocks":[]},{"width":-4,"blocks":[{"t":"text","k":"x","text":"y"}]}]},
		{"t":"code","k":"4","maxLines":-1,"text":"` + strings.Repeat(`a: b\n`, 20_000) + `"},
		{"t":"diff","k":"5","left":"` + strings.Repeat(`a\n`, 3000) + `","right":"` + strings.Repeat(`b\n`, 3000) + `"},
		{"t":"markdown","k":"6","doc":{"blocks":[` + quotes + `,{"kind":"table","header":[],"rows":[[[],[],[]]]},{"kind":"table","rows":[]}]}},
		{"t":"tabs","k":"7","tabs":[]},{"t":"grid","k":"8"},{"t":"card","k":"9"},{"t":"emptyState","k":"a"},{"t":"callout","k":"b","tone":"loud"},` + deep)
}

func TestHostile(t *testing.T) {
	for _, width := range []int{40, 280, 1600} {
		r := newRig(t, width, 600, hostile())
		testza.AssertNil(t, r.hears(gui.AccessRoleGroup, "This part could not be shown"))
		testza.AssertTrue(t, r.reads("y"))
		r.p.opt.Memory.SetShowAll("4", true)
		r.p.opt.Memory.SetShowAll("5", true)
		r.w.InvalidateLayout()
		r.frames(2)
		testza.AssertLess(t, len(r.w.Renderers()), 40_000)
	}
}

// Icons are those of the web app, from the file that it generates. With
// UPDATE_ICONS set the list is written again.
func TestIcons(t *testing.T) {
	src, err := os.ReadFile("../../../../frontend/src/lib/plugins/ui/values/icons.ts")
	testza.AssertNoError(t, err)
	var lines strings.Builder
	for _, m := range regexp.MustCompile(`(?m)^  "([a-z0-9-]+)": ("(?:[^"\\]|\\.)*"),?$`).FindAllStringSubmatch(string(src), -1) {
		var body string
		testza.AssertNoError(t, json.Unmarshal([]byte(m[2]), &body))
		lines.WriteString(m[1] + "\t" + body + "\n")
	}
	if os.Getenv("UPDATE_ICONS") != "" {
		testza.AssertNoError(t, os.WriteFile("icons.txt", []byte(lines.String()), 0o600))
		return
	}
	testza.AssertEqual(t, lines.String(), iconList)
	testza.AssertGreater(t, len(icons()), 120)
}

// Text on what this package draws it on, which look's test does not know.
func TestContrast(t *testing.T) {
	for _, c := range []*look.Colors{&look.Dark, &look.Light} {
		at := Place{Colors: c}
		check := func(what string, ink, on gui.Color) {
			if got := look.Contrast(ink, on); got < 4.5 {
				t.Errorf("dark %v: %s has %.2f:1", c.Dark, what, got)
			}
		}
		for i, tone := range c.Tones {
			box := look.Over(at.boxFill(list.Tone(i)), c.Bg)
			for name, ink := range map[string]gui.Color{"text": c.Fg, "muted": c.Muted, "title": tone.Text, "link": c.Link} {
				check(fmt.Sprintf("%s in a callout of tone %d", name, i), ink, box)
			}
		}
		for i, ink := range inks(c) {
			check(fmt.Sprintf("code %d", i), ink, c.Bg)
			check(fmt.Sprintf("code %d removed", i), ink, look.Over(band(c, panelview.Removed), c.Bg))
			check(fmt.Sprintf("code %d added", i), ink, look.Over(band(c, panelview.Added), c.Bg))
		}
	}
}

// A button that is enabled looks like one that always was, its label too.
func TestAButtonThatIsEnabled(t *testing.T) {
	button := func(more string) string {
		return page(`{"t":"actions","k":"0","actions":[{"t":"action","k":"0:a","id":"a","label":"Sync","kind":"patch","mutates":true` + more + `}]}`)
	}
	drawn := func(r *rig) string {
		r.frames(3)
		name := filepath.Join(t.TempDir(), "drawn.png")
		testza.AssertNoError(t, soft.RenderToPNG(r.w, 1, name))
		picture, err := os.ReadFile(name)
		testza.AssertNoError(t, err)
		return string(picture)
	}
	always := drawn(newRig(t, 300, 100, button("")))
	r := newRig(t, 300, 100, button(`,"disabled":true,"disabledReason":"Not now"`))
	testza.AssertFalse(t, always == drawn(r))
	r.set(button(""))
	r.w.InvalidateLayout()
	testza.AssertTrue(t, always == drawn(r))
}
