package handler

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/kafka"
	"github.com/ayushdevani/forgecart/services/payment-service/repository"
	"github.com/ayushdevani/forgecart/services/payment-service/service"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

type PaymentHandler struct {
	gen.UnimplementedPaymentServiceServer
	svc         *service.PaymentService
	producer    *kafka.Producer
	userConn    *grpc.ClientConn
	userClient  gen.UserServiceClient
	orderConn   *grpc.ClientConn
	orderClient gen.OrderServiceClient
}

type ServiceAddresses struct {
	User  string
	Order string
}

func NewPaymentHandler(svc *service.PaymentService, addrs ServiceAddresses, producer *kafka.Producer) (*PaymentHandler, error) {
	userConn, err := grpc.NewClient(addrs.User, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	orderConn, err := grpc.NewClient(addrs.Order, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		userConn.Close()
		return nil, err
	}
	return &PaymentHandler{
		svc:         svc,
		producer:    producer,
		userConn:    userConn,
		userClient:  gen.NewUserServiceClient(userConn),
		orderConn:   orderConn,
		orderClient: gen.NewOrderServiceClient(orderConn),
	}, nil
}

func (h *PaymentHandler) Close() error {
	h.userConn.Close()
	h.orderConn.Close()
	return nil
}

func toStatus(err error) error {
	if s, ok := status.FromError(err); ok && s.Code() != codes.Unknown {
		return err
	}
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, service.ErrPaymentNotFound):
		return status.Error(codes.NotFound, "payment not found")
	case errors.Is(err, service.ErrInvalidTransition):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, service.ErrConcurrentUpdate):
		return status.Error(codes.Aborted, err.Error())
	default:
		log.Printf("internal error: %v", err)
		return status.Error(codes.Internal, "internal error")
	}
}

func toProto(p *repository.Payment) *gen.Payment {
	return &gen.Payment{
		Id:        p.ID,
		OrderId:   p.OrderID,
		UserId:    p.UserID,
		Amount:    p.Amount,
		Status:    p.Status,
		CreatedAt: p.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
}

func (h *PaymentHandler) publish(eventType string, p *repository.Payment) {
	if h.producer == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		email := ""
		if user, err := h.userClient.GetUser(ctx, &gen.GetUserRequest{Id: p.UserID}); err == nil {
			email = user.Email
		} else {
			log.Printf("Failed to fetch user email: %v", err)
		}
		if err := h.producer.Publish(ctx, eventType, map[string]interface{}{
			"payment_id": p.ID,
			"order_id":   p.OrderID,
			"user_id":    p.UserID,
			"email":      email,
			"amount":     p.Amount,
			"status":     p.Status,
		}); err != nil {
			log.Printf("Failed to publish %s for payment %s: %v", eventType, p.ID, err)
		}
	}()
}

// CreatePayment returns the order's payment, creating a pending one if needed.
// The order must exist, belong to the caller and not be cancelled; the amount
// is always the order total (the request amount is ignored).
func (h *PaymentHandler) CreatePayment(ctx context.Context, req *gen.CreatePaymentRequest) (*gen.Payment, error) {
	if req.OrderId == "" || req.UserId == "" {
		return nil, status.Error(codes.InvalidArgument, "order_id and user_id are required")
	}
	order, err := h.orderClient.GetOrder(ctx, &gen.GetOrderRequest{Id: req.OrderId})
	if status.Code(err) == codes.NotFound || (err == nil && order.UserId != req.UserId) {
		return nil, status.Error(codes.NotFound, "order not found")
	}
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "order service unavailable: %s", status.Convert(err).Message())
	}
	if order.Status == "cancelled" {
		return nil, status.Error(codes.FailedPrecondition, "order is cancelled")
	}

	payment, err := h.svc.Create(ctx, order.Id, order.UserId, order.Total)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProto(payment), nil
}

func (h *PaymentHandler) GetPayment(ctx context.Context, req *gen.GetPaymentRequest) (*gen.Payment, error) {
	payment, err := h.svc.GetByOrderID(ctx, req.OrderId)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProto(payment), nil
}

// UpdatePaymentStatus moves a pending payment to completed (which confirms the
// order) or failed (which cancels the order and releases its stock).
func (h *PaymentHandler) UpdatePaymentStatus(ctx context.Context, req *gen.UpdatePaymentStatusRequest) (*gen.Payment, error) {
	payment, err := h.svc.GetByID(ctx, req.Id)
	if err != nil {
		return nil, toStatus(err)
	}
	if err := service.ValidateTransition(payment.Status, req.Status); err != nil {
		return nil, toStatus(err)
	}
	if payment.Status == req.Status {
		return toProto(payment), nil
	}

	if req.Status == service.StatusCompleted {
		// Confirm the order first: if it can no longer be confirmed (e.g. it was
		// cancelled) the payment must not be marked completed.
		if _, err := h.orderClient.UpdateOrderStatus(ctx, &gen.UpdateOrderStatusRequest{Id: payment.OrderID, Status: "confirmed"}); err != nil {
			st := status.Convert(err)
			if st.Code() == codes.FailedPrecondition {
				return nil, status.Errorf(codes.FailedPrecondition, "order cannot be confirmed: %s", st.Message())
			}
			return nil, status.Errorf(codes.Unavailable, "order service unavailable: %s", st.Message())
		}
	}

	if err := h.svc.SetStatus(ctx, payment, req.Status); err != nil {
		return nil, toStatus(err)
	}

	if req.Status == service.StatusFailed {
		if _, err := h.orderClient.UpdateOrderStatus(ctx, &gen.UpdateOrderStatusRequest{Id: payment.OrderID, Status: "cancelled"}); err != nil {
			log.Printf("Failed to cancel order %s after payment failure: %v", payment.OrderID, err)
		}
		h.publish("payment.failed", payment)
	} else {
		h.publish("payment.completed", payment)
	}
	return toProto(payment), nil
}
