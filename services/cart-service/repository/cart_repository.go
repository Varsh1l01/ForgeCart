package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/redis/go-redis/v9"
)

// CartTTL is how long an untouched cart is kept.
const CartTTL = 30 * 24 * time.Hour

type CartItem struct {
	ProductID string  `json:"product_id"`
	Name      string  `json:"name"`
	Price     float64 `json:"price"`
	Quantity  int32   `json:"quantity"`
	ImageURL  string  `json:"image_url"`
}

type Cart struct {
	UserID string
	Items  []CartItem
	Total  float64
}

// CalculateTotal sets Total = sum(price * quantity), rounded to cents.
func (c *Cart) CalculateTotal() {
	total := 0.0
	for _, item := range c.Items {
		total += item.Price * float64(item.Quantity)
	}
	c.Total = math.Round(total*100) / 100
}

type CartRepository struct {
	client *redis.Client
}

func NewCartRepository(redisURL string) (*CartRepository, error) {
	client := redis.NewClient(&redis.Options{Addr: redisURL})
	if err := client.Ping(context.Background()).Err(); err != nil {
		return nil, err
	}
	return &CartRepository{client: client}, nil
}

func key(userID string) string {
	return fmt.Sprintf("cart:%s", userID)
}

func decode(userID string, data []byte) (*Cart, error) {
	cart := &Cart{UserID: userID, Items: []CartItem{}}
	if data != nil {
		if err := json.Unmarshal(data, &cart.Items); err != nil {
			return nil, err
		}
	}
	cart.CalculateTotal()
	return cart, nil
}

func (r *CartRepository) GetCart(ctx context.Context, userID string) (*Cart, error) {
	data, err := r.client.Get(ctx, key(userID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return decode(userID, nil)
	}
	if err != nil {
		return nil, err
	}
	return decode(userID, data)
}

// Update atomically applies fn to the user's cart using optimistic locking
// (WATCH/MULTI), retrying if the cart changed concurrently.
func (r *CartRepository) Update(ctx context.Context, userID string, fn func(*Cart) error) (*Cart, error) {
	k := key(userID)
	var result *Cart
	txf := func(tx *redis.Tx) error {
		data, err := tx.Get(ctx, k).Bytes()
		if errors.Is(err, redis.Nil) {
			data, err = nil, nil
		}
		if err != nil {
			return err
		}
		cart, err := decode(userID, data)
		if err != nil {
			return err
		}
		if err := fn(cart); err != nil {
			return err
		}
		cart.CalculateTotal()
		encoded, err := json.Marshal(cart.Items)
		if err != nil {
			return err
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			if len(cart.Items) == 0 {
				pipe.Del(ctx, k)
			} else {
				pipe.Set(ctx, k, encoded, CartTTL)
			}
			return nil
		})
		result = cart
		return err
	}

	for attempt := 0; attempt < 5; attempt++ {
		err := r.client.Watch(ctx, txf, k)
		if errors.Is(err, redis.TxFailedErr) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return result, nil
	}
	return nil, errors.New("cart update conflicted too many times")
}

func (r *CartRepository) ClearCart(ctx context.Context, userID string) error {
	return r.client.Del(ctx, key(userID)).Err()
}

func (r *CartRepository) Close() error {
	return r.client.Close()
}
