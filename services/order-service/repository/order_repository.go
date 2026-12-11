package repository

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ayushdevani/forgecart/pkg/migrate"
	"github.com/ayushdevani/forgecart/pkg/outbox"
)

var (
	ErrNotFound       = errors.New("not found")
	ErrStatusConflict = errors.New("status changed concurrently")
)

type OrderItem struct {
	ID          string
	OrderID     string
	ProductID   string
	ProductName string
	Price       float64
	Quantity    int32
}

type Order struct {
	ID              string
	UserID          string
	Status          string
	TotalAmount     float64
	ShippingAddress string
	Items           []OrderItem
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type OrderRepository struct {
	pool *pgxpool.Pool
}

func NewOrderRepository(dbURL string) (*OrderRepository, error) {
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		return nil, err
	}
	return &OrderRepository{pool: pool}, nil
}

func (r *OrderRepository) Migrate(ctx context.Context, fsys fs.FS) error {
	if err := migrate.Run(ctx, r.pool.Exec, fsys); err != nil {
		return err
	}
	return outbox.EnsureSchema(ctx, r.pool)
}

// Pool exposes the connection pool for the outbox relay.
func (r *OrderRepository) Pool() *pgxpool.Pool { return r.pool }

// Create inserts the order, its items and the events built by events (written
// to the outbox) in one transaction.
func (r *OrderRepository) Create(ctx context.Context, order *Order, events func(*Order) []outbox.Message) error {
	order.ID = uuid.New().String()
	order.CreatedAt = time.Now().UTC()
	order.UpdatedAt = order.CreatedAt
	order.Status = "pending"

	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO orders (id, user_id, status, total_amount, shipping_address, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, order.ID, order.UserID, order.Status, order.TotalAmount, order.ShippingAddress, order.CreatedAt, order.UpdatedAt); err != nil {
			return err
		}
		for i := range order.Items {
			order.Items[i].ID = uuid.New().String()
			order.Items[i].OrderID = order.ID
			if _, err := tx.Exec(ctx, `
				INSERT INTO order_items (id, order_id, product_id, product_name, price, quantity)
				VALUES ($1, $2, $3, $4, $5, $6)
			`, order.Items[i].ID, order.ID, order.Items[i].ProductID, order.Items[i].ProductName, order.Items[i].Price, order.Items[i].Quantity); err != nil {
				return err
			}
		}
		if events == nil {
			return nil
		}
		return outbox.Add(ctx, tx, events(order)...)
	})
}

const orderColumns = `id, user_id, status, total_amount, COALESCE(shipping_address, ''), created_at, updated_at`

func scanOrder(row pgx.Row) (*Order, error) {
	var o Order
	err := row.Scan(&o.ID, &o.UserID, &o.Status, &o.TotalAmount, &o.ShippingAddress, &o.CreatedAt, &o.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	o.Items = []OrderItem{}
	return &o, nil
}

// loadItems attaches items to the given orders with a single query.
func (r *OrderRepository) loadItems(ctx context.Context, orders []*Order) error {
	if len(orders) == 0 {
		return nil
	}
	ids := make([]string, len(orders))
	byID := make(map[string]*Order, len(orders))
	for i, o := range orders {
		ids[i] = o.ID
		byID[o.ID] = o
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, order_id, product_id, product_name, price, quantity
		FROM order_items WHERE order_id = ANY($1::uuid[]) ORDER BY product_name, id
	`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item OrderItem
		if err := rows.Scan(&item.ID, &item.OrderID, &item.ProductID, &item.ProductName, &item.Price, &item.Quantity); err != nil {
			return err
		}
		if o := byID[item.OrderID]; o != nil {
			o.Items = append(o.Items, item)
		}
	}
	return rows.Err()
}

func (r *OrderRepository) GetByID(ctx context.Context, id string) (*Order, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrNotFound
	}
	order, err := scanOrder(r.pool.QueryRow(ctx, `SELECT `+orderColumns+` FROM orders WHERE id = $1`, id))
	if err != nil {
		return nil, err
	}
	return order, r.loadItems(ctx, []*Order{order})
}

func (r *OrderRepository) ListByUserID(ctx context.Context, userID string, page, limit int32) ([]*Order, int32, error) {
	orders := []*Order{}
	if _, err := uuid.Parse(userID); err != nil {
		return orders, 0, nil
	}
	offset := (page - 1) * limit

	var total int32
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM orders WHERE user_id = $1", userID).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := r.pool.Query(ctx, `
		SELECT `+orderColumns+` FROM orders WHERE user_id = $1
		ORDER BY created_at DESC, id
		LIMIT $2 OFFSET $3
	`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, 0, err
		}
		orders = append(orders, o)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	return orders, total, r.loadItems(ctx, orders)
}

// UpdateStatus changes the status only if it is still `from` (optimistic
// concurrency) and writes events to the outbox in the same transaction.
func (r *OrderRepository) UpdateStatus(ctx context.Context, id, from, to string, events ...outbox.Message) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE orders SET status = $3, updated_at = NOW() WHERE id = $1 AND status = $2
		`, id, from, to)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrStatusConflict
		}
		return outbox.Add(ctx, tx, events...)
	})
}

func (r *OrderRepository) Close() {
	r.pool.Close()
}
