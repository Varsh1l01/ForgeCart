package handlers

import (
	"net/http"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/middleware"
	"github.com/go-chi/chi/v5"
)

// CreatePaymentRequest represents a payment creation payload.
// The amount is always the order total; it cannot be set by the client.
type CreatePaymentRequest struct {
	OrderID string `json:"order_id" example:"660e8400-e29b-41d4-a716-446655440001"`
}

// UpdatePaymentStatusRequest represents a payment status update payload
type UpdatePaymentStatusRequest struct {
	Status string `json:"status" example:"completed" enums:"completed,failed"`
}

// CreatePayment godoc
// @Summary      Get the payment for an order
// @Description  Returns the payment of one of the user's orders. Payments are created asynchronously by the checkout saga once stock is reserved (inventory.reserved event); until then this returns 409. An order has exactly one payment and its amount is the order total
// @Tags         payment-service
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body CreatePaymentRequest true "Order to pay"
// @Success      201  {object}  PaymentDoc
// @Failure      400  {object}  ErrorResponse
// @Failure      401  {object}  ErrorResponse
// @Failure      404  {object}  ErrorResponse "order not found"
// @Failure      409  {object}  ErrorResponse "order is cancelled / payment not ready yet"
// @Router       /api/payments [post]
func CreatePayment(client gen.PaymentServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req CreatePaymentRequest
		if !decodeJSON(w, r, &req, false) {
			return
		}
		resp, err := client.CreatePayment(r.Context(), &gen.CreatePaymentRequest{
			OrderId: req.OrderID,
			UserId:  middleware.GetUserID(r.Context()),
		})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusCreated, resp)
	}
}

// GetPayment godoc
// @Summary      Get payment by order ID
// @Description  Retrieves the payment of one of the user's orders (admins can read any payment)
// @Tags         payment-service
// @Produce      json
// @Security     BearerAuth
// @Param        orderId   path  string  true  "Order ID"
// @Success      200  {object}  PaymentDoc
// @Failure      401  {object}  ErrorResponse
// @Failure      404  {object}  ErrorResponse "payment not found"
// @Router       /api/payments/order/{orderId} [get]
func GetPayment(client gen.PaymentServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := client.GetPayment(r.Context(), &gen.GetPaymentRequest{OrderId: chi.URLParam(r, "orderId")})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		if resp.UserId != middleware.GetUserID(r.Context()) && !middleware.IsAdmin(r.Context()) {
			writeError(w, http.StatusNotFound, "payment not found")
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}

// UpdatePaymentStatus godoc
// @Summary      Update payment status
// @Description  Settles a pending payment and emits payment.completed / payment.failed: order-service then confirms or cancels the order, and a cancellation releases the stock (Admin only; stands in for a payment-provider webhook)
// @Tags         payment-service
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id       path  string  true  "Payment ID"
// @Param        request  body  UpdatePaymentStatusRequest  true  "Status update"
// @Success      200  {object}  PaymentDoc
// @Failure      400  {object}  ErrorResponse "invalid status"
// @Failure      403  {object}  ErrorResponse
// @Failure      404  {object}  ErrorResponse
// @Failure      409  {object}  ErrorResponse "invalid transition / order cannot be confirmed"
// @Router       /api/payments/{id}/status [put]
func UpdatePaymentStatus(client gen.PaymentServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req UpdatePaymentStatusRequest
		if !decodeJSON(w, r, &req, false) {
			return
		}
		resp, err := client.UpdatePaymentStatus(r.Context(), &gen.UpdatePaymentStatusRequest{
			Id:     chi.URLParam(r, "id"),
			Status: req.Status,
		})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}
