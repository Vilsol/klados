package services

import (
	"context"
	"fmt"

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

// ReadOnlyExecError refuses a shell on a read-only cluster: a shell can
// change anything the pod can reach. Cluster is its display name.
type ReadOnlyExecError struct{ Cluster string }

func (e *ReadOnlyExecError) Error() string {
	return fmt.Sprintf("opening a shell refused: cluster %q is read-only", e.Cluster)
}

// OpenExecSession opens a shell in a pod, for the terminal and a UI plugin's
// ctx.exec.open. A read-only cluster refuses it here, whatever the UI shows;
// the setting is read through the state key, so a held name's applies.
func (s *ExecService) OpenExecSession(ctxName, ns, podName, container, shell string) (string, error) {
	if s.appService.Config().ResolveForCluster(s.appService.stateKey(ctxName)).ReadOnly {
		return "", &ReadOnlyExecError{Cluster: s.appService.ClusterManager().DisplayName(ctxName)}
	}
	return s.manager.OpenSession(ctxName, ns, podName, container, shell)
}

func (s *ExecService) CloseExecSession(sessionID string) {
	s.manager.CloseSession(sessionID)
}
