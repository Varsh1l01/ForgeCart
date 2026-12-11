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
	"github.com/ayushdevani/forgecart/services/payment-service/handler"
	"github.com/ayushdevani/forgecart/services/payment-service/repository"
	"github.com/ayushdevani/forgecart/services/payment-service/service"
)

// partitions per topic; one consumer per partition processes them in parallel.
const partitions = 3

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
	port := config.GetEnv("PAYMENT_SERVICE_PORT", "50055")
	grpcserver.HandleHealthcheck(port)

	dbURL := config.GetEnv("PAYMENT_DB_URL", "postgres://forgecart:forgecart_pass@localhost:15434/payments_db?sslmode=disable")
	kafkaBrokers := config.GetEnv("KAFKA_BROKERS", "localhost:9092")

	addrs := handler.ServiceAddresses{
		Order: config.GetEnv("ORDER_SERVICE_ADDR", "localhost:50054"),
	}

	repo, err := repository.NewPaymentRepository(dbURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer repo.Close()
	if err := repo.Migrate(context.Background(), migrations); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	svc := service.NewPaymentService(repo)
	h, err := handler.NewPaymentHandler(svc, addrs)
	if err != nil {
		log.Fatalf("Failed to connect to services: %v", err)
	}
	defer h.Close()

	// Event-driven payments: create payments from inventory events and publish
	// payment results through the outbox.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	brokers := strings.Split(kafkaBrokers, ",")
	if err := kafka.EnsureTopics(ctx, brokers, partitions, kafka.AllTopics...); err != nil {
		log.Fatalf("Kafka: %v", err)
	}
	producer := kafka.NewProducer(brokers)
	defer producer.Close()
	go outbox.NewRelay(repo.Pool(), producer).Run(ctx)
	go kafka.ConsumeGroup(ctx, brokers, "payment-service", partitions, h.HandleEvent, kafka.TopicInventory)

	log.Printf("Payment Service peers: Order=%s, Kafka=%s", addrs.Order, kafkaBrokers)
	grpcserver.Serve("Payment Service", port, func(s *grpc.Server) {
		gen.RegisterPaymentServiceServer(s, h)
	})
}
