package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	httpSwagger "github.com/swaggo/http-swagger"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/config"
	"github.com/ayushdevani/forgecart/pkg/health"
	authMw "github.com/ayushdevani/forgecart/pkg/middleware"
	"github.com/ayushdevani/forgecart/services/api-gateway/handlers"

	_ "github.com/ayushdevani/forgecart/services/api-gateway/docs"
)

// @title           ForgeCart API
// @version         1.1
// @description     E-commerce microservices backend API. This gateway routes requests to individual microservices via gRPC.
// @description
// @description     ## Architecture
// @description     - **user-service**: Authentication and user management
// @description     - **product-service**: Product catalog management
// @description     - **cart-service**: Shopping cart operations
// @description     - **order-service**: Order processing (checkout orchestration)
// @description     - **payment-service**: Payment processing
// @description     - **inventory-service**: Stock management (reserve / release / commit)
// @description
// @description     Errors are returned as `{"error": "message"}`.

// @BasePath        /

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Enter your JWT token with the `Bearer ` prefix, e.g. `Bearer eyJhbGciOiJIUzI1NiIs...`

func main() {
	port := config.GetEnv("API_GATEWAY_PORT", "8080")
	jwtSecret := config.GetEnv("JWT_SECRET", "super-secret-jwt-key")

	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		resp, err := http.Get("http://localhost:" + port + "/health")
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		os.Exit(0)
	}

	var conns []*grpc.ClientConn
	connect := func(env, def string) *grpc.ClientConn {
		addr := config.GetEnv(env, def)
		conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			log.Fatalf("Failed to create client for %s: %v", addr, err)
		}
		log.Printf("Using %s at %s", env, addr)
		conns = append(conns, conn)
		return conn
	}

	c := &handlers.Clients{
		User:      gen.NewUserServiceClient(connect("USER_SERVICE_ADDR", "localhost:50051")),
		Product:   gen.NewProductServiceClient(connect("PRODUCT_SERVICE_ADDR", "localhost:50052")),
		Cart:      gen.NewCartServiceClient(connect("CART_SERVICE_ADDR", "localhost:50053")),
		Order:     gen.NewOrderServiceClient(connect("ORDER_SERVICE_ADDR", "localhost:50054")),
		Payment:   gen.NewPaymentServiceClient(connect("PAYMENT_SERVICE_ADDR", "localhost:50055")),
		Inventory: gen.NewInventoryServiceClient(connect("INVENTORY_SERVICE_ADDR", "localhost:50056")),
	}
	defer func() {
		for _, conn := range conns {
			conn.Close()
		}
	}()

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(corsMiddleware(strings.Split(config.GetEnv("CORS_ORIGINS", "*"), ",")))

	r.Get("/health", health.Handler("api-gateway"))
	r.Get("/swagger/*", httpSwagger.Handler(httpSwagger.URL("/swagger/doc.json")))

	// Public routes
	r.Post("/api/auth/register", handlers.Register(c.User))
	r.Post("/api/auth/login", handlers.Login(c.User))
	r.Get("/api/products", handlers.ListProducts(c.Product, c.Inventory))
	r.Get("/api/products/{id}", handlers.GetProduct(c.Product, c.Inventory))
	r.Get("/api/inventory/{productId}", handlers.GetStock(c.Inventory))

	// Authenticated routes
	r.Group(func(r chi.Router) {
		r.Use(authMw.Auth(jwtSecret))

		r.Get("/api/users/me", handlers.Me(c.User))

		r.Get("/api/cart", handlers.GetCart(c.Cart))
		r.Delete("/api/cart", handlers.ClearCart(c.Cart))
		r.Post("/api/cart/items", handlers.AddToCart(c.Cart))
		r.Delete("/api/cart/items/{productId}", handlers.RemoveFromCart(c.Cart))

		r.Post("/api/orders", handlers.CreateOrder(c.Order))
		r.Get("/api/orders", handlers.ListOrders(c.Order))
		r.Get("/api/orders/{id}", handlers.GetOrder(c.Order))
		r.Post("/api/orders/{id}/cancel", handlers.CancelOrder(c.Order))

		r.Post("/api/payments", handlers.CreatePayment(c.Payment))
		r.Get("/api/payments/order/{orderId}", handlers.GetPayment(c.Payment))

		// Admin-only routes
		r.Group(func(r chi.Router) {
			r.Use(authMw.RequireAdmin)

			r.Post("/api/products", handlers.CreateProduct(c.Product, c.Inventory))
			r.Put("/api/products/{id}", handlers.UpdateProduct(c.Product, c.Inventory))
			r.Delete("/api/products/{id}", handlers.DeleteProduct(c.Product))
			r.Put("/api/inventory/{productId}", handlers.UpdateStock(c.Inventory))
			r.Put("/api/orders/{id}/status", handlers.UpdateOrderStatus(c.Order))
			r.Put("/api/payments/{id}/status", handlers.UpdatePaymentStatus(c.Payment))
		})
	})

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		log.Println("Shutting down API Gateway...")
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("Graceful shutdown failed: %v", err)
		}
	}()

	log.Printf("API Gateway starting on port %s", port)
	log.Printf("Swagger UI available at http://localhost:%s/swagger/index.html", port)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("Server error: %v", err)
	}
}

// corsMiddleware allows the configured origins ("*" allows any origin).
// Authentication uses bearer tokens, not cookies, so credentials are not allowed.
func corsMiddleware(allowedOrigins []string) func(http.Handler) http.Handler {
	allowAll := false
	allowed := map[string]bool{}
	for _, o := range allowedOrigins {
		o = strings.TrimSpace(o)
		if o == "*" {
			allowAll = true
		} else if o != "" {
			allowed[o] = true
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if allowAll {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			} else if origin != "" && allowed[origin] {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Add("Vary", "Origin")
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			w.Header().Set("Access-Control-Max-Age", "600")

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
