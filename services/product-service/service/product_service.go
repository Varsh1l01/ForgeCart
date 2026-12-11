package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/ayushdevani/forgecart/services/product-service/repository"
)

var (
	ErrProductNotFound = errors.New("product not found")
	ErrInvalidInput    = errors.New("invalid input")
)

const maxPrice = 99999999.99 // DECIMAL(10,2)

type ProductService struct {
	repo *repository.ProductRepository
}

func NewProductService(repo *repository.ProductRepository) *ProductService {
	return &ProductService{repo: repo}
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

// ValidateProduct checks the editable fields of a product.
func ValidateProduct(name string, price float64, imageURL string, stock int32) error {
	name = strings.TrimSpace(name)
	switch {
	case name == "" || len(name) > 255:
		return invalid("name is required (max 255 characters)")
	case math.IsNaN(price) || price < 0 || price > maxPrice:
		return invalid("price must be between 0 and %.2f", maxPrice)
	case len(imageURL) > 500:
		return invalid("image_url must be at most 500 characters")
	case stock < 0:
		return invalid("stock must not be negative")
	}
	return nil
}

func roundMoney(v float64) float64 { return math.Round(v*100) / 100 }

func mapErr(err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return ErrProductNotFound
	}
	return err
}

func (s *ProductService) Create(ctx context.Context, name, description string, price float64, imageURL string, stock int32) (*repository.Product, error) {
	if err := ValidateProduct(name, price, imageURL, stock); err != nil {
		return nil, err
	}
	product := &repository.Product{
		Name:        strings.TrimSpace(name),
		Description: description,
		Price:       roundMoney(price),
		ImageURL:    imageURL,
		Stock:       stock,
		IsActive:    true,
	}
	if err := s.repo.Create(ctx, product); err != nil {
		return nil, err
	}
	return product, nil
}

func (s *ProductService) GetByID(ctx context.Context, id string) (*repository.Product, error) {
	p, err := s.repo.GetByID(ctx, id)
	return p, mapErr(err)
}

func (s *ProductService) List(ctx context.Context, page, limit int32) ([]*repository.Product, int32, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 10
	}
	return s.repo.List(ctx, page, limit)
}

func (s *ProductService) Update(ctx context.Context, id, name, description string, price float64, imageURL string, stock int32, isActive bool) (*repository.Product, error) {
	if err := ValidateProduct(name, price, imageURL, stock); err != nil {
		return nil, err
	}
	product, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}

	product.Name = strings.TrimSpace(name)
	product.Description = description
	product.Price = roundMoney(price)
	product.ImageURL = imageURL
	product.Stock = stock
	product.IsActive = isActive

	if err := s.repo.Update(ctx, product); err != nil {
		return nil, mapErr(err)
	}
	return product, nil
}

// Delete soft-deletes the product (it disappears from listings and can no longer be bought).
func (s *ProductService) Delete(ctx context.Context, id string) error {
	return mapErr(s.repo.Deactivate(ctx, id))
}
