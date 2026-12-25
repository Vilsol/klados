package cluster

import (
	"context"
	"errors"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/caught"
)

func TestServe_APanicIsAnError(t *testing.T) {
	caught.Expect(t)
	api, _, release := heldAPI()
	defer close(release)
	f := connectThrough(t, api, "{}", nil)
	ask := func(write string) error {
		_, err := Ask(context.Background(), f.m, Request{Context: f.id, Write: write}, func(context.Context) (int, error) { panic("on purpose") })
		return err
	}
	testza.AssertErrorIs(t, ask(""), caught.Err)

	// How far a write came is not known.
	err := ask("deleting a resource")
	testza.AssertErrorIs(t, err, caught.Err)
	_, uncertain := errors.AsType[*UncertainWriteError](err)
	testza.AssertTrue(t, uncertain)
}
