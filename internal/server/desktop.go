package server

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
)

// Desktop is implemented by the desktop shell (Wails) to expose native
// integrations the browser can't provide. Nil in server mode; the frontend
// gates on GetCapabilities and falls back to web equivalents.
type Desktop interface {
	// BrowseKubeconfigFile / BrowsePluginFile return the selected file path
	// ("" on cancel); BrowseManifestFile returns the file's content.
	BrowseKubeconfigFile() (string, error)
	BrowseManifestFile() (string, error)
	BrowsePluginFile() (string, error)
	// OpenPanelWindow opens (or focuses) a real OS window for a bottom-panel
	// tab, loading the SPA with ?panel={id}.
	OpenPanelWindow(panelID, title string) error
	// ClosePanelWindow closes a popped-out window without emitting
	// panel:closed — the tab is popping back into the bottom panel, not being
	// dismissed, so the close must not take the tab down with it.
	ClosePanelWindow(panelID string) error
	// OpenURL opens a URL in the system default browser.
	OpenURL(url string) error
	// ShowFile opens the folder of a file in the file manager.
	ShowFile(path string) error
	// SaveFile asks where to save a file, offering suggestedName; "" means
	// the user cancelled.
	SaveFile(suggestedName string) (string, error)
}

var errDesktopOnly = errors.New("only available in the desktop app")

// ErrNoFileDialog means the desktop shell has no file dialog it can open
// without risking the process. The web file input is no way out on desktop:
// WebKitGTK shows it through the same GTK chooser.
var ErrNoFileDialog = errors.New("no file dialog is available: GTK's file chooser schema is not installed and no desktop portal answered (see the app log)")

func browseError(err error) error {
	if errors.Is(err, ErrNoFileDialog) {
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	}
	return connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
}

func (h *AppHandler) BrowseKubeconfigFile(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.AppBrowseFileResponse, error) {
	if h.desktop == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errDesktopOnly.Error()).WithCause(errDesktopOnly)
	}
	path, err := h.desktop.BrowseKubeconfigFile()
	if err != nil {
		return nil, browseError(err)
	}
	return &kladosv1.AppBrowseFileResponse{Value: path}, nil
}

func (h *AppHandler) BrowseManifestFile(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.AppBrowseFileResponse, error) {
	if h.desktop == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errDesktopOnly.Error()).WithCause(errDesktopOnly)
	}
	content, err := h.desktop.BrowseManifestFile()
	if err != nil {
		return nil, browseError(err)
	}
	return &kladosv1.AppBrowseFileResponse{Value: content}, nil
}

func (h *AppHandler) BrowsePluginFile(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.AppBrowseFileResponse, error) {
	if h.desktop == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errDesktopOnly.Error()).WithCause(errDesktopOnly)
	}
	path, err := h.desktop.BrowsePluginFile()
	if err != nil {
		return nil, browseError(err)
	}
	return &kladosv1.AppBrowseFileResponse{Value: path}, nil
}

// checkWebURL accepts only absolute http(s) URLs with a host and no
// credentials: the desktop hands the URL to xdg-open, which opens any scheme
// it has a handler for (file:, smb:, custom app schemes).
func checkWebURL(raw string) error {
	if strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }) >= 0 {
		return errors.New("URL contains whitespace or control characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("only http and https links can be opened, not %q", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("URL has no host")
	}
	if u.User != nil {
		return errors.New("URL must not contain credentials")
	}
	return nil
}

func (h *AppHandler) OpenURL(ctx context.Context, req *kladosv1.AppOpenURLRequest) (*kladosv1.EmptyResponse, error) {
	if err := checkWebURL(req.GetUrl()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	if h.desktop == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errDesktopOnly.Error()).WithCause(errDesktopOnly)
	}
	if err := h.desktop.OpenURL(req.GetUrl()); err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.EmptyResponse{}, nil
}

// ShowLogFile takes no path from the client, which could open any other.
func (h *AppHandler) ShowLogFile(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.EmptyResponse, error) {
	if h.desktop == nil || h.caps.LogFile == "" {
		return nil, connect.NewError(connect.CodeUnimplemented, errDesktopOnly.Error()).WithCause(errDesktopOnly)
	}
	if err := h.desktop.ShowFile(h.caps.LogFile); err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.EmptyResponse{}, nil
}

// WindowHandler implements kladosv1connect.WindowServiceHandler.
type WindowHandler struct {
	desktop Desktop
}

func NewWindowHandler(desktop Desktop) *WindowHandler {
	return &WindowHandler{desktop: desktop}
}

func (h *WindowHandler) OpenPanelWindow(ctx context.Context, req *kladosv1.WindowOpenPanelRequest) (*kladosv1.EmptyResponse, error) {
	if h.desktop == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errDesktopOnly.Error()).WithCause(errDesktopOnly)
	}
	if err := h.desktop.OpenPanelWindow(req.GetPanelId(), req.GetTitle()); err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.EmptyResponse{}, nil
}

func (h *WindowHandler) ClosePanelWindow(ctx context.Context, req *kladosv1.WindowClosePanelRequest) (*kladosv1.EmptyResponse, error) {
	if h.desktop == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errDesktopOnly.Error()).WithCause(errDesktopOnly)
	}
	if err := h.desktop.ClosePanelWindow(req.GetPanelId()); err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.EmptyResponse{}, nil
}
