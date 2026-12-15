package services

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/sasha-s/go-deadlock"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

// emit publishes drain:{ctx}{suffix} under the context's id and, while the
// frontend keys contexts by name, its transitional key.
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

		helper := &drain.Helper{
			Ctx:                 ctx,
			Client:              conn.Clientset,
			IgnoreAllDaemonSets: true,
			DeleteEmptyDirData:  true,
			GracePeriodSeconds:  -1,
			Timeout:             5 * time.Minute,
			Out:                 writer,
			ErrOut:              writer,
		}

		if err := drain.RunCordonOrUncordon(helper, node, true); err != nil {
			if ctx.Err() != nil {
				emit(map[string]string{"type": "cancelled"})
				return
			}
			emit(map[string]string{"type": "error", "message": err.Error()})
			emit(map[string]string{"type": "complete"})
			return
		}

		if err := drain.RunNodeDrain(helper, nodeName); err != nil {
			if ctx.Err() != nil {
				emit(map[string]string{"type": "cancelled"})
				return
			}
			emit(map[string]string{"type": "error", "message": err.Error()})
		}

		emit(map[string]string{"type": "complete"})
	}()

	return nil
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
