package inproc

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// A read that panics is answered with that, and what else panics behind a page is told
// to the window. The Backend goes on, and ends.
func TestAPanicBehindAPage(t *testing.T) {
	caught.Expect(t)
	c := start(t, uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(1)}))
	c.Connect(c.id("prod"))
	var err error
	read(context.Background(), c.Backend, string(c.id("prod")), func(context.Context, string) (int, error) { panic("on purpose") }, func(_ int, e error) { err = e })
	c.Until(t, "the answer", func() bool { return err != nil })
	testza.AssertErrorIs(t, err, caught.Err)

	told := make(chan string, 1)
	caught.OnPanic(func(where string) { told <- where })
	defer caught.OnPanic(nil)
	c.watch(context.Background(), func(context.Context) { panic("on purpose") })
	testza.AssertEqual(t, "reading or changing something for a page", <-told)
	read(context.Background(), c.Backend, string(c.id("prod")), func(context.Context, string) (int, error) { return 7, nil }, func(n int, e error) { err = e })
	c.Until(t, "the next one", func() bool { return err == nil })
}
