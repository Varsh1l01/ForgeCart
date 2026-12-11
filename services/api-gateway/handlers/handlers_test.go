package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/middleware"
)

// fakeOrders implements only the RPCs the tests use; the embedded interface
// panics if anything else is called.
type fakeOrders struct {
	gen.OrderServiceClient
	orders    map[string]*gen.Order
	cancelled []string
}

func (f *fakeOrders) GetOrder(_ context.Context, in *gen.GetOrderRequest, _ ...grpc.CallOption) (*gen.Order, error) {
	if o, ok := f.orders[in.Id]; ok {
		return o, nil
	}
	return nil, status.Error(codes.NotFound, "order not found")
}

func (f *fakeOrders) UpdateOrderStatus(_ context.Context, in *gen.UpdateOrderStatusRequest, _ ...grpc.CallOption) (*gen.Order, error) {
	f.cancelled = append(f.cancelled, in.Id)
	o := f.orders[in.Id]
	return &gen.Order{Id: o.Id, UserId: o.UserId, Status: in.Status}, nil
}

type fakePayments struct {
	gen.PaymentServiceClient
	payments map[string]*gen.Payment
}

func (f *fakePayments) GetPayment(_ context.Context, in *gen.GetPaymentRequest, _ ...grpc.CallOption) (*gen.Payment, error) {
	if p, ok := f.payments[in.OrderId]; ok {
		return p, nil
	}
	return nil, status.Error(codes.NotFound, "payment not found")
}

// serve routes a request as user (with role) through a chi router so URL params resolve.
func serve(pattern, method, path, user, role string, h http.HandlerFunc, body string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.MethodFunc(method, pattern, h)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, user)
	ctx = context.WithValue(ctx, middleware.RoleKey, role)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

func TestGetOrderOwnership(t *testing.T) {
	orders := &fakeOrders{orders: map[string]*gen.Order{"o1": {Id: "o1", UserId: "alice", Status: "pending"}}}
	h := GetOrder(orders)

	cases := []struct {
		name, user, role string
		want             int
	}{
		{"owner", "alice", "customer", http.StatusOK},
		{"other customer gets 404", "bob", "customer", http.StatusNotFound},
		{"admin", "root", "admin", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := serve("/api/orders/{id}", http.MethodGet, "/api/orders/o1", tc.user, tc.role, h, "")
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
	if rec := serve("/api/orders/{id}", http.MethodGet, "/api/orders/missing", "alice", "customer", h, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing order status = %d, want 404", rec.Code)
	}
}

func TestCancelOrderRequiresOwnership(t *testing.T) {
	orders := &fakeOrders{orders: map[string]*gen.Order{"o1": {Id: "o1", UserId: "alice", Status: "pending"}}}
	h := CancelOrder(orders)

	if rec := serve("/api/orders/{id}/cancel", http.MethodPost, "/api/orders/o1/cancel", "bob", "customer", h, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("bob cancel status = %d, want 404", rec.Code)
	}
	if len(orders.cancelled) != 0 {
		t.Fatal("order was cancelled by a non-owner")
	}
	rec := serve("/api/orders/{id}/cancel", http.MethodPost, "/api/orders/o1/cancel", "alice", "customer", h, "")
	if rec.Code != http.StatusOK || len(orders.cancelled) != 1 {
		t.Fatalf("alice cancel status = %d, cancelled = %v", rec.Code, orders.cancelled)
	}
	var body map[string]any
	json.Unmarshal(rec.Body.Bytes(), &body)
	if body["status"] != "cancelled" {
		t.Fatalf("response status field = %v", body["status"])
	}
}

func TestGetPaymentOwnership(t *testing.T) {
	payments := &fakePayments{payments: map[string]*gen.Payment{"o1": {Id: "p1", OrderId: "o1", UserId: "alice", Amount: 10}}}
	h := GetPayment(payments)
	if rec := serve("/api/payments/order/{orderId}", http.MethodGet, "/api/payments/order/o1", "bob", "customer", h, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("bob status = %d, want 404", rec.Code)
	}
	if rec := serve("/api/payments/order/{orderId}", http.MethodGet, "/api/payments/order/o1", "alice", "customer", h, ""); rec.Code != http.StatusOK {
		t.Fatalf("alice status = %d, want 200", rec.Code)
	}
}

func TestHTTPStatusMapping(t *testing.T) {
	cases := map[codes.Code]int{
		codes.InvalidArgument:    400,
		codes.Unauthenticated:    401,
		codes.PermissionDenied:   403,
		codes.NotFound:           404,
		codes.AlreadyExists:      409,
		codes.FailedPrecondition: 409,
		codes.Aborted:            409,
		codes.Unavailable:        503,
		codes.Internal:           500,
		codes.Unknown:            500,
	}
	for c, want := range cases {
		if got := HTTPStatus(c); got != want {
			t.Errorf("HTTPStatus(%s) = %d, want %d", c, got, want)
		}
	}
}

func TestWriteGRPCErrorHidesInternalDetails(t *testing.T) {
	rec := httptest.NewRecorder()
	writeGRPCError(rec, status.Error(codes.Internal, "pq: password authentication failed"))
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "password") {
		t.Fatalf("leaked internal error: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	writeGRPCError(rec, status.Error(codes.InvalidArgument, "quantity must be between 1 and 100"))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "quantity must be") {
		t.Fatalf("unexpected response: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDecodeJSONRejectsMalformedBody(t *testing.T) {
	h := AddToCart(nil) // never reaches the client
	rec := serve("/api/cart/items", http.MethodPost, "/api/cart/items", "alice", "customer", h, "{not json")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestPagination(t *testing.T) {
	cases := []struct {
		query             string
		wantPage, wantLim int32
	}{
		{"", 1, 10},
		{"?page=3&limit=20", 3, 20},
		{"?page=-1&limit=0", 1, 10},
		{"?limit=1000", 1, 100},
		{"?page=abc", 1, 10},
	}
	for _, tc := range cases {
		p, l := pagination(httptest.NewRequest(http.MethodGet, "/x"+tc.query, nil))
		if p != tc.wantPage || l != tc.wantLim {
			t.Errorf("%q -> (%d,%d), want (%d,%d)", tc.query, p, l, tc.wantPage, tc.wantLim)
		}
	}
}
