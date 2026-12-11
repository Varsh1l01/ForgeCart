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
)

var ErrNotFound = errors.New("not found")

type Product struct {
	ID          string
	Name        string
	Description string
	Price       float64
	ImageURL    string
	Stock       int32
	IsActive    bool
	CreatedAt   time.Time
}

type ProductRepository struct {
	pool *pgxpool.Pool
}

func NewProductRepository(dbURL string) (*ProductRepository, error) {
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		return nil, err
	}
	return &ProductRepository{pool: pool}, nil
}

func (r *ProductRepository) Migrate(ctx context.Context, fsys fs.FS) error {
	return migrate.Run(ctx, r.pool.Exec, fsys)
}

const productColumns = `id, name, COALESCE(description, ''), price, COALESCE(image_url, ''), stock, is_active, created_at`

func scanProduct(row pgx.Row) (*Product, error) {
	var p Product
	if err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Price, &p.ImageURL, &p.Stock, &p.IsActive, &p.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &p, nil
}

func (r *ProductRepository) Create(ctx context.Context, p *Product) error {
	p.ID = uuid.New().String()
	p.CreatedAt = time.Now().UTC()

	_, err := r.pool.Exec(ctx, `
		INSERT INTO products (id, name, description, price, image_url, stock, is_active, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, p.ID, p.Name, p.Description, p.Price, p.ImageURL, p.Stock, p.IsActive, p.CreatedAt)
	return err
}

func (r *ProductRepository) GetByID(ctx context.Context, id string) (*Product, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrNotFound
	}
	return scanProduct(r.pool.QueryRow(ctx, `SELECT `+productColumns+` FROM products WHERE id = $1`, id))
}

func (r *ProductRepository) List(ctx context.Context, page, limit int32) ([]*Product, int32, error) {
	offset := (page - 1) * limit

	var total int32
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM products WHERE is_active = true").Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := r.pool.Query(ctx, `
		SELECT `+productColumns+`
		FROM products WHERE is_active = true
		ORDER BY created_at DESC, id
		LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	products := []*Product{}
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return nil, 0, err
		}
		products = append(products, p)
	}
	return products, total, rows.Err()
}

func (r *ProductRepository) Update(ctx context.Context, p *Product) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE products SET name=$2, description=$3, price=$4, image_url=$5, stock=$6, is_active=$7
		WHERE id = $1
	`, p.ID, p.Name, p.Description, p.Price, p.ImageURL, p.Stock, p.IsActive)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Deactivate soft-deletes a product so that existing orders keep a valid reference.
func (r *ProductRepository) Deactivate(ctx context.Context, id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return ErrNotFound
	}
	tag, err := r.pool.Exec(ctx, "UPDATE products SET is_active = false WHERE id = $1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (r *ProductRepository) Close() {
	r.pool.Close()
}
