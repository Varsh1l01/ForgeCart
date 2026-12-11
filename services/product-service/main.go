package main

import (
	"context"
	"embed"
	"log"

	"google.golang.org/grpc"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/config"
	"github.com/ayushdevani/forgecart/pkg/grpcserver"
	"github.com/ayushdevani/forgecart/services/product-service/handler"
	"github.com/ayushdevani/forgecart/services/product-service/repository"
	"github.com/ayushdevani/forgecart/services/product-service/service"
)

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
	port := config.GetEnv("PRODUCT_SERVICE_PORT", "50052")
	grpcserver.HandleHealthcheck(port)

	dbURL := config.GetEnv("PRODUCT_DB_URL", "postgres://forgecart:forgecart_pass@localhost:15432/products_db?sslmode=disable")

	repo, err := repository.NewProductRepository(dbURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer repo.Close()
	if err := repo.Migrate(context.Background(), migrations); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	svc := service.NewProductService(repo)
	h := handler.NewProductHandler(svc)

	grpcserver.Serve("Product Service", port, func(s *grpc.Server) {
		gen.RegisterProductServiceServer(s, h)
	})
}
