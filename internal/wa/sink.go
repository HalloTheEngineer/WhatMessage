package wa

import (
	"context"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

// EventPublisher is implemented by the control server to fan out live events.
type EventPublisher interface {
	Publish(evt model.Event)
}

// uiSink forwards stored messages and chats to the control API event hub.
type uiSink struct {
	publisher EventPublisher
}

// NewUISink creates a MessageSink that publishes to the control API.
func NewUISink(p EventPublisher) MessageSink { return &uiSink{publisher: p} }

func (s *uiSink) MessageStored(ctx context.Context, msg model.Message, inserted bool) {
	if s.publisher == nil {
		return
	}
	s.publisher.Publish(model.Event{Type: model.EventMessage, Data: msg})
}

func (s *uiSink) ChatStored(ctx context.Context, chat model.Chat) {
	if s.publisher == nil {
		return
	}
	s.publisher.Publish(model.Event{Type: model.EventChat, Data: chat})
}
