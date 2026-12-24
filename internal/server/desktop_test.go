package server

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/services"
)

// fakeDesktop records what the shell was asked to do.
type fakeDesktop struct {
	opened    []string
	closed    []string
	suggested string
	// savePath is what the save dialog returns; "" is a cancel.
	savePath  string
	browseErr error
	urls      []string
	shown     []string
}

func (f *fakeDesktop) BrowseKubeconfigFile() (string, error) { return "", f.browseErr }
func (f *fakeDesktop) BrowseManifestFile() (string, error)   { return "", f.browseErr }
func (f *fakeDesktop) BrowsePluginFile() (string, error)     { return "", f.browseErr }
func (f *fakeDesktop) OpenURL(u string) error {
	f.urls = append(f.urls, u)
	return nil
}

func (f *fakeDesktop) ShowFile(path string) error {
	f.shown = append(f.shown, path)
	return nil
}

func TestAppHandler_LogFile(t *testing.T) {
	ctx, desktop := context.Background(), &fakeDesktop{}
	svc := services.NewAppService(&config.Config{}, nil, ctx, nil, nil)
	h := NewAppHandler(svc, Capabilities{Mode: "desktop", LogFile: "/state/klados.log"}, desktop)
	caps, err := h.GetCapabilities(ctx, &kladosv1.EmptyRequest{})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "/state/klados.log", caps.GetLogFile())
	_, err = h.ShowLogFile(ctx, &kladosv1.EmptyRequest{})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"/state/klados.log"}, desktop.shown)

	for _, without := range []*AppHandler{NewAppHandler(nil, Capabilities{Mode: "server"}, nil), NewAppHandler(nil, Capabilities{Mode: "desktop"}, desktop)} {
		_, err = without.ShowLogFile(ctx, &kladosv1.EmptyRequest{})
		testza.AssertEqual(t, connect.CodeUnimplemented, connect.CodeOf(err))
	}
	testza.AssertLen(t, desktop.shown, 1)
}

func TestAppHandler_BrowseWithoutAnyFileDialog(t *testing.T) {
	h := NewAppHandler(nil, Capabilities{}, &fakeDesktop{browseErr: ErrNoFileDialog})
	ctx := context.Background()

	for name, browse := range map[string]func() error{
		"kubeconfig": func() error { _, err := h.BrowseKubeconfigFile(ctx, &kladosv1.EmptyRequest{}); return err },
		"manifest":   func() error { _, err := h.BrowseManifestFile(ctx, &kladosv1.EmptyRequest{}); return err },
		"plugin":     func() error { _, err := h.BrowsePluginFile(ctx, &kladosv1.EmptyRequest{}); return err },
	} {
		err := browse()
		testza.AssertEqual(t, connect.CodeFailedPrecondition, connect.CodeOf(err), name)
		testza.AssertContains(t, err.Error(), "no file dialog", name)
	}
}

func (f *fakeDesktop) SaveFile(suggestedName string) (string, error) {
	f.suggested = suggestedName
	return f.savePath, nil
}

func (f *fakeDesktop) OpenPanelWindow(panelID, _ string) error {
	f.opened = append(f.opened, panelID)
	return nil
}

func (f *fakeDesktop) ClosePanelWindow(panelID string) error {
	f.closed = append(f.closed, panelID)
	return nil
}

func TestWindowHandler_ClosePanelWindow_Desktop(t *testing.T) {
	desktop := &fakeDesktop{}
	h := NewWindowHandler(desktop)

	_, err := h.ClosePanelWindow(context.Background(), &kladosv1.WindowClosePanelRequest{
		PanelId: "panel-7",
	})

	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"panel-7"}, desktop.closed)
}

func TestWindowHandler_ClosePanelWindow_ServerMode(t *testing.T) {
	// Server mode has no native windows; the frontend catches Unimplemented
	// and closes the browser window it opened instead.
	h := NewWindowHandler(nil)

	_, err := h.ClosePanelWindow(context.Background(), &kladosv1.WindowClosePanelRequest{
		PanelId: "panel-7",
	})

	testza.AssertNotNil(t, err)
	testza.AssertEqual(t, connect.CodeUnimplemented, connect.CodeOf(err))
}

// Audit transport-security H1: any scheme went to xdg-open.
func TestAppHandler_OpenURL_OnlyWebLinks(t *testing.T) {
	ctx := context.Background()
	for _, u := range []string{
		"http://localhost:8080",
		"https://example.com/path?q=1#frag",
		"HTTPS://Example.com",
		"https://[::1]:8443/",
	} {
		desktop := &fakeDesktop{}
		_, err := NewAppHandler(nil, Capabilities{}, desktop).OpenURL(ctx, &kladosv1.AppOpenURLRequest{Url: u})
		testza.AssertNoError(t, err, u)
		testza.AssertEqual(t, []string{u}, desktop.urls, u)
	}

	for _, u := range []string{
		"file:///etc/passwd",
		"javascript:alert(1)",
		"vscode://file/etc/passwd",
		"smb://host/share",
		"data:text/html,<script>alert(1)</script>",
		"https://user:pass@example.com/",
		"https://user@example.com/",
		"http:///no-host",
		"//example.com",
		"example.com",
		"",
		" https://example.com",
		"https://example.com/ evil",
		"https://example.com/\nevil",
		"https://example.com/\x00",
		"https://example.com/\u2028",
		"-https://example.com",
	} {
		for _, desktop := range []*fakeDesktop{{}, nil} {
			var d Desktop
			if desktop != nil {
				d = desktop
			}
			_, err := NewAppHandler(nil, Capabilities{}, d).OpenURL(ctx, &kladosv1.AppOpenURLRequest{Url: u})
			testza.AssertEqual(t, connect.CodeInvalidArgument, connect.CodeOf(err), u)
			if desktop != nil {
				testza.AssertEqual(t, 0, len(desktop.urls), u)
			}
		}
	}
}
