package repository

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ayushdevani/forgecart/pkg/migrate"
	"github.com/ayushdevani/forgecart/pkg/outbox"
)

var (
	ErrNotFound          = errors.New("not found")
	ErrInsufficientStock = errors.New("insufficient stock")
)

type Stock struct {
	ProductID string
	Available int32
	Reserved  int32
}

type InventoryRepository struct {
	pool *pgxpool.Pool
}

func NewInventoryRepository(dbURL string) (*InventoryRepository, error) {
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		return nil, err
	}
	return &InventoryRepository{pool: pool}, nil
}

func (r *InventoryRepository) Migrate(ctx context.Context, fsys fs.FS) error {
	if err := migrate.Run(ctx, r.pool.Exec, fsys); err != nil {
		return err
	}
	return outbox.EnsureSchema(ctx, r.pool)
}

// Pool exposes the connection pool for the outbox relay.
func (r *InventoryRepository) Pool() *pgxpool.Pool { return r.pool }

// Line is a product and quantity to reserve.
type Line struct {
	ProductID string
	Quantity  int32
}

// StockError explains which product could not be reserved.
type StockError struct {
	ProductID string
	Err       error
}

func (e *StockError) Error() string { return fmt.Sprintf("%s: %v", e.ProductID, e.Err) }
func (e *StockError) Unwrap() error { return e.Err }

// ErrAlreadyProcessed means the event was handled before (redelivery).
var ErrAlreadyProcessed = errors.New("event already processed")

// ReserveOrder atomically reserves every line of an order: either all lines are
// reserved or none is. eventKey makes the operation idempotent across Kafka
// redeliveries; success is written to the outbox in the same transaction.
// Products are locked in a fixed order to avoid deadlocks between orders.
func (r *InventoryRepository) ReserveOrder(ctx context.Context, eventKey, orderID string, lines []Line, success outbox.Message) error {
	sorted := append([]Line(nil), lines...)
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && sorted[j].ProductID < sorted[j-1].ProductID; j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		fresh, err := outbox.MarkProcessed(ctx, tx, eventKey)
		if err != nil {
			return err
		}
		if !fresh {
			return ErrAlreadyProcessed
		}
		for _, l := range sorted {
			if _, err := tx.Exec(ctx, `
				INSERT INTO reservations (order_id, product_id, quantity) VALUES ($1, $2, $3)
				ON CONFLICT (order_id, product_id) DO UPDATE SET quantity = reservations.quantity + EXCLUDED.quantity
			`, orderID, l.ProductID, l.Quantity); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `
				UPDATE inventory
				SET available = available - $2, reserved = reserved + $2, updated_at = NOW()
				WHERE product_id = $1 AND available >= $2
			`, l.ProductID, l.Quantity)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				var exists bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inventory WHERE product_id = $1)`, l.ProductID).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					return &StockError{ProductID: l.ProductID, Err: ErrNotFound}
				}
				return &StockError{ProductID: l.ProductID, Err: ErrInsufficientStock}
			}
		}
		return outbox.Add(ctx, tx, success)
	})
}

// RecordFailure marks the event as processed and writes the failure event.
func (r *InventoryRepository) RecordFailure(ctx context.Context, eventKey string, failure outbox.Message) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		fresh, err := outbox.MarkProcessed(ctx, tx, eventKey)
		if err != nil || !fresh {
			return err
		}
		return outbox.Add(ctx, tx, failure)
	})
}

// FinishOrder releases (release=true) or consumes all of an order's
// reservations. Idempotent: finished reservations are deleted.
func (r *InventoryRepository) FinishOrder(ctx context.Context, orderID string, release bool) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			DELETE FROM reservations WHERE order_id = $1 RETURNING product_id, quantity
		`, orderID)
		if err != nil {
			return err
		}
		var lines []Line
		for rows.Next() {
			var l Line
			if err := rows.Scan(&l.ProductID, &l.Quantity); err != nil {
				rows.Close()
				return err
			}
			lines = append(lines, l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		sql := `UPDATE inventory SET reserved = reserved - $2, updated_at = NOW() WHERE product_id = $1`
		if release {
			sql = `UPDATE inventory SET available = available + $2, reserved = reserved - $2, updated_at = NOW() WHERE product_id = $1`
		}
		for _, l := range lines {
			if _, err := tx.Exec(ctx, sql, l.ProductID, l.Quantity); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *InventoryRepository) GetStock(ctx context.Context, productID string) (*Stock, error) {
	var s Stock
	err := r.pool.QueryRow(ctx, `
		SELECT product_id, available, reserved FROM inventory WHERE product_id = $1
	`, productID).Scan(&s.ProductID, &s.Available, &s.Reserved)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// UpdateStock sets the available (sellable) quantity, creating the row if needed.
func (r *InventoryRepository) UpdateStock(ctx context.Context, productID string, quantity int32) (*Stock, error) {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO inventory (product_id, available) VALUES ($1, $2)
		ON CONFLICT (product_id) DO UPDATE SET available = $2, updated_at = NOW()
	`, productID, quantity)
	if err != nil {
		return nil, err
	}
	return r.GetStock(ctx, productID)
}

// Reserve moves quantity from available to reserved for an order line.
// Repeating the same reservation is a no-op.
func (r *InventoryRepository) Reserve(ctx context.Context, orderID, productID string, quantity int32) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO reservations (order_id, product_id, quantity) VALUES ($1, $2, $3)
			ON CONFLICT (order_id, product_id) DO NOTHING
		`, orderID, productID, quantity)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil // already reserved for this order
		}

		tag, err = tx.Exec(ctx, `
			UPDATE inventory
			SET available = available - $2, reserved = reserved + $2, updated_at = NOW()
			WHERE product_id = $1 AND available >= $2
		`, productID, quantity)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inventory WHERE product_id = $1)`, productID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
			return ErrInsufficientStock
		}
		return nil
	})
}

// finishReservation deletes an order line's reservation and applies the stock
// change: release returns it to available, commit consumes it. Idempotent.
func (r *InventoryRepository) finishReservation(ctx context.Context, orderID, productID string, release bool) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var quantity int32
		err := tx.QueryRow(ctx, `
			DELETE FROM reservations WHERE order_id = $1 AND product_id = $2 RETURNING quantity
		`, orderID, productID).Scan(&quantity)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // nothing reserved (never reserved, or already released/committed)
		}
		if err != nil {
			return err
		}

		sql := `UPDATE inventory SET reserved = reserved - $2, updated_at = NOW() WHERE product_id = $1`
		if release {
			sql = `UPDATE inventory SET available = available + $2, reserved = reserved - $2, updated_at = NOW() WHERE product_id = $1`
		}
		_, err = tx.Exec(ctx, sql, productID, quantity)
		return err
	})
}

func (r *InventoryRepository) Release(ctx context.Context, orderID, productID string) error {
	return r.finishReservation(ctx, orderID, productID, true)
}

func (r *InventoryRepository) Commit(ctx context.Context, orderID, productID string) error {
	return r.finishReservation(ctx, orderID, productID, false)
}

func (r *InventoryRepository) Close() {
	r.pool.Close()
}
