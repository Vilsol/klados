package engine_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

func leaks(b []byte) bool { return strings.Contains(string(b), realtimetest.SecretValue) }

// What leaves the server for a Secret, under every spelling of its GVR: the
// object a WatchObject sends, FetchObjects pages, a plugin object stream, and
// the Records an export writes (writeExport reads View.Keys and View.Get).
func TestSecretValuesNeverLeaveTheServer(t *testing.T) {
	s := newStackOver(t, realtimetest.NewSecretAPI(t).Connector())
	c := s.dial(true, 1<<20)
	c.mu.Lock()
	c.watchErrs = map[uint32]*kladosv1.SubError{}
	c.mu.Unlock()

	c.open(1, &kladosv1.ViewQuery{Context: ctxName, Gvr: "core.v1.secrets", Namespaces: []string{"prod"}, ColumnIds: []string{"Name"}}, 10)
	c.wait(1, "secret row", func(v *view) bool { return len(v.ids) == 1 })
	c.mu.Lock()
	rowID := c.views[1].ids[0]
	c.mu.Unlock()
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_FetchObjects{FetchObjects: &kladosv1.FetchObjects{RequestId: 1, ViewId: 1, RowIds: []uint32{rowID}}}})
	realtimetest.Eventually(t, "fetched object", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.fetched) == 1 && len(c.fetched[0].GetObjectJson()) > 0
	})
	c.mu.Lock()
	testza.AssertFalse(t, leaks(c.fetched[0].GetObjectJson()), "FetchObjects sent the Secret's values")
	c.mu.Unlock()

	for i, gvr := range realtimetest.SecretSpellings {
		watchID, streamID := uint32(100+i), uint32(200+i)
		c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
			WatchId: watchID, Context: ctxName, Gvr: gvr, Namespace: "prod", Name: "db", IncludeObject: true,
		}}})
		c.watchObjects(streamID, gvr, "prod")
		realtimetest.Eventually(t, "object watch "+gvr, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			if e := c.watchErrs[watchID]; e != nil {
				testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, e.GetCode(), gvr)
				return true
			}
			o := c.objects[watchID]
			return o != nil && len(o.GetObjectJson()) > 0
		})
		c.waitStream(streamID, "object stream "+gvr, func(st *objectStream) bool { return st.err != nil || len(st.objects) > 0 })
		c.mu.Lock()
		if o := c.objects[watchID]; o != nil {
			testza.AssertFalse(t, leaks(o.GetObjectJson()), "WatchObject %q sent the Secret's values", gvr)
		}
		st := c.streams[streamID]
		if st.err != nil {
			testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, st.err.GetCode(), gvr)
		}
		for _, ev := range st.objects {
			testza.AssertFalse(t, leaks(ev.GetObjectJson()), "object stream %q sent the Secret's values", gvr)
		}
		c.mu.Unlock()

		v, release, err := s.eng.Views.Acquire(context.Background(), realtime.Query{Scope: realtime.Scope{Context: ctxName, GVR: gvr, Namespaces: []string{"prod"}}})
		if err != nil {
			testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(err), gvr)
			continue
		}
		deadline := time.Now().Add(30 * time.Second)
		var keys []realtime.ObjectKey
		for len(keys) == 0 && time.Now().Before(deadline) {
			keys, _, _ = v.Keys(0, 0)
			time.Sleep(10 * time.Millisecond)
		}
		testza.AssertNotEqual(t, 0, len(keys), "export %q accepted but the Secret never arrived", gvr)
		for _, k := range keys {
			if rec := v.Get(k.UID); rec != nil {
				testza.AssertFalse(t, leaks(rec.Object.JSON()), "export %q holds the Secret's values", gvr)
			}
		}
		release()
	}
}
