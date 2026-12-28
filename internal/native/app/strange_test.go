package app

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// odd are values that no field expects.
var odd = []any{
	nil, "", "x", " ", "9999-99-99T99:99:99Z", "0000-00-00T00:00:00Z", "-1Ki", "1e999", "100%", "\x00\x1b[31m\u202e\u200d\U0010ffff", strings.Repeat("long ", 2000), "a\nb\tc",
	0, -1, 1.5, math.MaxInt64, math.MinInt64, 1e300, true, false,
	[]any{}, []any{nil}, []any{1, "a", []any{}, map[string]any{}}, map[string]any{}, map[string]any{"": nil}, map[string]any{"name": 1, "type": []any{}, "status": map[string]any{}},
}

// strange is v with some of what is in it replaced. What finds an object stays.
func strange(r *rand.Rand, v any, path string, changed *atomic.Int64) any {
	switch path {
	case ".metadata.name", ".metadata.namespace", ".metadata.uid", ".metadata.resourceVersion", ".metadata", ".apiVersion", ".kind", "":
	default:
		if r.IntN(12) == 0 {
			changed.Add(1)
			return odd[r.IntN(len(odd))]
		}
	}
	switch v := v.(type) {
	case map[string]any:
		for k, in := range v {
			v[k] = strange(r, in, path+"."+k, changed)
		}
	case []any:
		for i, in := range v {
			v[i] = strange(r, in, path+"[]", changed)
		}
	}
	return v
}

// strangeAPI answers with such objects, each the same whenever it is read.
func strangeAPI(seed uint64, changed *atomic.Int64) func(http.Handler) http.Handler {
	object := func(o map[string]any) {
		meta, _ := o["metadata"].(map[string]any)
		uid, _ := meta["uid"].(string)
		if uid == "" {
			return
		}
		h := seed
		for _, c := range uid {
			h = h*31 + uint64(c)
		}
		strange(rand.New(rand.NewPCG(h, seed)), o, "", changed)
	}
	answer := func(raw []byte) []byte {
		var o map[string]any
		if json.Unmarshal(raw, &o) != nil {
			return raw
		}
		if in, ok := o["object"].(map[string]any); ok { // of a watch
			object(in)
		} else if items, ok := o["items"].([]any); ok {
			for _, i := range items {
				if i, ok := i.(map[string]any); ok {
					object(i)
				}
			}
		} else {
			object(o)
		}
		out, err := json.Marshal(o)
		if err != nil {
			return raw
		}
		return out
	}
	return func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method != http.MethodGet || !strings.Contains(r.URL.Path, "/v1/") || strings.HasSuffix(r.URL.Path, "/log") || r.Header.Get("Upgrade") != "":
				api.ServeHTTP(w, r)
			case r.URL.Query().Get("watch") != "":
				api.ServeHTTP(&linewise{ResponseWriter: w, each: answer}, r)
			default:
				got := httptest.NewRecorder()
				r.Header.Del("Accept-Encoding")
				api.ServeHTTP(got, r)
				for k, v := range got.Header() {
					w.Header()[k] = v
				}
				body := answer(got.Body.Bytes())
				w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				w.WriteHeader(got.Code)
				_, _ = w.Write(body)
			}
		})
	}
}

type linewise struct {
	http.ResponseWriter
	each func([]byte) []byte
	rest []byte
}

func (l *linewise) Flush() { l.ResponseWriter.(http.Flusher).Flush() }

func (l *linewise) Write(p []byte) (int, error) {
	l.rest = append(l.rest, p...)
	for {
		line, rest, ok := bytes.Cut(l.rest, []byte("\n"))
		if !ok {
			return len(p), nil
		}
		if _, err := l.ResponseWriter.Write(append(l.each(line), '\n')); err != nil {
			return 0, err
		}
		l.rest = bytes.Clone(rest)
	}
}

// Whatever a cluster has in the fields that the client reads, it shows it, and nothing
// panics: under go test no net catches that. NATIVE_STRANGE=n does it with n sets of
// objects.
func TestStrangeObjects(t *testing.T) {
	kinds := []string{synthetic.GVRPods, synthetic.GVRDeployments, synthetic.GVRNodes, synthetic.GVRNamespaces, synthetic.GVRConfigMaps, synthetic.GVRSecrets, synthetic.GVREvents}
	seeds := uint64(1)
	if n, err := strconv.ParseUint(os.Getenv("NATIVE_STRANGE"), 10, 64); err == nil {
		seeds = n
	}
	for seed := range seeds {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			var changed atomic.Int64
			count := map[string]int{}
			for _, k := range kinds {
				count[k] = 3
			}
			m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: count, Namespaces: 2}})
			m.Clusters["prod"].Wrap(strangeAPI(seed, &changed))
			u := start(t, m)
			u.click("item", "prod")
			for _, kind := range kinds {
				u.client.sh.OpenKind(kind)
				l := func() *shell.List { return u.client.sh.List() }
				u.until(kind, func() bool { return l() != nil && l().GVR == kind && l().Table != nil && l().Table.Total() > 0 })
				var keys []realtime.ObjectKey
				u.settle()
				l().Table.Rows(func(_ int, _ float32, row *list.Row) { keys = append(keys, row.Key) })
				for _, key := range keys {
					u.client.sh.OpenObject(shell.ObjectID{GVR: kind, Namespace: key.Namespace, Name: key.Name})
					u.until("the tabs of "+kind+" "+key.Name, func() bool { return u.client.page != nil && len(u.client.page.tabs) > 0 })
					for _, tab := range u.client.page.tabs {
						u.client.choose(u.w, tab.ID)
						for range 3 {
							u.settle()
							time.Sleep(5 * time.Millisecond)
						}
					}
					u.client.sh.CloseObject()
				}
			}
			testza.AssertTrue(t, changed.Load() > 100, "%d values were changed", changed.Load())
		})
	}
}

// Keys, letters and the mouse in no order do no harm to the client: the same ones each
// time. NATIVE_MONKEY=5m has others, for as long, and NATIVE_MONKEY_SEED those of a run
// before.
func TestRandomInput(t *testing.T) {
	seed, inputs := uint64(1), 500
	lasts, err := time.ParseDuration(os.Getenv("NATIVE_MONKEY"))
	if err == nil {
		seed, inputs = uint64(time.Now().UnixNano()), 0
	}
	if n, err := strconv.ParseUint(os.Getenv("NATIVE_MONKEY_SEED"), 10, 64); err == nil {
		seed = n
	}
	t.Log("NATIVE_MONKEY_SEED=" + strconv.FormatUint(seed, 10))
	goesOn := func() func(done int) bool {
		until := time.Now().Add(lasts)
		return func(done int) bool { return done < inputs || time.Now().Before(until) }
	}
	t.Run("a cluster", func(t *testing.T) {
		u, _, _ := operator(t)
		u.plays(seed, goesOn())
	})
	t.Run("strange objects", func(t *testing.T) {
		var changed atomic.Int64
		m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(20)})
		m.AllowWrites = true
		m.Clusters["prod"].Wrap(strangeAPI(seed, &changed))
		u := start(t, m)
		u.click("item", "prod")
		u.sees("grid", "Pods")
		u.plays(seed, goesOn())
	})
}

// plays does anything, for as long as goesOn says.
func (u *user) plays(seed uint64, goesOn func(done int) bool) {
	u.Helper()
	r := rand.New(rand.NewPCG(seed, 1))
	opened := u.desk.opened
	go func() { // the pages that it opens
		for range opened {
		}
	}()
	words := bufio.NewScanner(strings.NewReader("{: \n- \nspec:\n\"\n'\n|\n&a *a\n<<: *a\n---\n[}\n#\n\u202e\n👩‍👩‍👧\nkind: Pod\n  \n/\n.*(\n\t\n"))
	var types []string
	for words.Scan() {
		types = append(types, words.Text())
	}
	seen, events := map[string]int{}, 0
	mods := []gui.Modifier{0, 0, 0, gui.ModCtrl, gui.ModShift, gui.ModAlt, gui.ModCtrl | gui.ModShift}
	for goesOn(events) {
		x, y := r.Float32()*1280, r.Float32()*800
		dialog := u.client.modal() && r.IntN(5) == 0 // whose question it does not see
		switch what := r.IntN(16); {
		case dialog:
			u.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: []gui.KeyCode{gui.KeyEscape, gui.KeyEnter, gui.KeyTab}[r.IntN(3)]})
		case what >= 10: // something that is there
			u.settle()
			// Behind a dialog most things are hidden: without these it finds its way out.
			if all := slices.DeleteFunc(u.look(), func(h thing) bool { return h.hidden }); len(all) > 0 {
				h := all[r.IntN(len(all))]
				u.mouse(gui.EventMouseMove, gui.MouseInvalid, h.x, h.y)
				u.mouse(gui.EventMouseDown, gui.MouseLeft, h.x, h.y)
				u.mouse(gui.EventMouseUp, gui.MouseLeft, h.x, h.y)
			}
		case what < 4:
			e := &gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyCode(r.IntN(350)), Modifiers: mods[r.IntN(len(mods))]}
			u.w.EventFn(e)
			e.Type, e.IsHandled = gui.EventKeyUp, false
			u.w.EventFn(e)
		case what < 6:
			for _, c := range types[r.IntN(len(types))] {
				u.w.EventFn(&gui.Event{Type: gui.EventChar, CharCode: uint32(c)})
			}
		case what < 8:
			button := []gui.MouseButton{gui.MouseLeft, gui.MouseLeft, gui.MouseRight, gui.MouseBack}[r.IntN(4)]
			u.mouse(gui.EventMouseMove, gui.MouseInvalid, x, y)
			u.mouse(gui.EventMouseDown, button, x, y)
			if r.IntN(4) == 0 {
				x, y = r.Float32()*1400-50, r.Float32()*900-50
				u.mouse(gui.EventMouseMove, button, x, y)
			}
			u.mouse(gui.EventMouseUp, button, x, y)
		case what == 8:
			u.w.EventFn(&gui.Event{Type: gui.EventMouseScroll, MouseX: x, MouseY: y, ScrollY: r.Float32()*40 - 20, ScrollX: r.Float32()*4 - 2})
		default:
			u.client.resize(400+r.IntN(1200), 320+r.IntN(700))
		}
		events++
		if r.IntN(3) != 0 {
			continue
		}
		u.settle()
		p := u.client.sh.Place()
		at := cmp.Or(p.GVR, p.Page, fmt.Sprint(p.Plugin))
		if u.client.page != nil {
			at += ", " + u.client.page.on
		}
		if u.client.modal() {
			at += ", a dialog"
		}
		seen[at]++
	}
	u.Logf("%d inputs: %v", events, seen)
	testza.AssertTrue(u, len(seen) > 3, "it got stuck: %v", seen)
}

// The object is read anew under a click that is still on the way to its logs. Random
// input came to this.
func TestLogsOfAContainerWhileItsObjectLoads(t *testing.T) {
	u, _, name := operator(t)
	was := u.client.tab().(*panelTab)
	about, on := was.about, u.client.page
	u.client.sh.CloseObject()
	u.client.sh.OpenObject(about)
	u.client.page = &page{o: u.client.page.o, n: on.n + 100, open: map[string]tab{}}
	panel, container := model.ActionPanelLogs, "app"
	was.do(u.w, &model.Action{Kind: model.ActionKindOpenPanel, Panel: &panel, Container: &container})
	u.client.showPage(u.w)
	u.sees("textarea", "Log of pod "+name)
	got, one := u.client.logs.view.Model.Container()
	testza.AssertTrue(t, one)
	testza.AssertEqual(t, container, got)
}

// So did a pod whose containers have one name, or none, as a broken aggregated API may
// serve it.
func TestContainersOfOneName(t *testing.T) {
	u, prod := writer(t, few())
	prod.SetPod(t, 0, func(p *corev1.Pod) {
		p.Spec.Containers = append(p.Spec.Containers, p.Spec.Containers[0], corev1.Container{}, corev1.Container{})
		twice := corev1.ContainerStatus{Name: p.Spec.Containers[0].Name}
		p.Status.ContainerStatuses = append(p.Status.ContainerStatuses, twice, twice, corev1.ContainerStatus{}, corev1.ContainerStatus{})
	})
	_, name := prod.Pod(0)
	u.until("the containers in the list", func() (there bool) {
		u.client.sh.List().Table.Rows(func(_ int, _ float32, row *list.Row) {
			for _, c := range row.Cells {
				there = there || row.Key.Name == name && len(c.Containers) >= 5
			}
		})
		return there
	})
	u.clickWith(gui.MouseRight, "item", name)
	u.point("menuitem", "Logs of a container")
	u.sees("menuitem", "app")
	u.press("Escape", "Escape")
	u.click("item", name)
	u.client.choose(u.w, detail.Logs)
	u.click("button", "Container: app")
	u.sees("menuitem", "sidecar")
	u.press("Escape")
	u.client.choose(u.w, detail.Terminal)
	u.sees("button", "Open a shell in app")
}
