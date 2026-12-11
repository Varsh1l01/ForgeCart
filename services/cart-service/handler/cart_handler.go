package handler

import (
	"context"
	"errors"
	"log"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/services/cart-service/repository"
	"github.com/ayushdevani/forgecart/services/cart-service/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type CartHandler struct {
	gen.UnimplementedCartServiceServer
	svc *service.CartService
}

func NewCartHandler(svc *service.CartService) *CartHandler {
	return &CartHandler{svc: svc}
}

func toStatus(err error) error {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, service.ErrProductNotFound):
		return status.Error(codes.NotFound, "product not found")
	case errors.Is(err, service.ErrProductUnavailable):
		return status.Error(codes.FailedPrecondition, "product is not available")
	case errors.Is(err, service.ErrProductServiceError):
		log.Printf("product service error: %v", err)
		return status.Error(codes.Unavailable, "product service unavailable")
	default:
		log.Printf("internal error: %v", err)
		return status.Error(codes.Internal, "internal error")
	}
}

func (h *CartHandler) GetCart(ctx context.Context, req *gen.GetCartRequest) (*gen.Cart, error) {
	cart, err := h.svc.GetCart(ctx, req.UserId)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProtoCart(cart), nil
}

func (h *CartHandler) AddItem(ctx context.Context, req *gen.AddItemRequest) (*gen.Cart, error) {
	cart, err := h.svc.AddItem(ctx, req.UserId, req.ProductId, req.Quantity)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProtoCart(cart), nil
}

func (h *CartHandler) RemoveItem(ctx context.Context, req *gen.RemoveItemRequest) (*gen.Cart, error) {
	cart, err := h.svc.RemoveItem(ctx, req.UserId, req.ProductId)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProtoCart(cart), nil
}

func (h *CartHandler) ClearCart(ctx context.Context, req *gen.ClearCartRequest) (*gen.ClearCartResponse, error) {
	if err := h.svc.ClearCart(ctx, req.UserId); err != nil {
		return nil, toStatus(err)
	}
	return &gen.ClearCartResponse{Success: true}, nil
}

func toProtoCart(c *repository.Cart) *gen.Cart {
	items := make([]*gen.CartItem, 0, len(c.Items))
	for _, item := range c.Items {
		items = append(items, &gen.CartItem{
			ProductId: item.ProductID,
			Name:      item.Name,
			Price:     item.Price,
			Quantity:  item.Quantity,
			ImageUrl:  item.ImageURL,
		})
	}
	return &gen.Cart{UserId: c.UserID, Items: items, Total: c.Total}
}
