package panel

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// echoForm offers what the window typed as an option.
const echoForm = `  - form:
      id: f
      inputs:
        - {id: q, type: text, label: Q}
        - {id: echo, type: select, label: Echo, options: "[{'value': 'typed ' + (input.q == '' ? 'nothing' : input.q), 'label': 'Echo'}]"}
      submit: {label: Send, command: stats, mutates: false}
`

// input makes values those of the window's form. It has its answer at once only after
// an Interval without an evaluation, so not right after the window was opened.
func (win *window) input(rev uint32, values map[string]any) {
	win.SetInput(realtime.PanelInput{Form: "f", Rev: rev, Values: values})
}

func typed(q string) map[string]any { return map[string]any{"q": q} }

// echo is what the window's form says was typed, and which input it answers.
func (win *window) echo() string {
	win.t.Helper()
	synctest.Wait()
	st := win.Current()
	_, rest, _ := strings.Cut(string(st.Model), `"value":"typed `)
	q, _, _ := strings.Cut(rest, `"`)
	return fmt.Sprintf("%s %d: %s", statusNames[st.Status], inputRev(st), q)
}

// inputRev is the input that the form of the state's model answers, 0 for none.
func inputRev(st realtime.PanelState) (rev int) {
	_, rest, _ := strings.Cut(string(st.Model), `"inputRev":`)
	_, _ = fmt.Sscanf(rest, "%d", &rev)
	return rev
}

// What a window types is its own; what the panel reads stays shared, followed
// and decoded once.
func TestInputIsTheWindowsOwn(t *testing.T) {
	scene(t, map[string]string{"t": strings.Replace(lookupTab, "blocks:\n", "views:\n  own: {gvr: apps.v1.deployments}\nblocks:\n  - text: \"${views.own.count} ${status.phase}\"\n", 1) + echoForm}, func(t *testing.T, w *world) {
		object := func(p string) map[string]any {
			return map[string]any{"status": map[string]any{"phase": p}, "spec": map[string]any{"secret": "a"}}
		}
		w.views.View("apps.v1.deployments")
		w.set(secretRef("a"), nil, realtime.StateLive, "")
		w.put(pod("web"), "u1", object("Pending"))
		a, b := w.open(tab("t", "web")), w.open(tab("t", "web"))
		testza.AssertEqual(t, "live 0: nothing", a.echo())
		time.Sleep(time.Second)
		before := b.Current()
		testza.AssertEqual(t, before, a.Current())
		watched, held, decoded := w.watched, w.held(), w.decodes()
		a.take()
		b.take()

		// An evaluation for each keystroke, of the template alone: after a quiet
		// time at once.
		testza.AssertEqual(t, 1, w.evaluations(func() { a.input(1, typed("x")) }))
		testza.AssertEqual(t, "live 1: x", a.echo())
		testza.AssertEqual(t, before, b.Current())
		time.Sleep(Interval)
		testza.AssertEqual(t, 1, w.evaluations(func() { a.input(2, typed("xy")) }))
		testza.AssertEqual(t, "live 2: xy", a.echo())

		// An input that changes nothing is answered too.
		time.Sleep(Interval)
		was := a.Current()
		a.input(3, typed("xy"))
		testza.AssertEqual(t, "live 3: xy", a.echo())
		testza.AssertEqual(t, strings.Replace(string(was.Model), `"inputRev":2`, `"inputRev":3`, 1), string(a.Current().Model))
		testza.AssertNotEqual(t, was.Revision, a.Current().Revision)

		// Of a burst the last is.
		testza.AssertEqual(t, 1, w.evaluations(func() {
			for rev := uint32(4); rev < 40; rev++ {
				a.input(rev, typed(fmt.Sprint(rev)))
				time.Sleep(time.Millisecond)
			}
			time.Sleep(Interval)
		}))
		testza.AssertEqual(t, "live 39: 39", a.echo())
		for _, st := range a.take() {
			testza.AssertEqual(t, realtime.PanelLive, st.Status, "nothing is loaded again")
		}
		testza.AssertEqual(t, 0, len(b.take()))
		testza.AssertEqual(t, watched, w.watched, "nothing is opened again")
		testza.AssertEqual(t, decoded, w.decodes())
		testza.AssertEqual(t, strings.Replace(held, "1 evaluations", "2 evaluations", 1), w.held())

		// A change of the object is for both.
		testza.AssertEqual(t, 2, w.evaluations(func() {
			w.put(pod("web"), "u1", object("Running"))
			time.Sleep(Interval)
		}))
		testza.AssertContains(t, texts(t, a.Current().Model), "Running")
		testza.AssertContains(t, texts(t, b.Current().Model), "Running")
		testza.AssertEqual(t, "live 39: 39", a.echo())

		// An action has the values its window drew.
		shown, ok := w.m.Shown(a.Current().Revision)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, map[string]ui.FormValues{"f": {Rev: 39, Values: typed("39")}}, shown.Then.Forms)
		a.input(40, typed("newest"))
		now, ok := shown.Live.Now()
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, typed("newest"), now.Forms["f"].Values)
		other, _ := w.m.Shown(b.Current().Revision)
		now, ok = other.Live.Now()
		testza.AssertTrue(t, ok)
		testza.AssertNil(t, now.Forms)

		// Another window of the same request sees nothing of it, and what the
		// window contributes elsewhere takes its input along.
		w.open(tab("t", "web")).expect(describe(t, b.Current()))
		a.Update(realtime.PanelHost{Locale: "de"})
		testza.AssertEqual(t, "live 40: newest", a.echo())
		a.Close()
		synctest.Wait()
		_, ok = shown.Live.Now()
		testza.AssertFalse(t, ok)
		testza.AssertEqual(t, held, w.held())
	})
}

// The window that types closes, or the others do.
// The first change of a form gives the window an evaluation of its own. A click on
// what it showed until then is about the same panel, unless that is closed.
func TestNowOutlivesTheFirstInput(t *testing.T) {
	scene(t, map[string]string{"t": "blocks:\n  - text: \"${status.phase}\"\n" + echoForm}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("1"))
		win := w.open(tab("t", "web"))
		synctest.Wait()
		shown, _ := w.m.Shown(win.Current().Revision)
		win.input(1, typed("x"))
		now, ok := shown.Live.Now()
		testza.AssertTrue(t, ok)
		testza.AssertNotNil(t, now.Object)
		win.Close()
		synctest.Wait()
		_, ok = shown.Live.Now()
		testza.AssertFalse(t, ok)
	})
}

func TestInputWindowsCloseInAnyOrder(t *testing.T) {
	scene(t, map[string]string{"t": "blocks:\n" + echoForm}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		a, b := w.open(tab("t", "web")), w.open(tab("t", "web"))
		// The object may come while the panel waits before its next evaluation.
		time.Sleep(time.Second)
		a.input(1, typed("a"))
		testza.AssertEqual(t, "live 1: a", a.echo())
		last := a.Current()
		a.Close()
		testza.AssertEqual(t, "live 0: nothing", b.echo())
		testza.AssertEqual(t, uint64(1), w.m.Stats().Panels)
		testza.AssertTrue(t, w.knows(last), "for a while an action may name it")

		// Typed before anything was evaluated, and hidden.
		c := w.open(tab("t", "web"))
		c.input(1, typed("c"))
		c.input(2, typed("cc"))
		b.Close()
		time.Sleep(Interval)
		testza.AssertEqual(t, "live 2: cc", c.echo())
		c.Update(realtime.PanelHost{Locale: "en", Hidden: true})
		testza.AssertEqual(t, 0, w.evaluations(func() { c.input(3, typed("ccc")); time.Sleep(time.Second) }))
		c.Update(realtime.PanelHost{Locale: "en"})
		testza.AssertEqual(t, "live 3: ccc", c.echo())
		c.Close()
		c.input(4, nil)
		testza.AssertEqual(t, "", w.held())
		time.Sleep(remembered)
		synctest.Wait()
		testza.AssertEqual(t, 0, len(w.m.shown.states))
	})
}

// While there is nothing to evaluate over an input has no answer, and nothing of
// it is lost.
func TestInputWaitsForAModel(t *testing.T) {
	scene(t, map[string]string{"t": "blocks:\n" + refTab + echoForm}, func(t *testing.T, w *world) {
		win := w.open(tab("t", "web"))
		win.input(1, typed("a"))
		testza.AssertEqual(t, "loading 0: ", win.echo())
		w.set(pod("web"), nil, realtime.StateLive, "")
		win.input(2, typed("b"))
		time.Sleep(Interval)
		testza.AssertEqual(t, "error 0: ", win.echo())
		w.put(pod("web"), "u1", phase("Running"))
		time.Sleep(Interval)
		testza.AssertEqual(t, "live 2: b", win.echo())

		// One that comes too late is not claimed to be answered until it is.
		var late atomic.Bool
		w.locked(func() { w.kinds = holdUp(&late) })
		w.factsSubs.tell()
		time.Sleep(time.Second)
		late.Store(true)
		win.input(3, typed("c"))
		time.Sleep(3 * Deadline)
		testza.AssertEqual(t, "stale 2: b", win.echo())
		late.Store(false)
		time.Sleep(lateRetry)
		testza.AssertEqual(t, "live 3: c", win.echo())

		w.m.switchOff(tab("t", "web"), "ui/t.yaml")
		win.input(4, typed("d"))
		time.Sleep(Interval)
		testza.AssertEqual(t, "error 0: ", win.echo())
	})
}

// What a window types hurries a template that was late no more than any other
// change, and its last model stays meanwhile.
func TestInputWaitsForALateTemplate(t *testing.T) {
	scene(t, map[string]string{"t": "tick: 5s\nblocks:\n" + refTab + echoForm}, func(t *testing.T, w *world) {
		var late atomic.Bool
		w.locked(func() { w.kinds = holdUp(&late) })
		w.put(pod("web"), "u1", phase("Running"))
		win := w.open(tab("t", "web"))
		w.open(tab("t", "web"))
		testza.AssertEqual(t, "live 0: nothing", win.echo())
		late.Store(true)
		time.Sleep(5*time.Second + 3*Deadline) // its tick
		testza.AssertEqual(t, "stale 0: nothing", win.echo())
		testza.AssertEqual(t, 0, w.evaluations(func() { win.input(1, typed("x")) }))
		testza.AssertEqual(t, "stale 0: nothing", win.echo())
		// Both windows' evaluations, less and less often; the time that passes
		// meanwhile is a change like others.
		testza.AssertEqual(t, 15, w.evaluations(func() { time.Sleep(33 * time.Second) }))
		late.Store(false)
		time.Sleep(33 * time.Second)
		testza.AssertEqual(t, "live 1: x", win.echo())
	})
}

// closing closes a window in the middle of what its evaluation reads.
type closing struct {
	fakeObjects
	do func()
}

func (c *closing) Watch(ctx context.Context, ref realtime.ObjectRef, need realtime.Fidelity, cells []string) (realtime.ObjectWatch, func(), error) {
	if do := c.do; do != nil && ref == secretRef("b") {
		c.do = nil
		do()
	}
	return c.fakeObjects.Watch(ctx, ref, need, cells)
}

// The window whose evaluation reads the inputs closes meanwhile: the others do
// not get what it had by then.
func TestWindowClosesWhileItReadsForOthers(t *testing.T) {
	for i := range 8 { // either evaluation may be the first
		scene(t, map[string]string{"t": secretNameTab}, func(t *testing.T, w *world) {
			objects := &closing{fakeObjects: fakeObjects{w}}
			w.m.cfg.Objects, w.m.sources.cfg.Objects = objects, objects
			w.put(secretRef("b"), "s1", nil)
			w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": ""}})
			a, b := w.open(tab("t", "web")), w.open(tab("t", "web"))
			[]*window{a, b}[i%2].input(1, nil)
			time.Sleep(time.Second)
			b.expect("live: u1 true")
			objects.do = a.Close
			w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": "b"}})
			b.expect("live: u1 false")
		})
	}
}

// costlyForm costs more than a panel may once somebody types x.
func costlyForm() string {
	var b strings.Builder
	b.WriteString("blocks:\n  - form:\n      id: f\n      submit: {label: Send, command: stats, mutates: false}\n      inputs:\n        - {id: q, type: text, label: Q}\n")
	for i := range 39 {
		fmt.Fprintf(&b, "        - {id: s%d, type: select, label: S, options: \"input.q == 'x' ? lists.range(10000).filter(i, i < 0 || i < -1).map(i, {'value': string(i), 'label': 'x'}) : []\"}\n", i)
	}
	return b.String()
}

// A form that is too expensive for what one window typed is no reason to take
// the template from the others, nor from that window for good.
func TestExpensiveInputIsTheWindowsOwnTrouble(t *testing.T) {
	scene(t, map[string]string{"t": costlyForm()}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		win, other := w.open(tab("t", "web")), w.open(tab("t", "web"))
		synctest.Wait()
		for rev := range uint32(2 * maxStrikes) {
			time.Sleep(Interval)
			win.input(rev+1, typed("x"))
			synctest.Wait()
			testza.AssertContains(t, win.Current().Message, "too expensive")
			testza.AssertGreater(t, len(win.Current().Model), 0, "the form stays")
		}
		testza.AssertEqual(t, 0, len(w.warnings))
		testza.AssertEqual(t, realtime.PanelLive, other.Current().Status)
		time.Sleep(Interval)
		win.input(50, typed("y"))
		time.Sleep(Interval)
		synctest.Wait()
		testza.AssertEqual(t, realtime.PanelLive, win.Current().Status)
		testza.AssertEqual(t, 50, inputRev(win.Current()))
	})
	// One that is too expensive for everybody goes off for the window too.
	scene(t, map[string]string{"bad": expensive}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"hostile": true}})
		win := w.open(tab("bad", "web"))
		win.input(1, typed("x"))
		w.open(tab("bad", "web"))
		for i := range maxStrikes {
			time.Sleep(Interval)
			w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"hostile": true, "n": i}})
		}
		time.Sleep(Interval)
		synctest.Wait()
		testza.AssertEqual(t, 1, len(w.warnings))
		testza.AssertContains(t, win.Current().Message, "switched off")
	})
}

const secretForm = `  - form:
      id: f
      inputs:
        - {id: pw, type: text, label: Password, sensitive: true, validate: [{rule: "input.pw != 'hunter2'", message: Taken}]}
        - {id: note, type: text, label: Note}
      submit: {label: Send, command: stats, mutates: false}
`

// Of a sensitive input nothing is in a model, nor in what is remembered of one.
func TestSensitiveInputIsNotKept(t *testing.T) {
	scene(t, map[string]string{"t": "blocks:\n" + secretForm}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		win := w.open(tab("t", "web"))
		time.Sleep(Interval)
		win.input(1, map[string]any{"pw": "hunter2", "note": "seen"})
		synctest.Wait()
		st := win.Current()
		testza.AssertContains(t, string(st.Model), "Taken")
		testza.AssertNotContains(t, string(st.Model), "hunter2")
		shown, ok := w.m.Shown(st.Revision)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, map[string]any{"note": "seen"}, shown.Then.Forms["f"].Values)
		win.Close()
		synctest.Wait()
		for _, s := range w.m.shown.states {
			testza.AssertNotContains(t, fmt.Sprintf("%+v", s.panel.Then), "hunter2")
		}
	})
}

// Another object under the name is the same form for the user, with what they
// typed; so is one that changes while they type.
func TestInputOutlivesTheObject(t *testing.T) {
	scene(t, map[string]string{"t": "blocks:\n" + refTab + echoForm}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		win := w.open(tab("t", "web"))
		time.Sleep(Interval)
		win.input(1, typed("mine"))
		testza.AssertEqual(t, "live 1: mine", win.echo())
		w.set(pod("web"), nil, realtime.StateLive, "")
		time.Sleep(Interval)
		testza.AssertEqual(t, "error 1: mine", win.echo())
		w.put(pod("web"), "u2", phase("Pending"))
		time.Sleep(Interval)
		testza.AssertEqual(t, "live 1: mine", win.echo())
		testza.AssertEqual(t, "u2", win.Current().TargetUID)

		// What was typed right before it went is answered with the next one.
		win.input(2, typed("more"))
		testza.AssertEqual(t, "live 2: more", win.echo())
		win.input(3, typed("most"))
		w.set(pod("web"), nil, realtime.StateLive, "")
		time.Sleep(Interval)
		testza.AssertEqual(t, "error 2: more", win.echo())
		w.put(pod("web"), "u3", phase("Running"))
		time.Sleep(Interval)
		testza.AssertEqual(t, "live 3: most", win.echo())
	})
}
