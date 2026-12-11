//go:build e2e

// Package e2e runs end-to-end tests against a running ForgeCart stack.
//
//	FORGECART_URL=http://localhost:8080 go test -tags e2e -v ./services/api-gateway/e2e
//
// The stack must be started with ADMIN_EMAILS containing E2E_ADMIN_EMAIL
// (default admin@forgecart.local).
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"testing"
	"time"
)

var (
	baseURL    = env("FORGECART_URL", "http://localhost:8080")
	adminEmail = env("E2E_ADMIN_EMAIL", "admin@forgecart.local")
	client     = &http.Client{Timeout: 20 * time.Second}
	runID      = time.Now().UnixNano()
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

type obj = map[string]any

func call(t *testing.T, method, path, token string, body any) (int, obj) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, baseURL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := obj{}
	if len(raw) > 0 && json.Unmarshal(raw, &out) != nil {
		out["_raw"] = string(raw)
	}
	return resp.StatusCode, out
}

func expect(t *testing.T, method, path, token string, body any, want int) obj {
	t.Helper()
	code, out := call(t, method, path, token, body)
	if code != want {
		t.Fatalf("%s %s = %d, want %d: %v", method, path, code, want, out)
	}
	return out
}

func num(v any) float64 { f, _ := v.(float64); return f }
func str(v any) string  { s, _ := v.(string); return s }

func near(a, b float64) bool { return math.Abs(a-b) < 0.005 }

// auth registers (or logs in, if it already exists) and returns a token.
func auth(t *testing.T, email string) string {
	t.Helper()
	code, out := call(t, "POST", "/api/auth/register", "", obj{"email": email, "password": "password123", "first_name": "E2E", "last_name": "User"})
	if code == http.StatusConflict {
		out = expect(t, "POST", "/api/auth/login", "", obj{"email": email, "password": "password123"}, 200)
	} else if code != http.StatusCreated {
		t.Fatalf("register %s = %d: %v", email, code, out)
	}
	return str(out["token"])
}

func stock(t *testing.T, productID string) (available, reserved float64) {
	t.Helper()
	s := expect(t, "GET", "/api/inventory/"+productID, "", nil, 200)
	return num(s["available"]), num(s["reserved"])
}

// wantStock waits until the product's stock matches: reservations, releases and
// commits happen asynchronously (Kafka events), so they settle shortly after
// the request that triggers them.
func wantStock(t *testing.T, productID string, available, reserved float64) {
	t.Helper()
	var a, r float64
	for i := 0; i < 100; i++ {
		if a, r = stock(t, productID); a == available && r == reserved {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("stock of %s = %v/%v, want available %v reserved %v", productID, a, r, available, reserved)
}

// waitOrderStatus waits until the order reaches the given status.
func waitOrderStatus(t *testing.T, token, orderID, want string) obj {
	t.Helper()
	var o obj
	for i := 0; i < 100; i++ {
		o = expect(t, "GET", "/api/orders/"+orderID, token, nil, 200)
		if o["status"] == want {
			return o
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("order %s status = %v, want %s", orderID, o["status"], want)
	return nil
}

func createProduct(t *testing.T, admin, name string, price float64, stock int) string {
	t.Helper()
	p := expect(t, "POST", "/api/products", admin, obj{"name": name, "description": "e2e", "price": price, "stock": stock}, 201)
	return str(p["id"])
}

func addToCart(t *testing.T, token, productID string, qty int) obj {
	t.Helper()
	return expect(t, "POST", "/api/cart/items", token, obj{"product_id": productID, "quantity": qty}, 200)
}

func waitForPayment(t *testing.T, token, orderID string) obj {
	t.Helper()
	for i := 0; i < 50; i++ {
		if code, p := call(t, "GET", "/api/payments/order/"+orderID, token, nil); code == 200 {
			return p
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("payment for order %s was never created", orderID)
	return nil
}

func TestEndToEnd(t *testing.T) {
	expect(t, "GET", "/health", "", nil, 200)

	admin := auth(t, adminEmail)
	if me := expect(t, "GET", "/api/users/me", admin, nil, 200); me["role"] != "admin" {
		t.Fatalf("%s is not admin (role=%v); start the stack with ADMIN_EMAILS=%s", adminEmail, me["role"], adminEmail)
	}
	alice := auth(t, fmt.Sprintf("alice-%d@e2e.test", runID))
	bob := auth(t, fmt.Sprintf("bob-%d@e2e.test", runID))

	t.Run("registration validation", func(t *testing.T) {
		expect(t, "POST", "/api/auth/register", "", obj{"email": "bad", "password": "password123", "first_name": "A", "last_name": "B"}, 400)
		expect(t, "POST", "/api/auth/register", "", obj{"email": fmt.Sprintf("x-%d@e2e.test", runID), "password": "short", "first_name": "A", "last_name": "B"}, 400)
		expect(t, "POST", "/api/auth/register", "", obj{"email": fmt.Sprintf("ALICE-%d@e2e.test", runID), "password": "password123", "first_name": "A", "last_name": "B"}, 409)
		expect(t, "POST", "/api/auth/login", "", obj{"email": fmt.Sprintf("alice-%d@e2e.test", runID), "password": "wrong-password"}, 401)
		expect(t, "POST", "/api/auth/register", "", "{not json", 400)
	})

	t.Run("auth and admin guards", func(t *testing.T) {
		expect(t, "GET", "/api/cart", "", nil, 401)
		expect(t, "GET", "/api/cart", "not-a-jwt", nil, 401)
		expect(t, "POST", "/api/products", alice, obj{"name": "x", "price": 1, "stock": 1}, 403)
		expect(t, "PUT", "/api/inventory/00000000-0000-0000-0000-000000000000", alice, obj{"quantity": 5}, 403)
		expect(t, "POST", "/api/products", admin, obj{"name": "", "price": -1, "stock": 1}, 400)
	})

	mouse := createProduct(t, admin, fmt.Sprintf("E2E Mouse %d", runID), 25.50, 10)
	pad := createProduct(t, admin, fmt.Sprintf("E2E Pad %d", runID), 4.25, 5)

	t.Run("product creation initialises inventory", func(t *testing.T) {
		wantStock(t, mouse, 10, 0)
		p := expect(t, "GET", "/api/products/"+mouse, "", nil, 200)
		if !near(num(p["price"]), 25.50) || num(p["stock"]) != 10 {
			t.Fatalf("product = %v", p)
		}
	})

	t.Run("cart uses catalogue name and price", func(t *testing.T) {
		expect(t, "POST", "/api/cart/items", alice, obj{"product_id": mouse, "quantity": 0}, 400)
		expect(t, "POST", "/api/cart/items", alice, obj{"product_id": "00000000-0000-0000-0000-000000000000", "quantity": 1}, 404)
		addToCart(t, alice, mouse, 1)
		cart := addToCart(t, alice, mouse, 1)
		items := cart["items"].([]any)
		item := items[0].(obj)
		if len(items) != 1 || num(item["quantity"]) != 2 || !near(num(item["price"]), 25.50) || str(item["name"]) == "" {
			t.Fatalf("cart = %v", cart)
		}
		if !near(num(cart["total"]), 51.00) {
			t.Fatalf("cart total = %v, want 51.00", cart["total"])
		}
	})

	var orderID string
	t.Run("checkout reserves stock and creates payment with order total", func(t *testing.T) {
		order := expect(t, "POST", "/api/orders", alice, obj{"shipping_address": "1 Test Street"}, 201)
		orderID = str(order["id"])
		if order["status"] != "pending" || !near(num(order["total"]), 51.00) || order["shipping_address"] != "1 Test Street" {
			t.Fatalf("order = %v", order)
		}
		if cart := expect(t, "GET", "/api/cart", alice, nil, 200); len(cart["items"].([]any)) != 0 {
			t.Fatalf("cart not cleared: %v", cart)
		}
		wantStock(t, mouse, 8, 2)

		payment := waitForPayment(t, alice, orderID)
		if !near(num(payment["amount"]), 51.00) || payment["status"] != "pending" {
			t.Fatalf("payment = %v", payment)
		}
		// POST /api/payments is idempotent and ignores any client amount.
		again := expect(t, "POST", "/api/payments", alice, obj{"order_id": orderID, "amount": 0.01}, 201)
		if again["id"] != payment["id"] || !near(num(again["amount"]), 51.00) {
			t.Fatalf("second payment = %v, want same as %v", again, payment)
		}
		orders := expect(t, "GET", "/api/orders", alice, nil, 200)
		first := orders["orders"].([]any)[0].(obj)
		if first["id"] != orderID || len(first["items"].([]any)) != 1 {
			t.Fatalf("order list = %v", orders)
		}
	})

	t.Run("users cannot see each other's orders or payments", func(t *testing.T) {
		expect(t, "GET", "/api/orders/"+orderID, bob, nil, 404)
		expect(t, "GET", "/api/payments/order/"+orderID, bob, nil, 404)
		expect(t, "POST", "/api/payments", bob, obj{"order_id": orderID}, 404)
		expect(t, "POST", "/api/orders/"+orderID+"/cancel", bob, nil, 404)
		expect(t, "GET", "/api/orders/"+orderID, admin, nil, 200)
	})

	t.Run("payment completion confirms order; shipping commits stock", func(t *testing.T) {
		payment := waitForPayment(t, alice, orderID)
		expect(t, "PUT", "/api/payments/"+str(payment["id"])+"/status", admin, obj{"status": "succeeded"}, 400)
		expect(t, "PUT", "/api/payments/"+str(payment["id"])+"/status", admin, obj{"status": "completed"}, 200)
		waitOrderStatus(t, alice, orderID, "confirmed")
		expect(t, "PUT", "/api/payments/"+str(payment["id"])+"/status", admin, obj{"status": "failed"}, 409)

		expect(t, "PUT", "/api/orders/"+orderID+"/status", admin, obj{"status": "delivered"}, 409) // must ship first
		expect(t, "PUT", "/api/orders/"+orderID+"/status", admin, obj{"status": "paid"}, 400)
		expect(t, "PUT", "/api/orders/"+orderID+"/status", admin, obj{"status": "shipped"}, 200)
		wantStock(t, mouse, 8, 0)
		expect(t, "PUT", "/api/orders/"+orderID+"/status", admin, obj{"status": "delivered"}, 200)
		expect(t, "POST", "/api/orders/"+orderID+"/cancel", alice, nil, 409)
	})

	t.Run("cancelling releases the exact reserved quantity", func(t *testing.T) {
		addToCart(t, alice, mouse, 3)
		order := expect(t, "POST", "/api/orders", alice, nil, 201)
		wantStock(t, mouse, 5, 3)
		expect(t, "POST", "/api/orders/"+str(order["id"])+"/cancel", alice, nil, 200)
		wantStock(t, mouse, 8, 0)
		expect(t, "POST", "/api/orders/"+str(order["id"])+"/cancel", alice, nil, 200) // idempotent
		wantStock(t, mouse, 8, 0)
	})

	t.Run("failed payment cancels order and releases stock", func(t *testing.T) {
		addToCart(t, alice, pad, 2)
		order := expect(t, "POST", "/api/orders", alice, nil, 201)
		wantStock(t, pad, 3, 2)
		payment := waitForPayment(t, alice, str(order["id"]))
		expect(t, "PUT", "/api/payments/"+str(payment["id"])+"/status", admin, obj{"status": "failed"}, 200)
		waitOrderStatus(t, alice, str(order["id"]), "cancelled")
		wantStock(t, pad, 5, 0)
	})

	t.Run("insufficient stock rolls back every reservation", func(t *testing.T) {
		addToCart(t, alice, pad, 2)   // reservable
		addToCart(t, alice, mouse, 9) // only 8 available
		expect(t, "POST", "/api/orders", alice, nil, 409)
		wantStock(t, pad, 5, 0)
		wantStock(t, mouse, 8, 0)
		expect(t, "DELETE", "/api/cart", alice, nil, 200)
	})

	t.Run("concurrent checkouts: saga cancels the order that loses the race", func(t *testing.T) {
		scarce := createProduct(t, admin, fmt.Sprintf("E2E Scarce %d", runID), 10.00, 3)
		buyers := []string{auth(t, fmt.Sprintf("carol-%d@e2e.test", runID)), auth(t, fmt.Sprintf("dave-%d@e2e.test", runID))}
		for _, b := range buyers {
			addToCart(t, b, scarce, 3)
		}
		type result struct {
			code  int
			order obj
		}
		results := make(chan result, len(buyers))
		for _, b := range buyers {
			go func(token string) {
				code, o := call(t, "POST", "/api/orders", token, nil)
				results <- result{code, o}
			}(b)
		}
		var orders []string
		for range buyers {
			r := <-results
			switch r.code {
			case 201:
				orders = append(orders, str(r.order["id"]))
			case 409: // rejected by the stock pre-check
			default:
				t.Fatalf("checkout = %d: %v", r.code, r.order)
			}
		}
		if len(orders) == 0 {
			t.Fatal("no checkout succeeded")
		}
		// Exactly one order may hold the 3 units; any other is cancelled by the
		// inventory.reservation_failed event and never gets a payment.
		wantStock(t, scarce, 0, 3)
		live := 0
		for _, id := range orders {
			for i := 0; i < 100; i++ {
				o := expect(t, "GET", "/api/orders/"+id, admin, nil, 200)
				if o["status"] == "cancelled" {
					expect(t, "GET", "/api/payments/order/"+id, admin, nil, 404)
					break
				}
				if code, _ := call(t, "GET", "/api/payments/order/"+id, admin, nil); code == 200 {
					live++
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		if live != 1 {
			t.Fatalf("%d orders hold stock, want exactly 1", live)
		}
	})

	t.Run("price changes apply at checkout", func(t *testing.T) {
		addToCart(t, alice, pad, 1)
		expect(t, "PUT", "/api/products/"+pad, admin, obj{"price": 6.00}, 200)
		order := expect(t, "POST", "/api/orders", alice, nil, 201)
		if !near(num(order["total"]), 6.00) {
			t.Fatalf("order total = %v, want 6.00", order["total"])
		}
	})

	t.Run("deleted products disappear and cannot be bought", func(t *testing.T) {
		expect(t, "PUT", "/api/inventory/"+mouse, admin, obj{"quantity": -1}, 400)
		expect(t, "PUT", "/api/inventory/"+mouse, admin, obj{"quantity": 20}, 200)
		wantStock(t, mouse, 20, 0)
		addToCart(t, bob, mouse, 1)
		expect(t, "DELETE", "/api/products/"+mouse, admin, nil, 200)
		expect(t, "GET", "/api/products/"+mouse, "", nil, 404)
		expect(t, "POST", "/api/cart/items", alice, obj{"product_id": mouse, "quantity": 1}, 409)
		expect(t, "POST", "/api/orders", bob, nil, 409) // item in cart is no longer available
	})

	t.Run("empty cart checkout", func(t *testing.T) {
		expect(t, "DELETE", "/api/cart", bob, nil, 200)
		expect(t, "POST", "/api/orders", bob, nil, 400)
	})
}
