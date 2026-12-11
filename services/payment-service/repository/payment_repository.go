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

type Payment struct {
	ID        string
	OrderID   string
	UserID    string
	Amount    float64
	Status    string
	CreatedAt time.Time
}

type PaymentRepository struct {
	pool *pgxpool.Pool
}

func NewPaymentRepository(dbURL string) (*PaymentRepository, error) {
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		return nil, err
	}
	return &PaymentRepository{pool: pool}, nil
}

func (r *PaymentRepository) Migrate(ctx context.Context, fsys fs.FS) error {
	if err := migrate.Run(ctx, r.pool.Exec, fsys); err != nil {
		return err
	}
	return outbox.EnsureSchema(ctx, r.pool)
}

// Pool exposes the connection pool for the outbox relay.
func (r *PaymentRepository) Pool() *pgxpool.Pool { return r.pool }

const paymentColumns = `id, order_id, user_id, amount, status, created_at`

func scanPayment(row pgx.Row) (*Payment, error) {
	var p Payment
	err := row.Scan(&p.ID, &p.OrderID, &p.UserID, &p.Amount, &p.Status, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// CreateIfAbsent inserts a pending payment for the order unless one already
// exists, and returns the order's payment either way.
func (r *PaymentRepository) CreateIfAbsent(ctx context.Context, orderID, userID string, amount float64) (*Payment, error) {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO payments (id, order_id, user_id, amount, status, created_at)
		VALUES ($1, $2, $3, $4, 'pending', $5)
		ON CONFLICT (order_id) DO NOTHING
	`, uuid.New().String(), orderID, userID, amount, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	return r.GetByOrderID(ctx, orderID)
}

func (r *PaymentRepository) GetByOrderID(ctx context.Context, orderID string) (*Payment, error) {
	if _, err := uuid.Parse(orderID); err != nil {
		return nil, ErrNotFound
	}
	return scanPayment(r.pool.QueryRow(ctx, `SELECT `+paymentColumns+` FROM payments WHERE order_id = $1`, orderID))
}

func (r *PaymentRepository) GetByID(ctx context.Context, id string) (*Payment, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrNotFound
	}
	return scanPayment(r.pool.QueryRow(ctx, `SELECT `+paymentColumns+` FROM payments WHERE id = $1`, id))
}

// UpdateStatus changes the status only if it is still `from`, writing events
// to the outbox in the same transaction.
func (r *PaymentRepository) UpdateStatus(ctx context.Context, id, from, to string, events ...outbox.Message) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE payments SET status = $3 WHERE id = $1 AND status = $2", id, from, to)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrStatusConflict
		}
		return outbox.Add(ctx, tx, events...)
	})
}

func (r *PaymentRepository) Close() {
	r.pool.Close()
}
