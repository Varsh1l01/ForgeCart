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
	"github.com/ayushdevani/forgecart/services/user-service/handler"
	"github.com/ayushdevani/forgecart/services/user-service/repository"
	"github.com/ayushdevani/forgecart/services/user-service/service"
)

//go:embed migrations/*.sql
var migrations embed.FS

const defaultJWTSecret = "super-secret-jwt-key"

func main() {
	port := config.GetEnv("USER_SERVICE_PORT", "50051")
	grpcserver.HandleHealthcheck(port)

	dbURL := config.GetEnv("USER_DB_URL", "postgres://forgecart:forgecart_pass@localhost:15431/users_db?sslmode=disable")
	jwtSecret := config.GetEnv("JWT_SECRET", defaultJWTSecret)
	kafkaBrokers := config.GetEnv("KAFKA_BROKERS", "localhost:9092")
	adminEmails := strings.Split(config.GetEnv("ADMIN_EMAILS", ""), ",")

	if jwtSecret == defaultJWTSecret {
		log.Println("WARNING: JWT_SECRET is the built-in development default; set a strong secret in production")
	}

	repo, err := repository.NewUserRepository(dbURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer repo.Close()
	if err := repo.Migrate(context.Background(), migrations); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	svc := service.NewUserService(repo, jwtSecret, adminEmails)
	h := handler.NewUserHandler(svc)

	// Publish user events (user.registered) from the outbox.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	brokers := strings.Split(kafkaBrokers, ",")
	if err := kafka.EnsureTopics(ctx, brokers, 3, kafka.AllTopics...); err != nil {
		log.Fatalf("Kafka: %v", err)
	}
	producer := kafka.NewProducer(brokers)
	defer producer.Close()
	go outbox.NewRelay(repo.Pool(), producer).Run(ctx)

	grpcserver.Serve("User Service", port, func(s *grpc.Server) {
		gen.RegisterUserServiceServer(s, h)
	})
}
