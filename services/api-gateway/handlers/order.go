package handlers

import (
	"context"
	"net/http"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/middleware"
	"github.com/go-chi/chi/v5"
)

// CreateOrderRequest is the optional checkout payload.
type CreateOrderRequest struct {
	ShippingAddress string `json:"shipping_address" example:"221B Baker Street, London"`
}

// UpdateOrderStatusRequest is the admin status-change payload.
type UpdateOrderStatusRequest struct {
	Status string `json:"status" example:"shipped" enums:"confirmed,shipped,delivered,cancelled"`
}

// loadOwnedOrder fetches an order and writes 404 unless the caller owns it or is an admin.
func loadOwnedOrder(ctx context.Context, w http.ResponseWriter, client gen.OrderServiceClient, id string) (*gen.Order, bool) {
	order, err := client.GetOrder(ctx, &gen.GetOrderRequest{Id: id})
	if err != nil {
		writeGRPCError(w, err)
		return nil, false
	}
	if order.UserId != middleware.GetUserID(ctx) && !middleware.IsAdmin(ctx) {
		writeError(w, http.StatusNotFound, "order not found")
		return nil, false
	}
	return order, true
}

// CreateOrder godoc
// @Summary      Create a new order
// @Description  Checks out the user's cart: prices are re-read from the catalogue and the order is stored as pending. The rest is event-driven over Kafka: inventory-service reserves the stock (or the order is cancelled if it cannot), then payment-service creates the pending payment
// @Tags         order-service
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body CreateOrderRequest false "Optional shipping address"
// @Success      201  {object}  OrderDoc
// @Failure      400  {object}  ErrorResponse "cart is empty"
// @Failure      401  {object}  ErrorResponse
// @Failure      409  {object}  ErrorResponse "insufficient stock / product unavailable"
// @Router       /api/orders [post]
func CreateOrder(client gen.OrderServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req CreateOrderRequest
		if !decodeJSON(w, r, &req, true) {
			return
		}
		resp, err := client.CreateOrder(r.Context(), &gen.CreateOrderRequest{
			UserId:          middleware.GetUserID(r.Context()),
			ShippingAddress: req.ShippingAddress,
		})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusCreated, resp)
	}
}

// ListOrders godoc
// @Summary      List user's orders
// @Description  Retrieves a paginated list of the user's orders (newest first) including their items
// @Tags         order-service
// @Produce      json
// @Security     BearerAuth
// @Param        page   query  int  false  "Page number"  default(1)
// @Param        limit  query  int  false  "Items per page (max 100)"  default(10)
// @Success      200  {object}  OrderListDoc
// @Failure      401  {object}  ErrorResponse
// @Router       /api/orders [get]
func ListOrders(client gen.OrderServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, limit := pagination(r)
		resp, err := client.ListOrders(r.Context(), &gen.ListOrdersRequest{
			UserId: middleware.GetUserID(r.Context()),
			Page:   page,
			Limit:  limit,
		})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}

// GetOrder godoc
// @Summary      Get order by ID
// @Description  Retrieves one of the user's orders (admins can read any order)
// @Tags         order-service
// @Produce      json
// @Security     BearerAuth
// @Param        id   path  string  true  "Order ID"
// @Success      200  {object}  OrderDoc
// @Failure      401  {object}  ErrorResponse
// @Failure      404  {object}  ErrorResponse "order not found"
// @Router       /api/orders/{id} [get]
func GetOrder(client gen.OrderServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if order, ok := loadOwnedOrder(r.Context(), w, client, chi.URLParam(r, "id")); ok {
			writeProto(w, http.StatusOK, order)
		}
	}
}

// CancelOrder godoc
// @Summary      Cancel my order
// @Description  Cancels one of the user's pending or confirmed orders and releases its stock
// @Tags         order-service
// @Produce      json
// @Security     BearerAuth
// @Param        id   path  string  true  "Order ID"
// @Success      200  {object}  OrderDoc
// @Failure      401  {object}  ErrorResponse
// @Failure      404  {object}  ErrorResponse "order not found"
// @Failure      409  {object}  ErrorResponse "order can no longer be cancelled"
// @Router       /api/orders/{id}/cancel [post]
func CancelOrder(client gen.OrderServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		order, ok := loadOwnedOrder(r.Context(), w, client, chi.URLParam(r, "id"))
		if !ok {
			return
		}
		resp, err := client.UpdateOrderStatus(r.Context(), &gen.UpdateOrderStatusRequest{Id: order.Id, Status: "cancelled"})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}

// UpdateOrderStatus godoc
// @Summary      Update order status
// @Description  Moves an order through its lifecycle: pending→confirmed|cancelled, confirmed→shipped|cancelled, shipped→delivered. The order.status.updated event makes inventory-service consume (shipped) or release (cancelled) the reserved stock (Admin only)
// @Tags         order-service
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id       path  string                    true  "Order ID"
// @Param        request  body  UpdateOrderStatusRequest  true  "New status"
// @Success      200  {object}  OrderDoc
// @Failure      400  {object}  ErrorResponse "unknown status"
// @Failure      403  {object}  ErrorResponse
// @Failure      404  {object}  ErrorResponse
// @Failure      409  {object}  ErrorResponse "invalid status transition"
// @Router       /api/orders/{id}/status [put]
func UpdateOrderStatus(client gen.OrderServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req UpdateOrderStatusRequest
		if !decodeJSON(w, r, &req, false) {
			return
		}
		resp, err := client.UpdateOrderStatus(r.Context(), &gen.UpdateOrderStatusRequest{Id: chi.URLParam(r, "id"), Status: req.Status})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}
