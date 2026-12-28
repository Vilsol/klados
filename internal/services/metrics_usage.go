package services

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/realtime"
)

const (
	// usageEvery is the least time between two questions about the use of the
	// same pods or nodes, and usageRarest the most that a source's own pace makes
	// of it. One that takes long to answer is left alone usageRest times as long.
	usageEvery, usageRarest = 15 * time.Second, time.Minute
	usageRest               = 20
	usageTimeout            = 30 * time.Second
)

// Usage has what all pods and nodes use, as columns for lists to be sorted by.
// Whoever asks about the same ones shares the questions.
func (s *MetricsService) Usage() realtime.Outside { return usageOf{s} }

type usageOf struct{ s *MetricsService }

func (usageOf) Has(gvr, column string) bool {
	return metrics.HasUsage(gvr) && metrics.IsUsage(column)
}

func (u usageOf) Read(ctx context.Context, q realtime.OutsideQuery) (*realtime.Reading, time.Duration, error) {
	s := u.s
	if q.Objects > metrics.MostUsed {
		return nil, usageRarest, fmt.Errorf("there are more than %d,000, which is too many to ask about at once. Select fewer namespaces", metrics.MostUsed/1000)
	}
	// A list may be open before it is known what the cluster has metrics from.
	for began := time.Now(); !s.appService.ClusterManager().MetricsKnown(q.Context) && time.Since(began) < usageEvery; {
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	cap := s.GetCapabilities(q.Context)
	if cap.HasPrometheus {
		key := usageKey{q.Context, q.GVR, strings.Join(q.Namespaces, ","), q.Column}
		r, again, err := s.shareUsage(ctx, key, func(ctx context.Context) (*realtime.Reading, time.Duration, error) {
			return s.usageFromPrometheus(ctx, q)
		})
		if !cap.HasMetricsServer || ctx.Err() != nil || (r != nil && len(r.Columns[q.Column]) > 0) {
			return r, again, err
		}
	}
	if !cap.HasMetricsServer {
		return nil, usageEvery, s.noSource(q.Context)
	}
	return s.serverUsage(ctx, q.Context, q.GVR, q.Namespaces)
}

// usageKey is what a question is about; metrics-server answers for both columns.
type usageKey struct{ context, gvr, namespaces, column string }

// usageRead is a question and its answer, which is good until the next is due.
type usageRead struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiting int
	until   time.Time // zero while it is under way
	reading *realtime.Reading
	err     error
}

func (r *usageRead) good() bool { return r != nil && (r.until.IsZero() || time.Now().Before(r.until)) }

// shareUsage is the answer to key that is still good, or what read gets now. That
// ends with the last who waits for it.
func (s *MetricsService) shareUsage(ctx context.Context, key usageKey, read func(context.Context) (*realtime.Reading, time.Duration, error)) (*realtime.Reading, time.Duration, error) {
	conn, err := s.appService.ClusterManager().GetConnection(key.context)
	if err != nil {
		return nil, usageEvery, err
	}
	s.mu.Lock()
	r := s.used[key]
	if !r.good() {
		readCtx, cancel := context.WithTimeout(cluster.ReadsOnly(cluster.FailFast(conn.Context())), usageTimeout)
		r = &usageRead{done: make(chan struct{}), cancel: cancel}
		if s.used == nil {
			s.used = map[usageKey]*usageRead{}
		}
		s.used[key] = r
		go func(r *usageRead) {
			defer cancel()
			at := time.Now()
			var pace time.Duration
			r.reading, r.err = caught.Do(readCtx, "reading what pods and nodes use", func() (reading *realtime.Reading, err error) {
				reading, pace, err = read(readCtx)
				return reading, err
			})
			pace = max(usageEvery, min(pace, usageRarest), usageRest*time.Since(at))
			s.mu.Lock()
			r.until = at.Add(pace)
			s.mu.Unlock()
			close(r.done)
			time.AfterFunc(pace+usageEvery, func() { s.forgetUsage(key, r) })
		}(r)
	}
	r.waiting++
	s.mu.Unlock()
	select {
	case <-r.done:
		return r.reading, time.Until(r.until), r.err
	case <-ctx.Done():
	}
	s.mu.Lock()
	r.waiting--
	unwanted := r.waiting == 0 && r.until.IsZero()
	if unwanted && s.used[key] == r {
		delete(s.used, key) // in one step with the count, or somebody could still join it
	}
	s.mu.Unlock()
	if unwanted {
		r.cancel()
	}
	return nil, 0, ctx.Err()
}

func (s *MetricsService) forgetUsage(key usageKey, r *usageRead) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used[key] == r {
		delete(s.used, key)
	}
}

// serverUsage is the Reading of metrics-server of the namespaces, or that of all
// if there is one.
func (s *MetricsService) serverUsage(ctx context.Context, clusterCtx, gvr string, namespaces []string) (*realtime.Reading, time.Duration, error) {
	all := usageKey{context: clusterCtx, gvr: gvr}
	key := all
	s.mu.Lock()
	if !s.used[all].good() {
		key.namespaces = strings.Join(namespaces, ",")
	}
	s.mu.Unlock()
	if len(namespaces) == 0 {
		namespaces = []string{""}
	}
	return s.shareUsage(ctx, key, func(ctx context.Context) (*realtime.Reading, time.Duration, error) {
		provider, err := s.getMetricsServerProvider(clusterCtx)
		if err != nil {
			return nil, 0, err
		}
		out := &realtime.Reading{At: time.Now(), Columns: map[string]map[realtime.ObjectName]float64{}}
		var pace time.Duration
		for _, ns := range namespaces {
			found, window, err := provider.Usage(ctx, gvr, ns)
			if err != nil {
				return nil, 0, fmt.Errorf("asking metrics-server: %w", err)
			}
			pace = max(pace, window)
			for column, values := range found {
				if out.Columns[column] == nil {
					out.Columns[column] = values
				} else {
					maps.Copy(out.Columns[column], values)
				}
			}
		}
		return out, pace, nil
	})
}

func (s *MetricsService) usageFromPrometheus(ctx context.Context, q realtime.OutsideQuery) (*realtime.Reading, time.Duration, error) {
	provider, err := s.getPrometheusProvider(q.Context)
	if err != nil {
		return nil, 0, err
	}
	at := time.Now()
	series, err := provider.UsageNow(ctx, q.GVR, q.Column, q.Namespaces)
	if err != nil {
		if errors.Is(err, metrics.ErrTooLarge) {
			err = metrics.ErrTooManyResources
		}
		return nil, 0, fmt.Errorf("asking Prometheus: %w", err)
	}
	nameOf := func(labels map[string]string) realtime.ObjectName {
		return realtime.ObjectName{Namespace: labels["namespace"], Name: labels["pod"]}
	}
	if q.GVR == "core.v1.nodes" {
		conn, err := s.appService.ClusterManager().GetConnection(q.Context)
		if err != nil {
			return nil, 0, err
		}
		hosts, err := s.nodesByHost(ctx, q.Context, conn, []metrics.MetricResult{{Series: series}}, metrics.MostUsed)
		if err != nil {
			return nil, 0, err
		}
		nameOf = func(labels map[string]string) realtime.ObjectName {
			return realtime.ObjectName{Name: metrics.NodeOf(labels, hosts)}
		}
	}
	values := make(map[realtime.ObjectName]float64, len(series))
	for _, ts := range series {
		name := nameOf(ts.Labels)
		if _, twice := values[name]; name.Name != "" && !twice {
			values[name] = metrics.Rounded(q.Column, ts.Points[0].Value)
		}
	}
	return &realtime.Reading{At: at, Columns: map[string]map[realtime.ObjectName]float64{q.Column: values}}, 0, nil
}
