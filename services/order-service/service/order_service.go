package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/ayushdevani/forgecart/pkg/kafka"
	"github.com/ayushdevani/forgecart/pkg/outbox"
	"github.com/ayushdevani/forgecart/services/order-service/repository"
)

var (
	ErrOrderNotFound     = errors.New("order not found")
	ErrInvalidInput      = errors.New("invalid input")
	ErrInvalidTransition = errors.New("invalid status transition")
	ErrConcurrentUpdate  = errors.New("order was modified concurrently, retry")
)

// Order statuses.
const (
	StatusPending   = "pending"
	StatusConfirmed = "confirmed"
	StatusShipped   = "shipped"
	StatusDelivered = "delivered"
	StatusCancelled = "cancelled"
)

var transitions = map[string][]string{
	StatusPending:   {StatusConfirmed, StatusCancelled},
	StatusConfirmed: {StatusShipped, StatusCancelled},
	StatusShipped:   {StatusDelivered},
	StatusDelivered: {},
	StatusCancelled: {},
}

// IsValidStatus reports whether s is a known order status.
func IsValidStatus(s string) bool {
	_, ok := transitions[s]
	return ok
}

// CanTransition reports whether an order may move from one status to another.
func CanTransition(from, to string) bool {
	for _, next := range transitions[from] {
		if next == to {
			return true
		}
	}
	return false
}

const maxShippingAddressLen = 1000

type OrderService struct {
	repo *repository.OrderRepository
}

func NewOrderService(repo *repository.OrderRepository) *OrderService {
	return &OrderService{repo: repo}
}

func (s *OrderService) Create(ctx context.Context, userID, shippingAddress string, items []repository.OrderItem) (*repository.Order, error) {
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidInput)
	}
	if len(shippingAddress) > maxShippingAddressLen {
		return nil, fmt.Errorf("%w: shipping_address is too long", ErrInvalidInput)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: order has no items", ErrInvalidInput)
	}

	var total float64
	for _, item := range items {
		if item.Quantity <= 0 {
			return nil, fmt.Errorf("%w: invalid quantity for %s", ErrInvalidInput, item.ProductID)
		}
		total += item.Price * float64(item.Quantity)
	}

	order := &repository.Order{
		UserID:          userID,
		ShippingAddress: strings.TrimSpace(shippingAddress),
		TotalAmount:     math.Round(total*100) / 100,
		Items:           items,
	}
	if err := s.repo.Create(ctx, order, func(o *repository.Order) []outbox.Message {
		return []outbox.Message{orderEvent(kafka.OrderCreated, o, "")}
	}); err != nil {
		return nil, err
	}
	return order, nil
}

// orderEvent builds an event about an order, keyed by order ID.
func orderEvent(eventType string, o *repository.Order, reason string) outbox.Message {
	lines := make([]kafka.OrderLine, 0, len(o.Items))
	for _, it := range o.Items {
		lines = append(lines, kafka.OrderLine{ProductID: it.ProductID, Quantity: it.Quantity})
	}
	return outbox.Message{
		Topic: kafka.TopicOrders,
		Key:   o.ID,
		Type:  eventType,
		Data: kafka.OrderEvent{
			OrderID: o.ID, UserID: o.UserID, Status: o.Status, Total: o.TotalAmount, Items: lines, Reason: reason,
		},
	}
}

func (s *OrderService) GetByID(ctx context.Context, id string) (*repository.Order, error) {
	order, err := s.repo.GetByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrOrderNotFound
	}
	return order, err
}

func (s *OrderService) ListByUserID(ctx context.Context, userID string, page, limit int32) ([]*repository.Order, int32, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 10
	}
	return s.repo.ListByUserID(ctx, userID, page, limit)
}

// UpdateStatus validates and applies a status transition. It returns the
// updated order and the previous status. Setting the current status again is
// a no-op (changed=false).
func (s *OrderService) UpdateStatus(ctx context.Context, id, status string) (order *repository.Order, changed bool, err error) {
	return s.Transition(ctx, id, status, "")
}

// Transition is UpdateStatus with a reason that is included in the
// order.status.updated event (e.g. why an order was cancelled).
func (s *OrderService) Transition(ctx context.Context, id, status, reason string) (order *repository.Order, changed bool, err error) {
	if !IsValidStatus(status) {
		return nil, false, fmt.Errorf("%w: unknown status %q", ErrInvalidInput, status)
	}
	order, err = s.GetByID(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if order.Status == status {
		return order, false, nil
	}
	if !CanTransition(order.Status, status) {
		return nil, false, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, order.Status, status)
	}
	from := order.Status
	order.Status = status
	if err := s.repo.UpdateStatus(ctx, id, from, status, orderEvent(kafka.OrderStatusUpdated, order, reason)); err != nil {
		if errors.Is(err, repository.ErrStatusConflict) {
			return nil, false, ErrConcurrentUpdate
		}
		return nil, false, err
	}
	return order, true, nil
}
