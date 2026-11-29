// Package engine assembles the realtime list engine from its parts
// (docs/REALTIME_REDESIGN.md, section 4): one Projector, Stores, Views and
// Objects, built once and shared by every Session.
package engine

import (
	"context"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/realtime/view"
	"github.com/Vilsol/klados/internal/resource"
)

type Config struct {
	Info    realtime.ClusterInfo
	Sources realtime.SourceFactory
	// Columns, as projection.Options.
	Descriptor  func(gvr string) *resource.Descriptor
	UserColumns func(gvr string) []resource.Column
	Enrichers   *resource.EnricherRegistry
	// Zero values take the store package's defaults.
	Budget int64
	Grace  time.Duration
	// How long a View nobody uses keeps its index (view.Options.Grace).
	ViewGrace time.Duration
	// Ingest workers per Store; zero takes the store default.
	Workers int
}

type Engine struct {
	Projector *projection.Projector
	Stores    *store.Stores
	Views     *view.Views
	Objects   *store.Objects
}

// New starts the engine; ctx carries the logger. Close stops it.
func New(ctx context.Context, cfg Config) *Engine {
	proj := projection.New(ctx, projection.Options{
		Descriptor:  cfg.Descriptor,
		UserColumns: cfg.UserColumns,
		Enrichers:   cfg.Enrichers,
	})
	stores := store.New(ctx, store.Config{
		Info:      cfg.Info,
		Projector: proj,
		Sources:   cfg.Sources,
		Grace:     cfg.Grace,
		Budget:    cfg.Budget,
		Workers:   cfg.Workers,
	})
	return &Engine{
		Projector: proj,
		Stores:    stores,
		Views:     view.NewWithOptions(ctx, stores, proj, view.Options{Grace: cfg.ViewGrace}),
		Objects:   store.NewObjects(stores, proj),
	}
}

// Backend is what a Session serves; topics may be nil.
func (e *Engine) Backend(topics realtime.Topics) realtime.Backend {
	return realtime.Backend{Views: e.Views, Objects: e.Objects, Topics: topics}
}

// Close stops every View, Store and Source.
func (e *Engine) Close() {
	e.Views.Close()
	e.Stores.Close()
}
