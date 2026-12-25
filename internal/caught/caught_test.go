package caught

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
)

func logging() (context.Context, *bytes.Buffer) {
	var out bytes.Buffer
	return slox.Into(context.Background(), slog.New(slog.NewTextHandler(&out, nil))), &out
}

func TestDo_APanicIsAnErrorAndItsStackIsLoggedOnce(t *testing.T) {
	count := Expect(t)
	ctx, out := logging()
	fails := func() (int, error) {
		var m map[string]int
		m["token-abc"] = 1
		return 1, nil
	}
	for range 8 {
		_, err := Do(ctx, "a test", fails)
		testza.AssertErrorIs(t, err, Err)
	}
	testza.AssertEqual(t, 8, count())
	testza.AssertEqual(t, 1, strings.Count(out.String(), "stack="))
	testza.AssertContains(t, out.String(), "assignment to entry in nil map")
	testza.AssertContains(t, out.String(), "caught_test.go")
	testza.AssertEqual(t, 4, strings.Count(out.String(), "\n"), "the first, second, fourth and eighth")
}

func TestLog_AValueIsNotQuoted(t *testing.T) {
	Expect(t)
	ctx, out := logging()
	_, err := Do(ctx, "a test", func() (int, error) { panic("password=hunter2") })
	testza.AssertErrorIs(t, err, Err)
	testza.AssertNotContains(t, out.String(), "hunter2")
	testza.AssertContains(t, out.String(), "panic=string")
}

func TestPanic_NobodyElseSaysIt(t *testing.T) {
	Expect(t)
	ctx, _ := logging()
	var where string
	OnPanic(func(w string) { where = w })
	defer told.Store(nil)
	func() {
		defer Panic(ctx, "reading a file", nil)
		panic(1)
	}()
	testza.AssertEqual(t, "reading a file", where)
}

func TestLoop_BeginsAgain(t *testing.T) {
	Expect(t)
	ctx, _ := logging()
	runs := 0
	Loop(ctx, "a loop", func() {
		if runs++; runs < 3 {
			panic(runs)
		}
	})
	testza.AssertEqual(t, 3, runs)
}

func TestGroup_APanicOfAHelperIsOneOfWhoWaits(t *testing.T) {
	count := Expect(t)
	ctx, _ := logging()
	var others atomic.Int64
	_, err := Do(ctx, "the work", func() (int, error) {
		var g Group
		for i := range 4 {
			g.Go(ctx, "a part of it", func() {
				if i == 2 {
					panic(i)
				}
				others.Add(1)
			})
		}
		g.Wait()
		return 1, nil
	})
	testza.AssertErrorIs(t, err, Err)
	testza.AssertEqual(t, int64(3), others.Load())
	testza.AssertEqual(t, 1, count())
}

func TestStops_NotUnderGoTest(t *testing.T) {
	testza.AssertFalse(t, Stops())
	defer func() { testza.AssertEqual(t, "seen", recover()) }()
	defer Panic(context.Background(), "a test", nil)
	panic("seen")
}

// A mistake now and then does not add up to a rest of a minute.
func TestLoop_ForgetsWhatWasLongAgo(t *testing.T) {
	Expect(t)
	ctx, _ := logging()
	synctest.Test(t, func(t *testing.T) {
		var ended time.Time
		runs, longest := 0, time.Duration(0)
		Loop(ctx, "a loop", func() {
			if runs++; runs > 1 {
				longest = max(longest, time.Since(ended))
			}
			if runs < 20 {
				time.Sleep(time.Hour)
				ended = time.Now()
				panic(runs)
			}
		})
		testza.AssertTrue(t, longest < time.Second, longest)
	})
}
