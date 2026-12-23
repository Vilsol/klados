package panelview

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/services"
)

// Version names the whole text of a block whose model has only the beginning of
// it (PLUGIN_UI.md 4.4.7), "" if the model has all there is.
func Version(d *model.BlockCode) string {
	if d.Size == nil {
		return ""
	}
	return Number(float64(*d.Size)) + " " + Or(d.Sum, "")
}

// ReadText gives the whole text of a block of the state on screen to done, once,
// on the UI goroutine.
type ReadText func(done func(text string, err error))

// LongText is the whole of such a text, read when somebody wants it. It belongs
// to the UI goroutine.
type LongText struct {
	// Text is the last that came, of the version Of, "" for none yet.
	Text, Of string
	// Failure is why there is no newer one, "" for no reason. Late: another state
	// took the place of the one it was asked of, so ask Again of the next.
	Failure string
	Late    bool

	reads  string // the version on its way
	failed string // the version of Failure
	then   func(string)
}

// Busy says whether it is being read.
func (t *LongText) Busy() bool { return t.reads != "" }

// Want has the text of a version read, unless it is there, on its way, or was
// refused. changed runs when there is news.
func (t *LongText) Want(version string, read ReadText, changed func()) {
	if version == t.Of || t.Busy() || t.failed == version {
		return
	}
	t.reads = version
	done := func(text string, err error) {
		t.reads, t.Failure, t.failed = "", "", ""
		then := t.then
		t.then = nil
		if err != nil {
			t.Failure, t.failed = err.Error(), version
			refusal, ok := errors.AsType[*services.ActionRefusal](err)
			t.Late = ok && refusal.Code == services.RefusedRevision
		} else if t.Text, t.Of = text, version; then != nil {
			then(text)
		}
		changed()
	}
	if read == nil {
		done("", errors.New("this place shows only the beginning of the text"))
		return
	}
	read(done)
}

// Take gives the text of a version to do, now or when it was read.
func (t *LongText) Take(version string, read ReadText, changed func(), do func(string)) {
	if version == t.Of {
		do(t.Text)
		return
	}
	t.then = do
	t.Again()
	t.Want(version, read, changed)
}

// Again forgets a failure, so that Want asks once more.
func (t *LongText) Again() { t.Failure, t.failed, t.Late = "", "", false }

// maxHead bounds what is shown of a text at first: one line may be all of it.
const maxHead = 16 << 10

// Beginning is the first lines of a text, all of it if there are no more, and
// whether that is so.
func Beginning(text string, lines int) (head string, all bool) {
	end := 0
	for range lines {
		i := strings.IndexByte(text[end:], '\n')
		if i < 0 {
			end = len(text)
			break
		}
		if end += i + 1; end >= maxHead {
			break
		}
	}
	if end > maxHead {
		for end = maxHead; !utf8.RuneStart(text[end]); end-- {
		}
	}
	return strings.TrimSuffix(text[:end], "\n"), end == len(text)
}

// Lines is how many a text has. The break at its end starts none.
func Lines(text string) int { return strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1 }
