package handler

import (
	"context"
	"errors"
	"log"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/grpcclient"
	"github.com/ayushdevani/forgecart/services/payment-service/repository"
	"github.com/ayushdevani/forgecart/services/payment-service/service"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type PaymentHandler struct {
	gen.UnimplementedPaymentServiceServer
	svc         *service.PaymentService
	orderConn   *grpc.ClientConn
	orderClient gen.OrderServiceClient
}

type ServiceAddresses struct {
	Order string
}

func NewPaymentHandler(svc *service.PaymentService, addrs ServiceAddresses) (*PaymentHandler, error) {
	orderConn, err := grpcclient.New(addrs.Order)
	if err != nil {
		return nil, err
	}
	return &PaymentHandler{
		svc:         svc,
		orderConn:   orderConn,
		orderClient: gen.NewOrderServiceClient(orderConn),
	}, nil
}

func (h *PaymentHandler) Close() error {
	return h.orderConn.Close()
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

// CreatePayment returns the order's pending payment. Payments are created by
// the checkout saga once the order's stock is reserved (inventory.reserved),
// so before that this returns FailedPrecondition ("not ready yet"). The order
// must exist, belong to the caller and not be cancelled; the amount is always
// the order total (any client-supplied amount is ignored).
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

	payment, err := h.svc.GetByOrderID(ctx, order.Id)
	if errors.Is(err, service.ErrPaymentNotFound) {
		return nil, status.Error(codes.FailedPrecondition, "payment not ready yet: stock is being reserved, retry shortly")
	}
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

// UpdatePaymentStatus settles a pending payment. The resulting
// payment.completed / payment.failed event (written atomically through the
// outbox) makes order-service confirm or cancel the order, and a cancellation
// makes inventory-service release the stock.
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
		// Only a pending order can be confirmed; refuse to take money otherwise.
		order, err := h.orderClient.GetOrder(ctx, &gen.GetOrderRequest{Id: payment.OrderID})
		if err != nil {
			return nil, status.Errorf(codes.Unavailable, "order service unavailable: %s", status.Convert(err).Message())
		}
		if order.Status != "pending" {
			return nil, status.Errorf(codes.FailedPrecondition, "order cannot be confirmed: it is %s", order.Status)
		}
	}

	if err := h.svc.SetStatus(ctx, payment, req.Status); err != nil {
		return nil, toStatus(err)
	}
	return toProto(payment), nil
}
