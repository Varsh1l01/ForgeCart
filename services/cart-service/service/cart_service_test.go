package service

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/services/cart-service/repository"
)

type memStore struct {
	carts map[string][]repository.CartItem
}

func (m *memStore) GetCart(_ context.Context, userID string) (*repository.Cart, error) {
	c := &repository.Cart{UserID: userID, Items: append([]repository.CartItem{}, m.carts[userID]...)}
	c.CalculateTotal()
	return c, nil
}

func (m *memStore) Update(ctx context.Context, userID string, fn func(*repository.Cart) error) (*repository.Cart, error) {
	c, _ := m.GetCart(ctx, userID)
	if err := fn(c); err != nil {
		return nil, err
	}
	c.CalculateTotal()
	m.carts[userID] = c.Items
	return c, nil
}

func (m *memStore) ClearCart(_ context.Context, userID string) error {
	delete(m.carts, userID)
	return nil
}

type fakeProducts map[string]*gen.Product

func (f fakeProducts) GetProduct(_ context.Context, in *gen.GetProductRequest, _ ...grpc.CallOption) (*gen.Product, error) {
	if p, ok := f[in.Id]; ok {
		return p, nil
	}
	return nil, status.Error(codes.NotFound, "product not found")
}

func newSvc() *CartService {
	return NewCartService(&memStore{carts: map[string][]repository.CartItem{}}, fakeProducts{
		"p1":  {Id: "p1", Name: "Mouse", Price: 29.99, IsActive: true},
		"p2":  {Id: "p2", Name: "Pad", Price: 5.5, IsActive: true},
		"old": {Id: "old", Name: "Retired", Price: 1, IsActive: false},
	})
}

func TestAddItemPopulatesProductAndMerges(t *testing.T) {
	svc, ctx := newSvc(), context.Background()
	if _, err := svc.AddItem(ctx, "u1", "p1", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddItem(ctx, "u1", "p2", 1); err != nil {
		t.Fatal(err)
	}
	cart, err := svc.AddItem(ctx, "u1", "p1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(cart.Items) != 2 || cart.Items[0].Quantity != 3 || cart.Items[0].Name != "Mouse" || cart.Items[0].Price != 29.99 {
		t.Fatalf("unexpected cart items: %+v", cart.Items)
	}
	if cart.Total != 95.47 { // 3*29.99 + 5.5
		t.Fatalf("total = %v, want 95.47", cart.Total)
	}
}

func TestAddItemRejectsBadInput(t *testing.T) {
	svc, ctx := newSvc(), context.Background()
	cases := []struct {
		name    string
		user    string
		product string
		qty     int32
		want    error
	}{
		{"zero quantity", "u1", "p1", 0, ErrInvalidInput},
		{"negative quantity", "u1", "p1", -3, ErrInvalidInput},
		{"too many", "u1", "p1", MaxQuantityPerItem + 1, ErrInvalidInput},
		{"missing user", "", "p1", 1, ErrInvalidInput},
		{"unknown product", "u1", "nope", 1, ErrProductNotFound},
		{"inactive product", "u1", "old", 1, ErrProductUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.AddItem(ctx, tc.user, tc.product, tc.qty); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestRemoveItem(t *testing.T) {
	svc, ctx := newSvc(), context.Background()
	svc.AddItem(ctx, "u1", "p1", 1)
	svc.AddItem(ctx, "u1", "p2", 2)
	cart, err := svc.RemoveItem(ctx, "u1", "p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(cart.Items) != 1 || cart.Items[0].ProductID != "p2" || cart.Total != 11 {
		t.Fatalf("unexpected cart: %+v", cart)
	}
}
