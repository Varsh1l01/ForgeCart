package main

import (
	"context"
	"embed"
	"log"

	"google.golang.org/grpc"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/config"
	"github.com/ayushdevani/forgecart/pkg/grpcserver"
	"github.com/ayushdevani/forgecart/services/inventory-service/handler"
	"github.com/ayushdevani/forgecart/services/inventory-service/repository"
	"github.com/ayushdevani/forgecart/services/inventory-service/service"
)

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
	port := config.GetEnv("INVENTORY_SERVICE_PORT", "50056")
	grpcserver.HandleHealthcheck(port)

	dbURL := config.GetEnv("INVENTORY_DB_URL", "postgres://forgecart:forgecart_pass@localhost:5432/inventory_db?sslmode=disable")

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

	grpcserver.Serve("Inventory Service", port, func(s *grpc.Server) {
		gen.RegisterInventoryServiceServer(s, h)
	})
}
