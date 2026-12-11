package handler

import (
	"context"
	"errors"
	"log"

	"github.com/ayushdevani/forgecart/pkg/kafka"
	"github.com/ayushdevani/forgecart/pkg/outbox"
	"github.com/ayushdevani/forgecart/services/inventory-service/repository"
)

// EventHandler reacts to order events:
//
//	order.created                   -> reserve all lines atomically, then emit
//	                                   inventory.reserved or inventory.reservation_failed
//	order.status.updated: cancelled -> release the order's reserved stock
//	order.status.updated: shipped   -> consume the order's reserved stock
type EventHandler struct {
	repo *repository.InventoryRepository
}

func NewEventHandler(repo *repository.InventoryRepository) *EventHandler {
	return &EventHandler{repo: repo}
}

func (h *EventHandler) Handle(ctx context.Context, event kafka.Event) error {
	var e kafka.OrderEvent
	if err := event.Decode(&e); err != nil || e.OrderID == "" {
		log.Printf("Skipping malformed %s event", event.Type)
		return nil
	}

	switch event.Type {
	case kafka.OrderCreated:
		return h.reserve(ctx, e)
	case kafka.OrderStatusUpdated:
		switch e.Status {
		case "cancelled":
			return h.repo.FinishOrder(ctx, e.OrderID, true)
		case "shipped":
			return h.repo.FinishOrder(ctx, e.OrderID, false)
		}
	}
	return nil
}

func (h *EventHandler) reserve(ctx context.Context, e kafka.OrderEvent) error {
	key := kafka.OrderCreated + ":" + e.OrderID
	lines := make([]repository.Line, 0, len(e.Items))
	for _, it := range e.Items {
		lines = append(lines, repository.Line{ProductID: it.ProductID, Quantity: it.Quantity})
	}
	result := func(eventType, reason string) outbox.Message {
		return outbox.Message{
			Topic: kafka.TopicInventory,
			Key:   e.OrderID,
			Type:  eventType,
			Data:  kafka.InventoryEvent{OrderID: e.OrderID, UserID: e.UserID, Total: e.Total, Reason: reason},
		}
	}

	err := h.repo.ReserveOrder(ctx, key, e.OrderID, lines, result(kafka.InventoryReserved, ""))
	var stockErr *repository.StockError
	switch {
	case err == nil:
		log.Printf("Reserved stock for order %s (%d lines)", e.OrderID, len(lines))
		return nil
	case errors.Is(err, repository.ErrAlreadyProcessed):
		return nil
	case errors.As(err, &stockErr):
		reason := "insufficient stock for product " + stockErr.ProductID
		if errors.Is(err, repository.ErrNotFound) {
			reason = "product " + stockErr.ProductID + " is not stocked"
		}
		log.Printf("Reservation failed for order %s: %s", e.OrderID, reason)
		return h.repo.RecordFailure(ctx, key, result(kafka.InventoryReservationFailed, reason))
	default:
		return err // transient: retried by the consumer
	}
}
