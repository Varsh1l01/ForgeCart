package handlers

import (
	"net/http"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/middleware"
	"github.com/go-chi/chi/v5"
)

// AddToCartRequest represents a cart item addition payload
type AddToCartRequest struct {
	ProductID string `json:"product_id" example:"550e8400-e29b-41d4-a716-446655440000"`
	Quantity  int32  `json:"quantity" example:"2"`
}

// GetCart godoc
// @Summary      Get user's cart
// @Description  Retrieves the current user's shopping cart with all items and the total
// @Tags         cart-service
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  CartDoc
// @Failure      401  {object}  ErrorResponse
// @Router       /api/cart [get]
func GetCart(client gen.CartServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := client.GetCart(r.Context(), &gen.GetCartRequest{UserId: middleware.GetUserID(r.Context())})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}

// AddToCart godoc
// @Summary      Add item to cart
// @Description  Adds a product (quantity 1-100) to the cart; name and price are taken from the catalogue
// @Tags         cart-service
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body AddToCartRequest true "Cart item data"
// @Success      200  {object}  CartDoc
// @Failure      400  {object}  ErrorResponse "invalid quantity"
// @Failure      401  {object}  ErrorResponse
// @Failure      404  {object}  ErrorResponse "product not found"
// @Failure      409  {object}  ErrorResponse "product is not available"
// @Router       /api/cart/items [post]
func AddToCart(client gen.CartServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req AddToCartRequest
		if !decodeJSON(w, r, &req, false) {
			return
		}
		resp, err := client.AddItem(r.Context(), &gen.AddItemRequest{
			UserId:    middleware.GetUserID(r.Context()),
			ProductId: req.ProductID,
			Quantity:  req.Quantity,
		})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}

// RemoveFromCart godoc
// @Summary      Remove item from cart
// @Description  Removes a product from the user's shopping cart
// @Tags         cart-service
// @Produce      json
// @Security     BearerAuth
// @Param        productId   path  string  true  "Product ID to remove"
// @Success      200  {object}  CartDoc
// @Failure      401  {object}  ErrorResponse
// @Router       /api/cart/items/{productId} [delete]
func RemoveFromCart(client gen.CartServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := client.RemoveItem(r.Context(), &gen.RemoveItemRequest{
			UserId:    middleware.GetUserID(r.Context()),
			ProductId: chi.URLParam(r, "productId"),
		})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}

// ClearCart godoc
// @Summary      Clear cart
// @Description  Removes all items from the user's cart
// @Tags         cart-service
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  SuccessDoc
// @Failure      401  {object}  ErrorResponse
// @Router       /api/cart [delete]
func ClearCart(client gen.CartServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := client.ClearCart(r.Context(), &gen.ClearCartRequest{UserId: middleware.GetUserID(r.Context())})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}
