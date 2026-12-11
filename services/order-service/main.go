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
	"github.com/ayushdevani/forgecart/pkg/outbox"
	"github.com/ayushdevani/forgecart/services/order-service/handler"
	"github.com/ayushdevani/forgecart/services/order-service/repository"
	"github.com/ayushdevani/forgecart/services/order-service/service"
)

// partitions per topic; one consumer per partition processes them in parallel.
const partitions = 3

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
	port := config.GetEnv("ORDER_SERVICE_PORT", "50054")
	grpcserver.HandleHealthcheck(port)

	dbURL := config.GetEnv("ORDER_DB_URL", "postgres://forgecart:forgecart_pass@localhost:15433/orders_db?sslmode=disable")
	kafkaBrokers := config.GetEnv("KAFKA_BROKERS", "localhost:9092")

	addrs := handler.ServiceAddresses{
		Cart:      config.GetEnv("CART_SERVICE_ADDR", "localhost:50053"),
		Inventory: config.GetEnv("INVENTORY_SERVICE_ADDR", "localhost:50056"),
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

	svc := service.NewOrderService(repo)
	h, err := handler.NewOrderHandler(svc, addrs)
	if err != nil {
		log.Fatalf("Failed to connect to services: %v", err)
	}
	defer h.Close()

	// Event-driven checkout: publish order events from the outbox and react to
	// inventory and payment events.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	brokers := strings.Split(kafkaBrokers, ",")
	if err := kafka.EnsureTopics(ctx, brokers, partitions, kafka.AllTopics...); err != nil {
		log.Fatalf("Kafka: %v", err)
	}
	producer := kafka.NewProducer(brokers)
	defer producer.Close()
	go outbox.NewRelay(repo.Pool(), producer).Run(ctx)
	go kafka.ConsumeGroup(ctx, brokers, "order-service", partitions, h.HandleEvent, kafka.TopicInventory, kafka.TopicPayments)

	log.Printf("Order Service peers: Cart=%s, Inventory=%s, Product=%s, Kafka=%s",
		addrs.Cart, addrs.Inventory, addrs.Product, kafkaBrokers)
	grpcserver.Serve("Order Service", port, func(s *grpc.Server) {
		gen.RegisterOrderServiceServer(s, h)
	})
}
