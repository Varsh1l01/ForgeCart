package handlers

import (
	"net/http"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/go-chi/chi/v5"
)

// UpdateStockRequest represents an inventory update payload
type UpdateStockRequest struct {
	Quantity int32 `json:"quantity" example:"50"`
}

// GetStock godoc
// @Summary      Get product stock
// @Description  Retrieves the available and reserved quantities for a product
// @Tags         inventory-service
// @Produce      json
// @Param        productId   path  string  true  "Product ID"
// @Success      200  {object}  StockDoc
// @Failure      404  {object}  ErrorResponse "stock not found"
// @Router       /api/inventory/{productId} [get]
func GetStock(client gen.InventoryServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := client.GetStock(r.Context(), &gen.GetStockRequest{ProductId: chi.URLParam(r, "productId")})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}

// UpdateStock godoc
// @Summary      Set product stock
// @Description  Sets the available (sellable) quantity for a product (Admin only)
// @Tags         inventory-service
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        productId   path  string  true  "Product ID"
// @Param        request     body  UpdateStockRequest  true  "New available quantity"
// @Success      200  {object}  StockDoc
// @Failure      400  {object}  ErrorResponse "invalid input"
// @Failure      401  {object}  ErrorResponse
// @Failure      403  {object}  ErrorResponse
// @Router       /api/inventory/{productId} [put]
func UpdateStock(client gen.InventoryServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req UpdateStockRequest
		if !decodeJSON(w, r, &req, false) {
			return
		}
		resp, err := client.UpdateStock(r.Context(), &gen.UpdateStockRequest{
			ProductId: chi.URLParam(r, "productId"),
			Quantity:  req.Quantity,
		})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}
