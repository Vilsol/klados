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
	// Optional layers over the Projector, the Stores and the object watches
	// (plugin enrichment). Every other part is given the wrapped ones.
	WrapProjector func(realtime.Projector) realtime.Projector
	WrapStores    func(realtime.Stores) realtime.Stores
	WrapObjects   func(realtime.Objects) realtime.Objects
	// Zero values take the store package's defaults.
	Budget int64
	Grace  time.Duration
	// How long a View nobody uses keeps its index (view.Options.Grace).
	ViewGrace time.Duration
	// Columns to sort by that are not in the objects (view.Options.Outside).
	Outside realtime.Outside
	// Ingest workers per Store; zero takes the store default.
	Workers int
	// Load plans of the Stores (store.Config.Plans); nil loads every Store
	// by DefaultPlan.
	Plans realtime.LoadPlans
	// AutoLimit replaces realtime.AutoFullSweepLimit when not zero (tests).
	AutoLimit int
	// Backfill chunk size and shrink delay (store.Config); zero takes the
	// store defaults.
	BackfillChunk int
	ShrinkDelay   time.Duration
}

type Engine struct {
	// Projector is the cel-go Projector itself, for Invalidate and
	// Reproject; Columns is what the Stores, Views and Objects use.
	Projector *projection.Projector
	Columns   realtime.Projector
	// Cache is the store package's Stores, for Stats and SetBudget; Stores
	// is what the Views and Objects use.
	Cache   *store.Stores
	Stores  realtime.Stores
	Views   *view.Views
	Objects realtime.Objects
}

// New starts the engine; ctx carries the logger. Close stops it.
func New(ctx context.Context, cfg Config) *Engine {
	proj := projection.New(ctx, projection.Options{
		Descriptor:  cfg.Descriptor,
		UserColumns: cfg.UserColumns,
		Enrichers:   cfg.Enrichers,
	})
	var columns realtime.Projector = proj
	if cfg.WrapProjector != nil {
		columns = cfg.WrapProjector(proj)
	}
	cache := store.New(ctx, store.Config{
		Info:          cfg.Info,
		Projector:     columns,
		Sources:       cfg.Sources,
		Grace:         cfg.Grace,
		Budget:        cfg.Budget,
		Workers:       cfg.Workers,
		Plans:         cfg.Plans,
		AutoLimit:     cfg.AutoLimit,
		BackfillChunk: cfg.BackfillChunk,
		ShrinkDelay:   cfg.ShrinkDelay,
	})
	var stores realtime.Stores = cache
	if cfg.WrapStores != nil {
		stores = cfg.WrapStores(cache)
	}
	var objects realtime.Objects = store.NewObjects(stores, columns)
	if cfg.WrapObjects != nil {
		objects = cfg.WrapObjects(objects)
	}
	return &Engine{
		Projector: proj,
		Columns:   columns,
		Cache:     cache,
		Stores:    stores,
		Views:     view.NewWithOptions(ctx, stores, columns, view.Options{Grace: cfg.ViewGrace, Outside: cfg.Outside}),
		Objects:   objects,
	}
}

// Backend is what a Session serves; topics may be nil.
func (e *Engine) Backend(topics realtime.Topics) realtime.Backend {
	return realtime.Backend{Views: e.Views, Objects: e.Objects, Topics: topics}
}

// Close stops every View, Store and Source.
func (e *Engine) Close() {
	e.Views.Close()
	e.Cache.Close()
}
