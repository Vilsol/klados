package services

import (
	"context"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/exec"
)

type ExecService struct {
	appService *AppService
	manager    *exec.Manager
	ctx        context.Context
}

func NewExecService(appSvc *AppService) *ExecService {
	return &ExecService{appService: appSvc}
}

func (s *ExecService) Startup(ctx context.Context) error {
	s.ctx = ctx
	s.manager = s.appService.ExecManager()
	return nil
}

func (s *ExecService) Shutdown() error {
	if s.manager != nil {
		s.manager.StopAll()
	}
	return nil
}

// OpenExecSession opens a shell in a pod, for the terminal and a UI plugin's
// ctx.exec.open. A read-only cluster refuses it: a shell can change anything
// the pod can reach.
func (s *ExecService) OpenExecSession(ctxName, ns, podName, container, shell string) (string, error) {
	return Ask(s.ctx, s.appService, cluster.Request{Context: ctxName, Write: "opening a shell"}, func(_ context.Context, id string) (string, error) {
		return s.manager.OpenSession(id, ns, podName, container, shell)
	})
}

// OpenShell is OpenExecSession for a frontend in this process: the shell runs
// until ctx ends or it is closed, or its cluster becomes read-only (execGuard).
func (s *ExecService) OpenShell(ctx context.Context, ctxName, ns, podName, container, shell string) (*exec.Shell, error) {
	return Ask(ctx, s.appService, cluster.Request{Context: ctxName, Write: "opening a shell"}, func(_ context.Context, id string) (*exec.Shell, error) {
		return s.manager.Open(ctx, id, ns, podName, container, shell)
	})
}

func (s *ExecService) CloseExecSession(sessionID string) {
	s.manager.CloseSession(sessionID)
}
