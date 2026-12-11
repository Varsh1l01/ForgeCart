package kafka

import (
	"encoding/json"
	"time"
)

// Topics. Every event about an order is keyed by its order ID, so all events of
// one order land on the same partition and are consumed in order.
const (
	TopicUsers     = "user-events"
	TopicOrders    = "order-events"
	TopicInventory = "inventory-events"
	TopicPayments  = "payment-events"
)

// AllTopics lists every topic the platform uses.
var AllTopics = []string{TopicUsers, TopicOrders, TopicInventory, TopicPayments}

// Event types.
const (
	UserRegistered             = "user.registered"
	OrderCreated               = "order.created"
	OrderStatusUpdated         = "order.status.updated"
	InventoryReserved          = "inventory.reserved"
	InventoryReservationFailed = "inventory.reservation_failed"
	PaymentCompleted           = "payment.completed"
	PaymentFailed              = "payment.failed"
)

// Event is the envelope of every message.
type Event struct {
	Type      string      `json:"type"`
	Data      interface{} `json:"data"`
	Timestamp time.Time   `json:"timestamp"`
}

// Decode converts the event's data into dst.
func (e Event) Decode(dst interface{}) error {
	b, err := json.Marshal(e.Data)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

// UserEvent is the payload of user.registered.
type UserEvent struct {
	UserID    string `json:"user_id"`
	Email     string `json:"email"`
	FirstName string `json:"first_name"`
}

// OrderLine is one product and quantity of an order.
type OrderLine struct {
	ProductID string `json:"product_id"`
	Quantity  int32  `json:"quantity"`
}

// OrderEvent is the payload of order.created and order.status.updated.
type OrderEvent struct {
	OrderID string      `json:"order_id"`
	UserID  string      `json:"user_id"`
	Status  string      `json:"status"`
	Total   float64     `json:"total"`
	Items   []OrderLine `json:"items"`
	Reason  string      `json:"reason,omitempty"`
}

// InventoryEvent is the payload of inventory.reserved and inventory.reservation_failed.
type InventoryEvent struct {
	OrderID string  `json:"order_id"`
	UserID  string  `json:"user_id"`
	Total   float64 `json:"total"`
	Reason  string  `json:"reason,omitempty"`
}

// PaymentEvent is the payload of payment.completed and payment.failed.
type PaymentEvent struct {
	PaymentID string  `json:"payment_id"`
	OrderID   string  `json:"order_id"`
	UserID    string  `json:"user_id"`
	Amount    float64 `json:"amount"`
	Status    string  `json:"status"`
}
