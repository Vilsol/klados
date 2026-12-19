package services

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sasha-s/go-deadlock"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/kubectl/pkg/drain"
)

type DrainSession struct {
	contextName string
	nodeName    string
	cancel      context.CancelFunc
}

type DrainService struct {
	appService *AppService
	sessions   map[string]*DrainSession
	mu         deadlock.Mutex
	ctx        context.Context
	onChange   []func(contextName, nodeName string)
}

// OnChange registers fn to run after a node's drain state (IsActive) changes.
// It runs on the goroutine that changed it, outside the service's lock.
func (s *DrainService) OnChange(fn func(contextName, nodeName string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onChange = append(s.onChange, fn)
}

func (s *DrainService) changed(contextName, nodeName string) {
	s.mu.Lock()
	hooks := slices.Clone(s.onChange)
	s.mu.Unlock()
	for _, fn := range hooks {
		fn(contextName, nodeName)
	}
}

func NewDrainService(appSvc *AppService) *DrainService {
	return &DrainService{
		appService: appSvc,
		sessions:   make(map[string]*DrainSession),
	}
}

func (s *DrainService) Startup(ctx context.Context) error {
	s.ctx = ctx
	return nil
}

func (s *DrainService) Shutdown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sess := range s.sessions {
		sess.cancel()
	}
	return nil
}

func sessionKey(contextName, nodeName string) string {
	return contextName + ":" + nodeName
}

// emit publishes drain:{ctx}{suffix} under the context's id.
func (s *DrainService) emit(contextName, suffix string, data any) {
	s.appService.emitContext(contextName, "drain:", suffix, data)
}

func (s *DrainService) updated(contextName string) {
	s.emit(contextName, ":updated", nil)
}

func (s *DrainService) StartDrain(contextName, nodeName string) error {
	s.mu.Lock()
	key := sessionKey(contextName, nodeName)
	if _, exists := s.sessions[key]; exists {
		s.mu.Unlock()
		return fmt.Errorf("drain already active for node %s", nodeName)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.sessions[key] = &DrainSession{
		contextName: contextName,
		nodeName:    nodeName,
		cancel:      cancel,
	}
	s.mu.Unlock()

	s.changed(contextName, nodeName)
	s.updated(contextName)

	go func() {
		emit := func(data map[string]string) { s.emit(contextName, ":"+nodeName, data) }
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.sessions, key)
			s.mu.Unlock()
			s.changed(contextName, nodeName)
			s.updated(contextName)
		}()

		conn, err := s.appService.ClusterManager().GetConnection(contextName)
		if err != nil {
			emit(map[string]string{"type": "error", "message": err.Error()})
			emit(map[string]string{"type": "complete"})
			return
		}

		node, err := conn.Clientset.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
		if err != nil {
			emit(map[string]string{"type": "error", "message": err.Error()})
			emit(map[string]string{"type": "complete"})
			return
		}

		writer := &drainWriter{emit: func(msg string) {
			emit(map[string]string{"type": "log", "message": msg})
		}}

		// Read-only turned on (settings, the header, or a kubeconfig reload)
		// stops the drain before its next eviction: checked as each eviction
		// starts, and every drainPollInterval while it waits.
		guard := &drainGuard{check: func() error {
			if !s.appService.ReadOnly(contextName) {
				return nil
			}
			return s.appService.readOnlyError(contextName, "draining")
		}, cancel: cancel}
		go guard.poll(ctx)

		helper := &drain.Helper{
			Ctx:                 ctx,
			Client:              conn.Clientset,
			IgnoreAllDaemonSets: true,
			DeleteEmptyDirData:  true,
			GracePeriodSeconds:  -1,
			Timeout:             5 * time.Minute,
			Out:                 writer,
			ErrOut:              writer,
			OnPodDeletionOrEvictionStarted: func(*corev1.Pod, bool) {
				guard.stopIfRefused()
			},
			OnPodDeletionOrEvictionFinished: func(pod *corev1.Pod, _ bool, err error) {
				if err == nil {
					guard.evicted(pod.Namespace + "/" + pod.Name)
				}
			},
		}

		stopped := func(pods []corev1.Pod) bool {
			reason := guard.reason()
			if reason == nil {
				return false
			}
			emit(map[string]string{"type": "error", "message": guard.report(reason, pods)})
			emit(map[string]string{"type": "complete"})
			return true
		}

		if guard.stopIfRefused() && stopped(nil) {
			return
		}
		if err := drain.RunCordonOrUncordon(helper, node, true); err != nil {
			if stopped(nil) {
				return
			}
			if ctx.Err() != nil {
				emit(map[string]string{"type": "cancelled"})
				return
			}
			emit(map[string]string{"type": "error", "message": err.Error()})
			emit(map[string]string{"type": "complete"})
			return
		}

		// drain.RunNodeDrain, with the pod list kept for the report.
		list, errs := helper.GetPodsForDeletion(nodeName)
		if errs != nil {
			emit(map[string]string{"type": "error", "message": utilerrors.NewAggregate(errs).Error()})
			emit(map[string]string{"type": "complete"})
			return
		}
		if warnings := list.Warnings(); warnings != "" {
			_, _ = fmt.Fprintf(writer, "WARNING: %s\n", warnings)
		}
		if err := helper.DeleteOrEvictPods(list.Pods()); err != nil {
			if stopped(list.Pods()) {
				return
			}
			if ctx.Err() != nil {
				emit(map[string]string{"type": "cancelled"})
				return
			}
			emit(map[string]string{"type": "error", "message": err.Error()})
		} else if stopped(list.Pods()) {
			return
		}

		emit(map[string]string{"type": "complete"})
	}()

	return nil
}

const drainPollInterval = 500 * time.Millisecond

// drainGuard stops a drain once its cluster is read-only, and keeps what it
// evicted for the report.
type drainGuard struct {
	check  func() error
	cancel context.CancelFunc

	mu      deadlock.Mutex
	refusal error
	done    []string
}

func (g *drainGuard) poll(ctx context.Context) {
	tick := time.NewTicker(drainPollInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if g.stopIfRefused() {
				return
			}
		}
	}
}

// stopIfRefused cancels the drain when the cluster is read-only now.
func (g *drainGuard) stopIfRefused() bool {
	err := g.check()
	if err == nil {
		return false
	}
	g.mu.Lock()
	if g.refusal == nil {
		g.refusal = err
	}
	g.mu.Unlock()
	g.cancel()
	return true
}

func (g *drainGuard) reason() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.refusal
}

func (g *drainGuard) evicted(pod string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.done = append(g.done, pod)
}

// report says why the drain stopped, which pods it evicted and which not.
func (g *drainGuard) report(reason error, pods []corev1.Pod) string {
	g.mu.Lock()
	evicted := slices.Sorted(slices.Values(g.done))
	g.mu.Unlock()
	var rest []string
	for _, p := range pods {
		if name := p.Namespace + "/" + p.Name; !slices.Contains(evicted, name) {
			rest = append(rest, name)
		}
	}
	list := func(names []string) string {
		if len(names) == 0 {
			return "none"
		}
		return strings.Join(names, ", ")
	}
	if pods == nil {
		return fmt.Sprintf("Drain stopped before cordoning the node: %s. Nothing was evicted.", reason)
	}
	return fmt.Sprintf("Drain stopped before its next eviction: %s. The node stays cordoned. Evicted: %s. Not evicted: %s.", reason, list(evicted), list(rest))
}

func (s *DrainService) CancelDrain(contextName, nodeName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sessionKey(contextName, nodeName)
	sess, exists := s.sessions[key]
	if !exists {
		return fmt.Errorf("no active drain for node %s", nodeName)
	}
	sess.cancel()
	return nil
}

func (s *DrainService) IsActive(contextName, nodeName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, exists := s.sessions[sessionKey(contextName, nodeName)]
	return exists
}

func (s *DrainService) ListActive(contextName string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var result []string
	for key, sess := range s.sessions {
		if sess.contextName == contextName {
			_ = key
			result = append(result, sess.nodeName)
		}
	}
	return result
}

type drainWriter struct {
	emit func(string)
	mu   deadlock.Mutex
	buf  bytes.Buffer
}

func (w *drainWriter) Write(p []byte) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	for {
		line, err := w.buf.ReadString('\n')
		if err != nil {
			if line != "" {
				w.buf.Reset()
				w.buf.WriteString(line)
			}
			break
		}
		msg := line[:len(line)-1]
		if msg != "" {
			w.emit(msg)
		}
	}
	return len(p), nil
}

// Cordon marks the node as unschedulable.
func (s *DrainService) CordonNode(contextName, nodeName string) error {
	conn, err := s.appService.ClusterManager().GetConnection(contextName)
	if err != nil {
		return err
	}
	node, err := conn.Clientset.CoreV1().Nodes().Get(s.ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	helper := &drain.Helper{Ctx: s.ctx, Client: conn.Clientset, Out: &bytes.Buffer{}, ErrOut: &bytes.Buffer{}}
	return drain.RunCordonOrUncordon(helper, node, true)
}

// Uncordon marks the node as schedulable.
func (s *DrainService) UncordonNode(contextName, nodeName string) error {
	conn, err := s.appService.ClusterManager().GetConnection(contextName)
	if err != nil {
		return err
	}
	node, err := conn.Clientset.CoreV1().Nodes().Get(s.ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	helper := &drain.Helper{Ctx: s.ctx, Client: conn.Clientset, Out: &bytes.Buffer{}, ErrOut: &bytes.Buffer{}}
	return drain.RunCordonOrUncordon(helper, node, false)
}
