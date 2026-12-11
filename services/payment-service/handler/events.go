package handler

import (
	"context"
	"log"

	"github.com/ayushdevani/forgecart/pkg/kafka"
)

// HandleEvent creates the pending payment once the order's stock is reserved
// (inventory.reserved). Creation is idempotent (one payment per order), so
// redelivered events are harmless.
func (h *PaymentHandler) HandleEvent(ctx context.Context, event kafka.Event) error {
	if event.Type != kafka.InventoryReserved {
		return nil
	}
	var e kafka.InventoryEvent
	if err := event.Decode(&e); err != nil || e.OrderID == "" {
		log.Printf("Skipping malformed %s event", event.Type)
		return nil
	}
	p, err := h.svc.Create(ctx, e.OrderID, e.UserID, e.Total)
	if err != nil {
		return err
	}
	log.Printf("Payment %s pending for order %s (%.2f)", p.ID, e.OrderID, p.Amount)
	return nil
}
