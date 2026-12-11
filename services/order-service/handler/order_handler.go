package handler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/kafka"
	"github.com/ayushdevani/forgecart/services/order-service/repository"
	"github.com/ayushdevani/forgecart/services/order-service/service"
)

type OrderHandler struct {
	gen.UnimplementedOrderServiceServer
	svc             *service.OrderService
	conns           []*grpc.ClientConn
	cartClient      gen.CartServiceClient
	userClient      gen.UserServiceClient
	inventoryClient gen.InventoryServiceClient
	paymentClient   gen.PaymentServiceClient
	productClient   gen.ProductServiceClient
	producer        *kafka.Producer
}

type ServiceAddresses struct {
	Cart      string
	User      string
	Inventory string
	Payment   string
	Product   string
}

func NewOrderHandler(svc *service.OrderService, addrs ServiceAddresses, producer *kafka.Producer) (*OrderHandler, error) {
	h := &OrderHandler{svc: svc, producer: producer}
	dial := func(addr string) (*grpc.ClientConn, error) {
		conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err == nil {
			h.conns = append(h.conns, conn)
		}
		return conn, err
	}
	for _, c := range []struct {
		addr string
		set  func(*grpc.ClientConn)
	}{
		{addrs.Cart, func(c *grpc.ClientConn) { h.cartClient = gen.NewCartServiceClient(c) }},
		{addrs.User, func(c *grpc.ClientConn) { h.userClient = gen.NewUserServiceClient(c) }},
		{addrs.Inventory, func(c *grpc.ClientConn) { h.inventoryClient = gen.NewInventoryServiceClient(c) }},
		{addrs.Payment, func(c *grpc.ClientConn) { h.paymentClient = gen.NewPaymentServiceClient(c) }},
		{addrs.Product, func(c *grpc.ClientConn) { h.productClient = gen.NewProductServiceClient(c) }},
	} {
		conn, err := dial(c.addr)
		if err != nil {
			h.Close()
			return nil, err
		}
		c.set(conn)
	}
	return h, nil
}

func (h *OrderHandler) Close() error {
	for _, c := range h.conns {
		c.Close()
	}
	return nil
}

func toStatus(err error) error {
	if _, ok := status.FromError(err); ok && status.Code(err) != codes.Unknown {
		return err // already a gRPC status (e.g. from a downstream call)
	}
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, service.ErrOrderNotFound):
		return status.Error(codes.NotFound, "order not found")
	case errors.Is(err, service.ErrInvalidTransition):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, service.ErrConcurrentUpdate):
		return status.Error(codes.Aborted, err.Error())
	default:
		log.Printf("internal error: %v", err)
		return status.Error(codes.Internal, "internal error")
	}
}

func (h *OrderHandler) getUserEmail(ctx context.Context, userID string) string {
	user, err := h.userClient.GetUser(ctx, &gen.GetUserRequest{Id: userID})
	if err != nil {
		log.Printf("Failed to fetch user email: %v", err)
		return ""
	}
	return user.Email
}

func (h *OrderHandler) publish(eventType string, order *repository.Order) {
	if h.producer == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := h.producer.Publish(ctx, eventType, map[string]interface{}{
			"order_id": order.ID,
			"user_id":  order.UserID,
			"email":    h.getUserEmail(ctx, order.UserID),
			"status":   order.Status,
			"total":    order.TotalAmount,
		})
		if err != nil {
			log.Printf("Failed to publish %s for order %s: %v", eventType, order.ID, err)
		}
	}()
}

// priceItems re-reads every cart line from the product service so that the
// order uses authoritative names and prices and rejects unavailable products.
func (h *OrderHandler) priceItems(ctx context.Context, cart *gen.Cart) ([]repository.OrderItem, error) {
	items := make([]repository.OrderItem, 0, len(cart.Items))
	for _, ci := range cart.Items {
		p, err := h.productClient.GetProduct(ctx, &gen.GetProductRequest{Id: ci.ProductId})
		if status.Code(err) == codes.NotFound || (err == nil && !p.IsActive) {
			return nil, status.Errorf(codes.FailedPrecondition, "product %s is no longer available; remove it from your cart", ci.ProductId)
		}
		if err != nil {
			return nil, status.Errorf(codes.Unavailable, "product service unavailable: %v", status.Convert(err).Message())
		}
		items = append(items, repository.OrderItem{
			ProductID:   p.Id,
			ProductName: p.Name,
			Price:       p.Price,
			Quantity:    ci.Quantity,
		})
	}
	return items, nil
}

// reserveInventory reserves every line. On any failure it releases whatever
// was reserved for this order (release is idempotent) and returns the reason.
func (h *OrderHandler) reserveInventory(ctx context.Context, orderID string, items []repository.OrderItem) error {
	for _, item := range items {
		resp, err := h.inventoryClient.ReserveStock(ctx, &gen.ReserveStockRequest{
			OrderId:   orderID,
			ProductId: item.ProductID,
			Quantity:  item.Quantity,
		})
		if err == nil && !resp.Success {
			err = fmt.Errorf("%s for %q", resp.Message, item.ProductName)
		}
		if err != nil {
			h.releaseInventory(context.WithoutCancel(ctx), orderID, items)
			return err
		}
	}
	return nil
}

func (h *OrderHandler) releaseInventory(ctx context.Context, orderID string, items []repository.OrderItem) {
	for _, item := range items {
		if _, err := h.inventoryClient.ReleaseStock(ctx, &gen.ReleaseStockRequest{OrderId: orderID, ProductId: item.ProductID}); err != nil {
			log.Printf("Failed to release stock for order %s product %s: %v", orderID, item.ProductID, err)
		}
	}
}

func (h *OrderHandler) commitInventory(ctx context.Context, orderID string, items []repository.OrderItem) {
	for _, item := range items {
		if _, err := h.inventoryClient.CommitStock(ctx, &gen.CommitStockRequest{OrderId: orderID, ProductId: item.ProductID}); err != nil {
			log.Printf("Failed to commit stock for order %s product %s: %v", orderID, item.ProductID, err)
		}
	}
}

func (h *OrderHandler) CreateOrder(ctx context.Context, req *gen.CreateOrderRequest) (*gen.Order, error) {
	if req.UserId == "" {
		return nil, status.Error(codes.InvalidArgument, "user_id is required")
	}
	cart, err := h.cartClient.GetCart(ctx, &gen.GetCartRequest{UserId: req.UserId})
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "failed to fetch cart: %s", status.Convert(err).Message())
	}
	if len(cart.Items) == 0 {
		return nil, status.Error(codes.InvalidArgument, "cart is empty")
	}

	items, err := h.priceItems(ctx, cart)
	if err != nil {
		return nil, err
	}

	order, err := h.svc.Create(ctx, req.UserId, req.ShippingAddress, items)
	if err != nil {
		return nil, toStatus(err)
	}

	if err := h.reserveInventory(ctx, order.ID, items); err != nil {
		if _, _, cerr := h.svc.UpdateStatus(context.WithoutCancel(ctx), order.ID, service.StatusCancelled); cerr != nil {
			log.Printf("Failed to cancel order %s after reservation failure: %v", order.ID, cerr)
		}
		return nil, status.Errorf(codes.FailedPrecondition, "failed to reserve inventory: %s", status.Convert(err).Message())
	}

	if _, err := h.cartClient.ClearCart(ctx, &gen.ClearCartRequest{UserId: req.UserId}); err != nil {
		log.Printf("Failed to clear cart for user %s: %v", req.UserId, err)
	}

	// Create the pending payment in the background; CreatePayment is idempotent.
	go func() {
		pctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := h.paymentClient.CreatePayment(pctx, &gen.CreatePaymentRequest{OrderId: order.ID, UserId: order.UserID}); err != nil {
			log.Printf("Failed to create payment for order %s: %v", order.ID, err)
		}
	}()

	h.publish("order.created", order)
	return toProtoOrder(order), nil
}

func (h *OrderHandler) GetOrder(ctx context.Context, req *gen.GetOrderRequest) (*gen.Order, error) {
	order, err := h.svc.GetByID(ctx, req.Id)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProtoOrder(order), nil
}

func (h *OrderHandler) ListOrders(ctx context.Context, req *gen.ListOrdersRequest) (*gen.OrderList, error) {
	orders, total, err := h.svc.ListByUserID(ctx, req.UserId, req.Page, req.Limit)
	if err != nil {
		return nil, toStatus(err)
	}
	protoOrders := make([]*gen.Order, 0, len(orders))
	for _, o := range orders {
		protoOrders = append(protoOrders, toProtoOrder(o))
	}
	return &gen.OrderList{Orders: protoOrders, Total: total}, nil
}

func (h *OrderHandler) UpdateOrderStatus(ctx context.Context, req *gen.UpdateOrderStatusRequest) (*gen.Order, error) {
	order, changed, err := h.svc.UpdateStatus(ctx, req.Id, req.Status)
	if err != nil {
		return nil, toStatus(err)
	}
	if !changed {
		return toProtoOrder(order), nil
	}

	switch order.Status {
	case service.StatusCancelled:
		h.releaseInventory(context.WithoutCancel(ctx), order.ID, order.Items)
	case service.StatusShipped:
		h.commitInventory(context.WithoutCancel(ctx), order.ID, order.Items)
	}

	h.publish("order.status.updated", order)
	return toProtoOrder(order), nil
}

func toProtoOrder(o *repository.Order) *gen.Order {
	items := make([]*gen.OrderItem, 0, len(o.Items))
	for _, item := range o.Items {
		items = append(items, &gen.OrderItem{
			ProductId: item.ProductID,
			Name:      item.ProductName,
			Price:     item.Price,
			Quantity:  item.Quantity,
		})
	}
	return &gen.Order{
		Id:              o.ID,
		UserId:          o.UserID,
		Status:          o.Status,
		Total:           o.TotalAmount,
		Items:           items,
		CreatedAt:       o.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		ShippingAddress: o.ShippingAddress,
	}
}
