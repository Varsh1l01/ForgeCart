package service

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/services/cart-service/repository"
)

var (
	ErrInvalidInput        = errors.New("invalid input")
	ErrProductNotFound     = errors.New("product not found")
	ErrProductUnavailable  = errors.New("product is not available")
	ErrProductServiceError = errors.New("product service unavailable")
)

// MaxQuantityPerItem bounds the quantity of a single cart line.
const MaxQuantityPerItem = 100

// Store is the cart persistence used by the service (Redis in production).
type Store interface {
	GetCart(ctx context.Context, userID string) (*repository.Cart, error)
	Update(ctx context.Context, userID string, fn func(*repository.Cart) error) (*repository.Cart, error)
	ClearCart(ctx context.Context, userID string) error
}

// ProductGetter is the subset of the product-service client the cart needs.
type ProductGetter interface {
	GetProduct(ctx context.Context, in *gen.GetProductRequest, opts ...grpc.CallOption) (*gen.Product, error)
}

type CartService struct {
	store    Store
	products ProductGetter
}

func NewCartService(store Store, products ProductGetter) *CartService {
	return &CartService{store: store, products: products}
}

func requireUser(userID string) error {
	if userID == "" {
		return fmt.Errorf("%w: user_id is required", ErrInvalidInput)
	}
	return nil
}

func (s *CartService) GetCart(ctx context.Context, userID string) (*repository.Cart, error) {
	if err := requireUser(userID); err != nil {
		return nil, err
	}
	return s.store.GetCart(ctx, userID)
}

// AddItem adds quantity of a product to the cart (merging with an existing
// line). Name, price and image always come from the product service.
func (s *CartService) AddItem(ctx context.Context, userID, productID string, quantity int32) (*repository.Cart, error) {
	if err := requireUser(userID); err != nil {
		return nil, err
	}
	if productID == "" {
		return nil, fmt.Errorf("%w: product_id is required", ErrInvalidInput)
	}
	if quantity < 1 || quantity > MaxQuantityPerItem {
		return nil, fmt.Errorf("%w: quantity must be between 1 and %d", ErrInvalidInput, MaxQuantityPerItem)
	}

	product, err := s.products.GetProduct(ctx, &gen.GetProductRequest{Id: productID})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrProductNotFound
		}
		return nil, fmt.Errorf("%w: %v", ErrProductServiceError, err)
	}
	if !product.IsActive {
		return nil, ErrProductUnavailable
	}

	return s.store.Update(ctx, userID, func(cart *repository.Cart) error {
		for i := range cart.Items {
			if cart.Items[i].ProductID == productID {
				newQty := cart.Items[i].Quantity + quantity
				if newQty > MaxQuantityPerItem {
					return fmt.Errorf("%w: quantity per item cannot exceed %d", ErrInvalidInput, MaxQuantityPerItem)
				}
				cart.Items[i].Quantity = newQty
				cart.Items[i].Name = product.Name
				cart.Items[i].Price = product.Price
				cart.Items[i].ImageURL = product.ImageUrl
				return nil
			}
		}
		cart.Items = append(cart.Items, repository.CartItem{
			ProductID: product.Id,
			Name:      product.Name,
			Price:     product.Price,
			Quantity:  quantity,
			ImageURL:  product.ImageUrl,
		})
		return nil
	})
}

func (s *CartService) RemoveItem(ctx context.Context, userID, productID string) (*repository.Cart, error) {
	if err := requireUser(userID); err != nil {
		return nil, err
	}
	return s.store.Update(ctx, userID, func(cart *repository.Cart) error {
		items := cart.Items[:0]
		for _, item := range cart.Items {
			if item.ProductID != productID {
				items = append(items, item)
			}
		}
		cart.Items = items
		return nil
	})
}

func (s *CartService) ClearCart(ctx context.Context, userID string) error {
	if err := requireUser(userID); err != nil {
		return err
	}
	return s.store.ClearCart(ctx, userID)
}
