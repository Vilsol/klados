package manifest

import (
	"errors"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// The values of a Secret are in nothing that a Draft gives away, until the user asks for
// those of one Item (Reveal).

const secrets = "core.v1.secrets"

// Values tells that what is shown of an Item is without the values of a Secret, or, if
// Shown, has them.
type Values struct {
	Shown bool   `json:"shown,omitempty"`
	Says  string `json:"says"`
}

// Reveal has the Detail of an Item show the values, or hide them again.
func (d *Draft) Reveal(i *Item, on bool) {
	i.reveals = on
	d.opt.Changed()
}

func (i *Item) values() *Values {
	if i.reveals {
		return &Values{Shown: true, Says: "The values of this Secret are shown."}
	}
	return &Values{Says: "The values of this Secret are hidden."}
}

// withheld is what the API server said of a Secret without what may quote a value of it,
// and whole what it said.
type withheld struct {
	error
	whole error
}

func (e *withheld) Unwrap() error { return e.error }

// fails has why the Item was not taken.
func (i *Item) fails(err error) {
	if i.Err = i.doc.Locate(err); i.GVR == secrets && quotes(err) {
		i.Err = &withheld{yamledit.Quiet(i.Err), i.Err}
	}
}

// quotes reports whether an error may have a value of the object in it, as all that the API
// server and its webhooks and policies say may, but for who may do what and which object is there.
func quotes(err error) bool {
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		return false
	}
	says := status.Status().Message
	if _, why, is := strings.Cut(says, " is forbidden: "); is && apierrors.IsForbidden(err) {
		return !strings.HasPrefix(why, "User ")
	}
	return strings.HasPrefix(says, "admission webhook ") || !apierrors.IsAlreadyExists(err) && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err)
}
