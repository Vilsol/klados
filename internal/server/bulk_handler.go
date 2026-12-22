package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/Vilsol/klados/internal/services"
)

// maxBulkTargets bounds one request; the client chunks larger selections.
const maxBulkTargets = 500

type bulkHandler struct {
	bulk     *services.Bulk
	contexts contextIDs
}

// NewBulkHandler serves POST /bulk/{op} (op: delete, label, annotate, scale, restart)
// with a services.BulkRequest JSON body, answering {"results": [...]}. The
// request's context is resolved to its id; an unknown one is 404.
func NewBulkHandler(bulk *services.Bulk, contexts contextIDs) http.Handler {
	return bulkHandler{bulk: bulk, contexts: contexts}
}

func (h bulkHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req services.BulkRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		http.Error(w, "invalid body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(req.Targets) > maxBulkTargets {
		http.Error(w, fmt.Sprintf("at most %d targets per request", maxBulkTargets), http.StatusBadRequest)
		return
	}
	id, ok := h.contexts.resolve(req.Context)
	if !ok {
		http.Error(w, contextNotLoaded(req.Context), http.StatusNotFound)
		return
	}
	req.Context = id
	results, err := h.bulk.Run(r.Context(), services.BulkOp(r.PathValue("op")), req)
	switch {
	case errors.Is(err, services.ErrReadOnly):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	case errors.Is(err, services.ErrBulkInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
}
