package services

import (
	"context"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
)

// PortForwardService exposes the port-forward manager. Saved forwards are
// the desired state; supervisors follow cluster connect/disconnect through
// hooks registered in AppService.Startup.
type PortForwardService struct {
	appService *AppService
	manager    *portforward.Manager
	ctx        context.Context
}

func NewPortForwardService(appSvc *AppService) *PortForwardService {
	return &PortForwardService{appService: appSvc}
}

func (s *PortForwardService) Startup(ctx context.Context) error {
	s.ctx = ctx
	s.manager = s.appService.PortForwardManager()
	return nil
}

func (s *PortForwardService) Shutdown() error {
	if s.manager != nil {
		s.manager.DropGone()
		s.manager.StopAll()
	}
	return nil
}

// StartForward saves a new enabled forward and starts it.
func (s *PortForwardService) StartForward(contextName, namespace string, targetKind portforward.TargetKind, targetName, targetGVR string, localPort, remotePort int) (portforward.ForwardSpec, error) {
	return s.manager.Start(portforward.ForwardSpec{
		ContextName: contextName,
		Namespace:   namespace,
		TargetKind:  targetKind,
		TargetName:  targetName,
		TargetGVR:   targetGVR,
		LocalPort:   localPort,
		RemotePort:  remotePort,
	})
}

// StopForward stops a forward and disables it, so it stays stopped across
// reconnects and restarts until started again.
func (s *PortForwardService) StopForward(forwardID string) error {
	return s.manager.StopForward(forwardID)
}

// ConnectSavedForward enables a saved forward and starts it if needed.
func (s *PortForwardService) ConnectSavedForward(ctxName, savedID string) (portforward.ForwardSpec, error) {
	return s.manager.Enable(ctxName, savedID)
}

func (s *PortForwardService) ListForwards(contextName string) []portforward.ForwardSpec {
	return s.manager.ListForwards(contextName)
}

func (s *PortForwardService) SavePortForward(ctxName string, fwd config.SavedPortForward) error {
	return s.manager.SaveForward(ctxName, fwd)
}

func (s *PortForwardService) RemoveSavedPortForward(ctxName, id string) error {
	return s.manager.RemoveSavedForward(ctxName, id)
}

func (s *PortForwardService) SetPortForwardEnabled(ctxName, id string, enabled bool) error {
	return s.manager.SetForwardEnabled(ctxName, id, enabled)
}

func (s *PortForwardService) ListSavedPortForwards(ctxName string) []config.SavedPortForward {
	return s.manager.ListSavedForwards(ctxName)
}
