package repository

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ayushdevani/forgecart/pkg/migrate"
	"github.com/ayushdevani/forgecart/pkg/outbox"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrDuplicate = errors.New("duplicate")
)

type User struct {
	ID        string
	Email     string
	Password  string // hashed
	FirstName string
	LastName  string
	Role      string
	CreatedAt time.Time
}

type UserRepository struct {
	pool *pgxpool.Pool
}

func NewUserRepository(dbURL string) (*UserRepository, error) {
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		return nil, err
	}
	return &UserRepository{pool: pool}, nil
}

func (r *UserRepository) Migrate(ctx context.Context, fsys fs.FS) error {
	if err := migrate.Run(ctx, r.pool.Exec, fsys); err != nil {
		return err
	}
	return outbox.EnsureSchema(ctx, r.pool)
}

// Pool exposes the connection pool for the outbox relay.
func (r *UserRepository) Pool() *pgxpool.Pool { return r.pool }

// Create inserts the user and the events built by events (written to the
// outbox) in one transaction.
func (r *UserRepository) Create(ctx context.Context, user *User, events func(*User) []outbox.Message) error {
	user.ID = uuid.New().String()
	user.CreatedAt = time.Now().UTC()

	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO users (id, email, password, first_name, last_name, role, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, user.ID, user.Email, user.Password, user.FirstName, user.LastName, user.Role, user.CreatedAt); err != nil {
			return err
		}
		if events == nil {
			return nil
		}
		return outbox.Add(ctx, tx, events(user)...)
	})

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return ErrDuplicate
	}
	return err
}

func (r *UserRepository) scanOne(row pgx.Row) (*User, error) {
	var user User
	err := row.Scan(&user.ID, &user.Email, &user.Password, &user.FirstName, &user.LastName, &user.Role, &user.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (r *UserRepository) GetByEmail(ctx context.Context, email string) (*User, error) {
	return r.scanOne(r.pool.QueryRow(ctx, `
		SELECT id, email, password, first_name, last_name, role, created_at
		FROM users WHERE email = $1
	`, email))
}

func (r *UserRepository) GetByID(ctx context.Context, id string) (*User, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrNotFound
	}
	return r.scanOne(r.pool.QueryRow(ctx, `
		SELECT id, email, password, first_name, last_name, role, created_at
		FROM users WHERE id = $1
	`, id))
}

func (r *UserRepository) Close() {
	r.pool.Close()
}
