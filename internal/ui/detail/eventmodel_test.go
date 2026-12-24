package detail_test

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/detail/detailtest"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

const backOff = `{"metadata":{"creationTimestamp":"2026-12-20T09:00:00Z"},"type":"Warning","reason":"BackOff","message":"Back-off\nDeleted pod: web-old",
	"involvedObject":{"apiVersion":"v1","kind":"Pod","namespace":"shop","name":"web","uid":"u1"},"count":3,"firstTimestamp":"2026-12-20T10:00:00Z","lastTimestamp":"2026-12-20T11:00:00Z","source":{"component":"kubelet","host":"node-1"}}`

func seen(record string, state realtime.SourceState) (f detail.Followed) {
	if record != "" {
		f.See(backend.Object{Record: &realtime.Record{UID: "u1", Namespace: "shop", Name: "web", Object: realtime.Plain([]byte(record))}, Status: realtime.Status{State: realtime.StateLive}})
	}
	if state != realtime.StateUnspecified {
		f.See(backend.Object{Status: realtime.Status{State: state}})
	}
	return f
}

func TestEventModel(t *testing.T) {
	ref := realtime.ObjectRef{Context: "a", GVR: "core.v1.events", Namespace: "shop", Name: "web.1"}
	page := func(event string, about detail.Followed) (fields map[string]any, message, note string) {
		m, err := panelview.Decode(detail.EventModel(ref, &realtime.Record{UID: "e", Namespace: "shop", Name: "web.1", Object: realtime.Plain([]byte(event))}, about, detailtest.Served))
		testza.AssertNoError(t, err)
		fields = map[string]any{}
		for _, b := range m.Blocks {
			switch b := b.(*panelview.Block).V.(type) {
			case *model.BlockCallout:
				note = *b.Body
			case *model.BlockSection:
				switch in := b.Blocks[0].(*panelview.Block).V.(type) {
				case *model.BlockCode:
					message = *in.Text
				case *model.BlockFields:
					for _, item := range in.Items {
						fields[item.Label] = item.Value.(*panelview.Value).V
					}
				}
			}
		}
		return fields, message, note
	}
	words := func(v any) string { return *v.(*model.ValueText).Text }
	at := func(v any) string { return v.(*model.ValueTime).At.Format(time.RFC3339) }
	gvr := func(v any) string { return *v.(*model.ValueRef).Ref.Gvr + " " + v.(*model.ValueRef).Ref.Name }

	fields, message, note := page(backOff, seen(`{"metadata":{"ownerReferences":[{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"web-5d","controller":true}]}}`, 0))
	testza.AssertEqual(t, "Back-off\nDeleted pod: web-old", message)
	testza.AssertEqual(t, "", note)
	testza.AssertEqual(t, "Warning", *fields["Type"].(*model.ValueBadge).Text)
	testza.AssertEqual(t, "BackOff", words(fields["Reason"]))
	testza.AssertEqual(t, "core.v1.pods web", gvr(fields["Object"]))
	testza.AssertEqual(t, "apps.v1.replicasets web-5d", gvr(fields["Controlled By"]))
	testza.AssertEqual(t, "core.v1.pods web-old", gvr(fields["In the message"]))
	testza.AssertEqual(t, "core.v1.namespaces shop", gvr(fields["Namespace"]))
	testza.AssertEqual(t, "3", words(fields["Count"]))
	testza.AssertEqual(t, "2026-12-20T11:00:00Z", at(fields["Last seen"]))
	testza.AssertEqual(t, "2026-12-20T10:00:00Z", at(fields["First seen"]))
	testza.AssertEqual(t, "kubelet", words(fields["Source"]))
	testza.AssertEqual(t, "node-1", words(fields["Host"]))

	fields, _, note = page(backOff, detail.Followed{})
	testza.AssertNil(t, fields["Controlled By"], "not known yet")
	testza.AssertEqual(t, "", note)
	_, _, note = page(backOff, seen("", realtime.StateLive))
	testza.AssertEqual(t, "Pod/web is not in the cluster any more.", note)
	other := seen(`{}`, 0)
	other.Record.UID = "u2"
	fields, _, note = page(backOff, other)
	testza.AssertContains(t, note, "another Pod/web")
	testza.AssertNil(t, fields["Controlled By"])

	// As the scheduler writes them, through events.k8s.io.
	fields, _, _ = page(`{"metadata":{"creationTimestamp":"2026-12-20T09:00:00Z"},"type":"Normal","eventTime":"2026-12-20T09:00:01.5Z","series":{"count":4,"lastObservedTime":"2026-12-20T09:30:00.25Z"},"reportingComponent":"default-scheduler","involvedObject":{"kind":"Pod","apiVersion":"v1","name":"web"}}`, detail.Followed{})
	testza.AssertEqual(t, "4", words(fields["Count"]))
	testza.AssertEqual(t, "2026-12-20T09:30:00Z", at(fields["Last seen"]))
	testza.AssertEqual(t, "2026-12-20T09:00:01Z", at(fields["First seen"]))
	testza.AssertEqual(t, "default-scheduler", words(fields["Source"]))
}
