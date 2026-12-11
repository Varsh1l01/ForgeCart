package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/ayushdevani/forgecart/services/inventory-service/repository"
)

var (
	ErrStockNotFound     = errors.New("stock not found")
	ErrInsufficientStock = errors.New("insufficient stock")
	ErrInvalidInput      = errors.New("invalid input")
)

type InventoryService struct {
	repo *repository.InventoryRepository
}

func NewInventoryService(repo *repository.InventoryRepository) *InventoryService {
	return &InventoryService{repo: repo}
}

func validIDs(ids ...string) error {
	for _, id := range ids {
		if _, err := uuid.Parse(id); err != nil {
			return fmt.Errorf("%w: invalid id %q", ErrInvalidInput, id)
		}
	}
	return nil
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return ErrStockNotFound
	case errors.Is(err, repository.ErrInsufficientStock):
		return ErrInsufficientStock
	}
	return err
}

func (s *InventoryService) GetStock(ctx context.Context, productID string) (*repository.Stock, error) {
	if _, err := uuid.Parse(productID); err != nil {
		return nil, ErrStockNotFound
	}
	stock, err := s.repo.GetStock(ctx, productID)
	return stock, mapErr(err)
}

func (s *InventoryService) UpdateStock(ctx context.Context, productID string, quantity int32) (*repository.Stock, error) {
	if err := validIDs(productID); err != nil {
		return nil, err
	}
	if quantity < 0 {
		return nil, fmt.Errorf("%w: quantity must not be negative", ErrInvalidInput)
	}
	return s.repo.UpdateStock(ctx, productID, quantity)
}

func (s *InventoryService) Reserve(ctx context.Context, orderID, productID string, quantity int32) error {
	if err := validIDs(orderID, productID); err != nil {
		return err
	}
	if quantity <= 0 {
		return fmt.Errorf("%w: quantity must be positive", ErrInvalidInput)
	}
	return mapErr(s.repo.Reserve(ctx, orderID, productID, quantity))
}

// Release returns exactly the quantity reserved by orderID for productID.
func (s *InventoryService) Release(ctx context.Context, orderID, productID string) error {
	if err := validIDs(orderID, productID); err != nil {
		return err
	}
	return s.repo.Release(ctx, orderID, productID)
}

// Commit permanently consumes the reservation (stock has left the warehouse).
func (s *InventoryService) Commit(ctx context.Context, orderID, productID string) error {
	if err := validIDs(orderID, productID); err != nil {
		return err
	}
	return s.repo.Commit(ctx, orderID, productID)
}
