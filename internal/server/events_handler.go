package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
)

var errOverflow = errors.New("event subscriber overflowed; resubscribe and re-list")

// EventHandler implements kladosv1connect.EventServiceHandler on top of Hub.
type EventHandler struct {
	hub     *Hub
	closing context.Context
}

// NewEventHandler returns a handler whose streams end with closing.
func NewEventHandler(closing context.Context, hub *Hub) *EventHandler {
	return &EventHandler{hub: hub, closing: closing}
}

// windowTopics are those of the windows among themselves (BottomPanel and
// PanelWindow): the only ones that a client may publish.
const windowTopics = "panel:"

func (e *EventHandler) Publish(
	ctx context.Context,
	req *kladosv1.PublishRequest,
) (*kladosv1.PublishResponse, error) {
	ev := req.GetEvent()
	if ev == nil || ev.GetName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "event name required")
	}
	if !strings.HasPrefix(ev.GetName(), windowTopics) {
		return nil, connect.NewError(connect.CodePermissionDenied, "only events of the "+windowTopics+" topics can be published")
	}
	var payload any
	if len(ev.GetPayloadJson()) > 0 {
		if err := json.Unmarshal(ev.GetPayloadJson(), &payload); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
	}
	e.hub.Emit(ev.GetName(), payload)
	return &kladosv1.PublishResponse{}, nil
}

func (e *EventHandler) Subscribe(
	ctx context.Context,
	req *kladosv1.SubscribeRequest,
	stream kladosv1connect.EventServiceSubscribeServerStream,
) error {
	topics := req.GetTopics()
	if len(topics) == 0 {
		return connect.NewError(connect.CodeInvalidArgument, "at least one topic required")
	}

	sub := e.hub.Subscribe(topics)

	// Flush an empty ack batch immediately: response headers are only written
	// on the first Send, and clients block on them to learn the subscription
	// is live.
	if err := stream.Send(&kladosv1.EventBatch{}); err != nil {
		e.hub.remove(sub)
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(e.closing, cancel)()
	err := sub.Run(ctx, func(batch []Event) error {
		out := &kladosv1.EventBatch{Events: make([]*kladosv1.Event, len(batch))}
		for i, ev := range batch {
			out.Events[i] = &kladosv1.Event{Name: ev.Name, PayloadJson: ev.PayloadJSON}
		}
		return stream.Send(out)
	})
	if errors.Is(err, errOverflow) {
		return connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err)
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
