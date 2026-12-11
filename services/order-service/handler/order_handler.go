package handler

import (
	"context"
	"errors"
	"log"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/grpcclient"
	"github.com/ayushdevani/forgecart/services/order-service/repository"
	"github.com/ayushdevani/forgecart/services/order-service/service"
)

// OrderHandler serves the order gRPC API. Checkout is synchronous only up to
// storing the order: stock reservation, payment creation and order
// confirmation/cancellation happen asynchronously through Kafka events
// (see events.go).
type OrderHandler struct {
	gen.UnimplementedOrderServiceServer
	svc             *service.OrderService
	conns           []*grpc.ClientConn
	cartClient      gen.CartServiceClient
	inventoryClient gen.InventoryServiceClient
	productClient   gen.ProductServiceClient
}

type ServiceAddresses struct {
	Cart      string
	Inventory string
	Product   string
}

func NewOrderHandler(svc *service.OrderService, addrs ServiceAddresses) (*OrderHandler, error) {
	h := &OrderHandler{svc: svc}
	for _, c := range []struct {
		addr string
		set  func(*grpc.ClientConn)
	}{
		{addrs.Cart, func(c *grpc.ClientConn) { h.cartClient = gen.NewCartServiceClient(c) }},
		{addrs.Inventory, func(c *grpc.ClientConn) { h.inventoryClient = gen.NewInventoryServiceClient(c) }},
		{addrs.Product, func(c *grpc.ClientConn) { h.productClient = gen.NewProductServiceClient(c) }},
	} {
		conn, err := grpcclient.New(c.addr)
		if err != nil {
			h.Close()
			return nil, err
		}
		h.conns = append(h.conns, conn)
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

// checkStock rejects the checkout early when stock is visibly insufficient.
// It is only a fast pre-check for a better error message: the authoritative,
// atomic reservation is made by inventory-service when it consumes
// order.created, and a failure there cancels the order.
func (h *OrderHandler) checkStock(ctx context.Context, items []repository.OrderItem) error {
	for _, it := range items {
		s, err := h.inventoryClient.GetStock(ctx, &gen.GetStockRequest{ProductId: it.ProductID})
		if status.Code(err) == codes.NotFound {
			return status.Errorf(codes.FailedPrecondition, "%q is not stocked", it.ProductName)
		}
		if err != nil {
			return status.Errorf(codes.Unavailable, "inventory service unavailable: %v", status.Convert(err).Message())
		}
		if s.Available < it.Quantity {
			return status.Errorf(codes.FailedPrecondition, "insufficient stock for %q: %d available", it.ProductName, s.Available)
		}
	}
	return nil
}

// CreateOrder stores a pending order from the user's cart and emits
// order.created (via the outbox, in the same transaction). The rest of the
// checkout is event-driven.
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
	if err := h.checkStock(ctx, items); err != nil {
		return nil, err
	}

	order, err := h.svc.Create(ctx, req.UserId, req.ShippingAddress, items)
	if err != nil {
		return nil, toStatus(err)
	}

	if _, err := h.cartClient.ClearCart(ctx, &gen.ClearCartRequest{UserId: req.UserId}); err != nil {
		log.Printf("Failed to clear cart for user %s: %v", req.UserId, err)
	}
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

// UpdateOrderStatus applies a status change. The order.status.updated event
// it emits makes inventory-service release (cancelled) or consume (shipped)
// the order's reserved stock.
func (h *OrderHandler) UpdateOrderStatus(ctx context.Context, req *gen.UpdateOrderStatusRequest) (*gen.Order, error) {
	order, _, err := h.svc.UpdateStatus(ctx, req.Id, req.Status)
	if err != nil {
		return nil, toStatus(err)
	}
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
