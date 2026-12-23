package logs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/logs/logstest"
)

func several(t *testing.T) (*logs.Streamer, *podlogs.Logs) {
	all := podlogs.New()
	srv := httptest.NewServer(all.Handler(http.NotFoundHandler()))
	t.Cleanup(srv.Close)
	t.Cleanup(srv.CloseClientConnections)
	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL, QPS: -1})
	testza.AssertNoError(t, err)
	return logs.NewStreamer(logstest.Provider{Conn: &cluster.Connection{Clientset: clientset}}, t.Context()), all
}

func TestWriteAllByTime(t *testing.T) {
	s, all := several(t)
	at := time.Date(2026, 12, 23, 8, 0, 0, 5, time.UTC)
	var of []logs.Whole
	var want []string
	for i := range 5 {
		name := fmt.Sprint("web-", i)
		c := all.Container("ns", name, "app")
		for n := range 300 {
			c.WriteAt(at.Add(time.Duration(n*5+i)*time.Second), fmt.Sprint("line ", n))
		}
		of = append(of, logs.Whole{Pod: logs.Pod{Namespace: "ns", Name: name}, Container: "app", Prefix: "[" + name + "] "})
	}
	for n := range 300 {
		for i := range 5 {
			want = append(want, fmt.Sprintf("[web-%d] line %d", i, n))
		}
	}
	all.Container("ns", "web-9", "app").Refuse(http.StatusBadRequest, metav1.StatusReasonBadRequest, "waiting to start")
	of = append(of, logs.Whole{Pod: logs.Pod{Namespace: "ns", Name: "web-9"}, Container: "app"})

	var out bytes.Buffer
	told := 0
	written, err := s.WriteAll(t.Context(), &out, of, false, func(logs.Written) { told++ })
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, strings.Join(want, "\n")+"\n", out.String())
	testza.AssertEqual(t, logs.Written{Lines: 1500, Bytes: int64(out.Len()), Without: 1}, written)
	testza.AssertTrue(t, told > 0)

	out.Reset()
	_, err = s.WriteAll(t.Context(), &out, of[:1], true, nil)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, strings.HasPrefix(out.String(), "2026-12-23T08:00:00.000000005Z [web-0] line 0\n"), out.String()[:60])

	_, err = s.WriteAll(t.Context(), &out, of[5:], true, nil)
	testza.AssertTrue(t, apierrors.IsBadRequest(err), "there is nothing at all")
}

func TestWriteAllMoreThanAtOnce(t *testing.T) {
	s, all := several(t)
	var of []logs.Whole
	for i := range 130 {
		name := fmt.Sprintf("web-%03d", i)
		all.Container("ns", name, "app").Write("one of " + name)
		of = append(of, logs.Whole{Pod: logs.Pod{Namespace: "ns", Name: name}, Container: "app"})
	}
	var out bytes.Buffer
	written, err := s.WriteAll(t.Context(), &out, of, false, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, int64(130), written.Lines)
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, errors.New("the disk is full") }

func TestWriteAllEnds(t *testing.T) {
	s, all := several(t)
	c := all.Container("ns", "web", "app")
	c.Write(strings.Repeat("x", 100<<10))
	of := []logs.Whole{{Pod: logs.Pod{Namespace: "ns", Name: "web"}, Container: "app"}}
	_, err := s.WriteAll(t.Context(), full{}, of, false, nil)
	testza.AssertEqual(t, "the disk is full", fmt.Sprint(err))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = s.WriteAll(ctx, &bytes.Buffer{}, of, false, nil)
	testza.AssertTrue(t, errors.Is(err, context.Canceled), err)
}
