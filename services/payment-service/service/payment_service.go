package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/ayushdevani/forgecart/pkg/kafka"
	"github.com/ayushdevani/forgecart/pkg/outbox"
	"github.com/ayushdevani/forgecart/services/payment-service/repository"
)

var (
	ErrPaymentNotFound   = errors.New("payment not found")
	ErrInvalidInput      = errors.New("invalid input")
	ErrInvalidTransition = errors.New("invalid payment status transition")
	ErrConcurrentUpdate  = errors.New("payment was modified concurrently, retry")
)

const (
	StatusPending   = "pending"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
)

// ValidateTransition checks a payment status change. Only pending payments
// can be completed or failed; repeating the current status is allowed (no-op).
func ValidateTransition(from, to string) error {
	if to != StatusCompleted && to != StatusFailed {
		return fmt.Errorf("%w: status must be %q or %q", ErrInvalidInput, StatusCompleted, StatusFailed)
	}
	if from == to || from == StatusPending {
		return nil
	}
	return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, from, to)
}

type PaymentService struct {
	repo *repository.PaymentRepository
}

func NewPaymentService(repo *repository.PaymentRepository) *PaymentService {
	return &PaymentService{repo: repo}
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return ErrPaymentNotFound
	case errors.Is(err, repository.ErrStatusConflict):
		return ErrConcurrentUpdate
	}
	return err
}

// Create returns the order's payment, creating a pending one for amount if needed.
func (s *PaymentService) Create(ctx context.Context, orderID, userID string, amount float64) (*repository.Payment, error) {
	p, err := s.repo.CreateIfAbsent(ctx, orderID, userID, amount)
	return p, mapErr(err)
}

func (s *PaymentService) GetByOrderID(ctx context.Context, orderID string) (*repository.Payment, error) {
	p, err := s.repo.GetByOrderID(ctx, orderID)
	return p, mapErr(err)
}

func (s *PaymentService) GetByID(ctx context.Context, id string) (*repository.Payment, error) {
	p, err := s.repo.GetByID(ctx, id)
	return p, mapErr(err)
}

// SetStatus settles a payment and emits payment.completed or payment.failed
// (via the outbox, atomically with the status change).
func (s *PaymentService) SetStatus(ctx context.Context, p *repository.Payment, status string) error {
	eventType := kafka.PaymentCompleted
	if status == StatusFailed {
		eventType = kafka.PaymentFailed
	}
	event := outbox.Message{
		Topic: kafka.TopicPayments,
		Key:   p.OrderID,
		Type:  eventType,
		Data: kafka.PaymentEvent{
			PaymentID: p.ID, OrderID: p.OrderID, UserID: p.UserID, Amount: p.Amount, Status: status,
		},
	}
	if err := s.repo.UpdateStatus(ctx, p.ID, p.Status, status, event); err != nil {
		return mapErr(err)
	}
	p.Status = status
	return nil
}
