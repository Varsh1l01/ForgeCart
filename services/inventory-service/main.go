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
	"github.com/ayushdevani/forgecart/services/inventory-service/handler"
	"github.com/ayushdevani/forgecart/services/inventory-service/repository"
	"github.com/ayushdevani/forgecart/services/inventory-service/service"
)

// partitions per topic; one consumer per partition processes them in parallel.
const partitions = 3

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
	port := config.GetEnv("INVENTORY_SERVICE_PORT", "50056")
	grpcserver.HandleHealthcheck(port)

	dbURL := config.GetEnv("INVENTORY_DB_URL", "postgres://forgecart:forgecart_pass@localhost:15435/inventory_db?sslmode=disable")

	repo, err := repository.NewInventoryRepository(dbURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer repo.Close()
	if err := repo.Migrate(context.Background(), migrations); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	svc := service.NewInventoryService(repo)
	h := handler.NewInventoryHandler(svc)

	// Event-driven reservations: consume order events, publish results via the outbox.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	brokers := strings.Split(config.GetEnv("KAFKA_BROKERS", "localhost:9092"), ",")
	if err := kafka.EnsureTopics(ctx, brokers, partitions, kafka.AllTopics...); err != nil {
		log.Fatalf("Kafka: %v", err)
	}
	producer := kafka.NewProducer(brokers)
	defer producer.Close()
	go outbox.NewRelay(repo.Pool(), producer).Run(ctx)
	go kafka.ConsumeGroup(ctx, brokers, "inventory-service", partitions, handler.NewEventHandler(repo).Handle, kafka.TopicOrders)

	grpcserver.Serve("Inventory Service", port, func(s *grpc.Server) {
		gen.RegisterInventoryServiceServer(s, h)
	})
}
