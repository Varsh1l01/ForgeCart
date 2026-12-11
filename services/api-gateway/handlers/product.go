package handlers

import (
	"context"
	"log"
	"net/http"
	"sync"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/go-chi/chi/v5"
)

// CreateProductRequest represents a product creation payload
type CreateProductRequest struct {
	Name        string  `json:"name" example:"Wireless Mouse"`
	Description string  `json:"description" example:"Ergonomic wireless mouse with USB receiver"`
	Price       float64 `json:"price" example:"29.99"`
	ImageURL    string  `json:"image_url" example:"https://example.com/mouse.jpg"`
	Stock       int32   `json:"stock" example:"100"`
}

// UpdateProductRequest is a partial update: omitted fields keep their value.
type UpdateProductRequest struct {
	Name        *string  `json:"name,omitempty" example:"Wireless Mouse v2"`
	Description *string  `json:"description,omitempty" example:"Now with Bluetooth"`
	Price       *float64 `json:"price,omitempty" example:"34.99"`
	ImageURL    *string  `json:"image_url,omitempty" example:"https://example.com/mouse2.jpg"`
	Stock       *int32   `json:"stock,omitempty" example:"50"`
	IsActive    *bool    `json:"is_active,omitempty" example:"true"`
}

// withLiveStock replaces each product's stock with the inventory's available
// quantity (the authoritative figure). On inventory errors the catalogue value is kept.
func withLiveStock(ctx context.Context, inv gen.InventoryServiceClient, products ...*gen.Product) {
	var wg sync.WaitGroup
	for _, p := range products {
		wg.Add(1)
		go func(p *gen.Product) {
			defer wg.Done()
			if s, err := inv.GetStock(ctx, &gen.GetStockRequest{ProductId: p.Id}); err == nil {
				p.Stock = s.Available
			}
		}(p)
	}
	wg.Wait()
}

// CreateProduct godoc
// @Summary      Create a new product
// @Description  Creates a product and initialises its inventory with the given stock (Admin only)
// @Tags         product-service
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body CreateProductRequest true "Product data"
// @Success      201  {object}  ProductDoc
// @Failure      400  {object}  ErrorResponse "invalid input"
// @Failure      401  {object}  ErrorResponse
// @Failure      403  {object}  ErrorResponse "admin access required"
// @Router       /api/products [post]
func CreateProduct(products gen.ProductServiceClient, inventory gen.InventoryServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req CreateProductRequest
		if !decodeJSON(w, r, &req, false) {
			return
		}
		product, err := products.CreateProduct(r.Context(), &gen.CreateProductRequest{
			Name:        req.Name,
			Description: req.Description,
			Price:       req.Price,
			ImageUrl:    req.ImageURL,
			Stock:       req.Stock,
		})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		if _, err := inventory.UpdateStock(r.Context(), &gen.UpdateStockRequest{ProductId: product.Id, Quantity: req.Stock}); err != nil {
			// Roll back so that no unsellable product is left in the catalogue.
			if _, derr := products.DeleteProduct(context.WithoutCancel(r.Context()), &gen.DeleteProductRequest{Id: product.Id}); derr != nil {
				log.Printf("rollback of product %s failed: %v", product.Id, derr)
			}
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusCreated, product)
	}
}

// ListProducts godoc
// @Summary      List all products
// @Description  Retrieves a paginated list of active products, newest first. Stock is the live available quantity.
// @Tags         product-service
// @Produce      json
// @Param        page   query  int  false  "Page number"  default(1)
// @Param        limit  query  int  false  "Items per page (max 100)"  default(10)
// @Success      200  {object}  ProductListDoc
// @Failure      500  {object}  ErrorResponse
// @Router       /api/products [get]
func ListProducts(products gen.ProductServiceClient, inventory gen.InventoryServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, limit := pagination(r)
		resp, err := products.ListProducts(r.Context(), &gen.ListProductsRequest{Page: page, Limit: limit})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		withLiveStock(r.Context(), inventory, resp.Products...)
		writeProto(w, http.StatusOK, resp)
	}
}

// GetProduct godoc
// @Summary      Get a product by ID
// @Description  Retrieves an active product by its ID. Stock is the live available quantity.
// @Tags         product-service
// @Produce      json
// @Param        id   path  string  true  "Product ID"
// @Success      200  {object}  ProductDoc
// @Failure      404  {object}  ErrorResponse "product not found"
// @Router       /api/products/{id} [get]
func GetProduct(products gen.ProductServiceClient, inventory gen.InventoryServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := products.GetProduct(r.Context(), &gen.GetProductRequest{Id: chi.URLParam(r, "id")})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		if !resp.IsActive {
			writeError(w, http.StatusNotFound, "product not found")
			return
		}
		withLiveStock(r.Context(), inventory, resp)
		writeProto(w, http.StatusOK, resp)
	}
}

// UpdateProduct godoc
// @Summary      Update a product
// @Description  Partially updates a product; omitted fields are unchanged. If stock is given, the available inventory is set to it (Admin only)
// @Tags         product-service
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id       path  string                true  "Product ID"
// @Param        request  body  UpdateProductRequest  true  "Fields to change"
// @Success      200  {object}  ProductDoc
// @Failure      400  {object}  ErrorResponse
// @Failure      403  {object}  ErrorResponse
// @Failure      404  {object}  ErrorResponse
// @Router       /api/products/{id} [put]
func UpdateProduct(products gen.ProductServiceClient, inventory gen.InventoryServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req UpdateProductRequest
		if !decodeJSON(w, r, &req, false) {
			return
		}
		current, err := products.GetProduct(r.Context(), &gen.GetProductRequest{Id: chi.URLParam(r, "id")})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		upd := &gen.UpdateProductRequest{
			Id: current.Id, Name: current.Name, Description: current.Description, Price: current.Price,
			ImageUrl: current.ImageUrl, Stock: current.Stock, IsActive: current.IsActive,
		}
		if req.Name != nil {
			upd.Name = *req.Name
		}
		if req.Description != nil {
			upd.Description = *req.Description
		}
		if req.Price != nil {
			upd.Price = *req.Price
		}
		if req.ImageURL != nil {
			upd.ImageUrl = *req.ImageURL
		}
		if req.Stock != nil {
			upd.Stock = *req.Stock
		}
		if req.IsActive != nil {
			upd.IsActive = *req.IsActive
		}
		product, err := products.UpdateProduct(r.Context(), upd)
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		if req.Stock != nil {
			if _, err := inventory.UpdateStock(r.Context(), &gen.UpdateStockRequest{ProductId: product.Id, Quantity: *req.Stock}); err != nil {
				writeGRPCError(w, err)
				return
			}
		}
		withLiveStock(r.Context(), inventory, product)
		writeProto(w, http.StatusOK, product)
	}
}

// DeleteProduct godoc
// @Summary      Delete a product
// @Description  Soft-deletes a product: it disappears from the catalogue and can no longer be bought; past orders are unaffected (Admin only)
// @Tags         product-service
// @Produce      json
// @Security     BearerAuth
// @Param        id   path  string  true  "Product ID"
// @Success      200  {object}  SuccessDoc
// @Failure      403  {object}  ErrorResponse
// @Failure      404  {object}  ErrorResponse
// @Router       /api/products/{id} [delete]
func DeleteProduct(products gen.ProductServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := products.DeleteProduct(r.Context(), &gen.DeleteProductRequest{Id: chi.URLParam(r, "id")})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}
