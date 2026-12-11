package handler

import (
	"context"
	"errors"
	"log"

	"github.com/ayushdevani/forgecart/pkg/kafka"
	"github.com/ayushdevani/forgecart/services/order-service/service"
)

// HandleEvent drives the order state machine from inventory and payment events:
//
//	inventory.reservation_failed -> cancelled
//	payment.completed            -> confirmed
//	payment.failed               -> cancelled
//
// Redelivered events are harmless: a transition that already happened is a
// no-op and an impossible one is logged and dropped.
func (h *OrderHandler) HandleEvent(ctx context.Context, event kafka.Event) error {
	switch event.Type {
	case kafka.InventoryReservationFailed:
		var e kafka.InventoryEvent
		if err := event.Decode(&e); err != nil {
			return nil // malformed: nothing to retry
		}
		return h.transition(ctx, e.OrderID, service.StatusCancelled, "out of stock: "+e.Reason)

	case kafka.PaymentCompleted:
		var e kafka.PaymentEvent
		if err := event.Decode(&e); err != nil {
			return nil
		}
		return h.transition(ctx, e.OrderID, service.StatusConfirmed, "")

	case kafka.PaymentFailed:
		var e kafka.PaymentEvent
		if err := event.Decode(&e); err != nil {
			return nil
		}
		return h.transition(ctx, e.OrderID, service.StatusCancelled, "payment failed")
	}
	return nil
}

func (h *OrderHandler) transition(ctx context.Context, orderID, to, reason string) error {
	_, changed, err := h.svc.Transition(ctx, orderID, to, reason)
	switch {
	case err == nil:
		if changed {
			log.Printf("Order %s -> %s %s", orderID, to, reason)
		}
		return nil
	case errors.Is(err, service.ErrInvalidTransition), errors.Is(err, service.ErrOrderNotFound):
		if to == service.StatusConfirmed {
			log.Printf("WARNING: payment completed for order %s that cannot be confirmed (%v); refund required", orderID, err)
		} else {
			log.Printf("Ignoring %s for order %s: %v", to, orderID, err)
		}
		return nil
	default:
		return err // e.g. concurrent update or database error: retried by the consumer
	}
}
