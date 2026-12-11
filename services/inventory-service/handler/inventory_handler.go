package handler

import (
	"context"
	"errors"
	"log"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/services/inventory-service/repository"
	"github.com/ayushdevani/forgecart/services/inventory-service/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type InventoryHandler struct {
	gen.UnimplementedInventoryServiceServer
	svc *service.InventoryService
}

func NewInventoryHandler(svc *service.InventoryService) *InventoryHandler {
	return &InventoryHandler{svc: svc}
}

func toStatus(err error) error {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, service.ErrStockNotFound):
		return status.Error(codes.NotFound, "stock not found")
	default:
		log.Printf("internal error: %v", err)
		return status.Error(codes.Internal, "internal error")
	}
}

func toProtoStock(s *repository.Stock) *gen.Stock {
	return &gen.Stock{ProductId: s.ProductID, Available: s.Available, Reserved: s.Reserved}
}

func (h *InventoryHandler) GetStock(ctx context.Context, req *gen.GetStockRequest) (*gen.Stock, error) {
	stock, err := h.svc.GetStock(ctx, req.ProductId)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProtoStock(stock), nil
}

func (h *InventoryHandler) UpdateStock(ctx context.Context, req *gen.UpdateStockRequest) (*gen.Stock, error) {
	stock, err := h.svc.UpdateStock(ctx, req.ProductId, req.Quantity)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProtoStock(stock), nil
}

// ReserveStock reports business failures (unknown product, not enough stock)
// as success=false so the caller can compensate; only system errors are RPC errors.
func (h *InventoryHandler) ReserveStock(ctx context.Context, req *gen.ReserveStockRequest) (*gen.ReserveStockResponse, error) {
	err := h.svc.Reserve(ctx, req.OrderId, req.ProductId, req.Quantity)
	switch {
	case err == nil:
		return &gen.ReserveStockResponse{Success: true, Message: "stock reserved"}, nil
	case errors.Is(err, service.ErrInsufficientStock):
		return &gen.ReserveStockResponse{Success: false, Message: "insufficient stock"}, nil
	case errors.Is(err, service.ErrStockNotFound):
		return &gen.ReserveStockResponse{Success: false, Message: "product is not stocked"}, nil
	default:
		return nil, toStatus(err)
	}
}

func (h *InventoryHandler) ReleaseStock(ctx context.Context, req *gen.ReleaseStockRequest) (*gen.ReleaseStockResponse, error) {
	if err := h.svc.Release(ctx, req.OrderId, req.ProductId); err != nil {
		return nil, toStatus(err)
	}
	return &gen.ReleaseStockResponse{Success: true}, nil
}

func (h *InventoryHandler) CommitStock(ctx context.Context, req *gen.CommitStockRequest) (*gen.CommitStockResponse, error) {
	if err := h.svc.Commit(ctx, req.OrderId, req.ProductId); err != nil {
		return nil, toStatus(err)
	}
	return &gen.CommitStockResponse{Success: true}, nil
}
