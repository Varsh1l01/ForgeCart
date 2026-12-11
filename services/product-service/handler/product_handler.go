package handler

import (
	"context"
	"errors"
	"log"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/services/product-service/repository"
	"github.com/ayushdevani/forgecart/services/product-service/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ProductHandler struct {
	gen.UnimplementedProductServiceServer
	svc *service.ProductService
}

func NewProductHandler(svc *service.ProductService) *ProductHandler {
	return &ProductHandler{svc: svc}
}

func toStatus(err error) error {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, service.ErrProductNotFound):
		return status.Error(codes.NotFound, "product not found")
	default:
		log.Printf("internal error: %v", err)
		return status.Error(codes.Internal, "internal error")
	}
}

func (h *ProductHandler) CreateProduct(ctx context.Context, req *gen.CreateProductRequest) (*gen.Product, error) {
	product, err := h.svc.Create(ctx, req.Name, req.Description, req.Price, req.ImageUrl, req.Stock)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProtoProduct(product), nil
}

func (h *ProductHandler) GetProduct(ctx context.Context, req *gen.GetProductRequest) (*gen.Product, error) {
	product, err := h.svc.GetByID(ctx, req.Id)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProtoProduct(product), nil
}

func (h *ProductHandler) ListProducts(ctx context.Context, req *gen.ListProductsRequest) (*gen.ProductList, error) {
	products, total, err := h.svc.List(ctx, req.Page, req.Limit)
	if err != nil {
		return nil, toStatus(err)
	}
	protoProducts := make([]*gen.Product, 0, len(products))
	for _, p := range products {
		protoProducts = append(protoProducts, toProtoProduct(p))
	}
	return &gen.ProductList{Products: protoProducts, Total: total}, nil
}

func (h *ProductHandler) UpdateProduct(ctx context.Context, req *gen.UpdateProductRequest) (*gen.Product, error) {
	product, err := h.svc.Update(ctx, req.Id, req.Name, req.Description, req.Price, req.ImageUrl, req.Stock, req.IsActive)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProtoProduct(product), nil
}

func (h *ProductHandler) DeleteProduct(ctx context.Context, req *gen.DeleteProductRequest) (*gen.DeleteProductResponse, error) {
	if err := h.svc.Delete(ctx, req.Id); err != nil {
		return nil, toStatus(err)
	}
	return &gen.DeleteProductResponse{Success: true}, nil
}

func toProtoProduct(p *repository.Product) *gen.Product {
	return &gen.Product{
		Id:          p.ID,
		Name:        p.Name,
		Description: p.Description,
		Price:       p.Price,
		ImageUrl:    p.ImageURL,
		Stock:       p.Stock,
		IsActive:    p.IsActive,
		CreatedAt:   p.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
}
