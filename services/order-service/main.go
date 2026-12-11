package main

import (
	"context"
	"embed"
	"log"
	"strings"

	"google.golang.org/grpc"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/config"
	"github.com/ayushdevani/forgecart/pkg/grpcserver"
	"github.com/ayushdevani/forgecart/pkg/kafka"
	"github.com/ayushdevani/forgecart/services/order-service/handler"
	"github.com/ayushdevani/forgecart/services/order-service/repository"
	"github.com/ayushdevani/forgecart/services/order-service/service"
)

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
	port := config.GetEnv("ORDER_SERVICE_PORT", "50054")
	grpcserver.HandleHealthcheck(port)

	dbURL := config.GetEnv("ORDER_DB_URL", "postgres://forgecart:forgecart_pass@localhost:5432/orders_db?sslmode=disable")
	kafkaBrokers := config.GetEnv("KAFKA_BROKERS", "localhost:9092")
	kafkaTopic := config.GetEnv("KAFKA_TOPIC", "notifications")

	addrs := handler.ServiceAddresses{
		Cart:      config.GetEnv("CART_SERVICE_ADDR", "localhost:50053"),
		User:      config.GetEnv("USER_SERVICE_ADDR", "localhost:50051"),
		Inventory: config.GetEnv("INVENTORY_SERVICE_ADDR", "localhost:50056"),
		Payment:   config.GetEnv("PAYMENT_SERVICE_ADDR", "localhost:50055"),
		Product:   config.GetEnv("PRODUCT_SERVICE_ADDR", "localhost:50052"),
	}

	repo, err := repository.NewOrderRepository(dbURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer repo.Close()
	if err := repo.Migrate(context.Background(), migrations); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	var producer *kafka.Producer
	if kafkaBrokers != "" {
		producer = kafka.NewProducer(strings.Split(kafkaBrokers, ","), kafkaTopic)
		defer producer.Close()
		log.Printf("Kafka producer connected to %s", kafkaBrokers)
	}

	svc := service.NewOrderService(repo)
	h, err := handler.NewOrderHandler(svc, addrs, producer)
	if err != nil {
		log.Fatalf("Failed to connect to services: %v", err)
	}
	defer h.Close()

	log.Printf("Order Service peers: Cart=%s, User=%s, Inventory=%s, Payment=%s, Product=%s",
		addrs.Cart, addrs.User, addrs.Inventory, addrs.Payment, addrs.Product)
	grpcserver.Serve("Order Service", port, func(s *grpc.Server) {
		gen.RegisterOrderServiceServer(s, h)
	})
}
