package server

import (
	"context"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/services"
)

type SchemaHandler struct {
	svc *services.SchemaService
}

func NewSchemaHandler(svc *services.SchemaService) *SchemaHandler {
	return &SchemaHandler{svc: svc}
}

func (h *SchemaHandler) GetSchema(ctx context.Context, req *kladosv1.SchemaGetSchemaRequest) (*kladosv1.JsonResponse, error) {
	m := req
	schema, err := h.svc.GetSchema(m.GetContext(), m.GetGvr(), m.GetKind())
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(schema)
}
