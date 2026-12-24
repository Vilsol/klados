package helm

import (
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	release "helm.sh/helm/v4/pkg/release/v1"
)

func TestDiscreet_NoAttributeShowsASecret(t *testing.T) {
	var out strings.Builder
	d := &discreet{slog.NewTextHandler(&out, nil), &discreetState{}}
	d.redact.Store(new(Redactor(&release.Release{Name: "shop", Manifest: "kind: Secret\nstringData:\n  password: hunter2\n"})))

	slog.New(d).Error("could not set hunter2", "text", "it was hunter2", "error", errors.New("hunter2 is taken"), "release", "shop")

	testza.AssertNotContains(t, out.String(), "hunter2")
	testza.AssertContains(t, out.String(), "release=shop")
}
