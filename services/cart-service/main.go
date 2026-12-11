package main

import (
	"log"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/config"
	"github.com/ayushdevani/forgecart/pkg/grpcserver"
	"github.com/ayushdevani/forgecart/services/cart-service/handler"
	"github.com/ayushdevani/forgecart/services/cart-service/repository"
	"github.com/ayushdevani/forgecart/services/cart-service/service"
)

func main() {
	port := config.GetEnv("CART_SERVICE_PORT", "50053")
	grpcserver.HandleHealthcheck(port)

	redisURL := config.GetEnv("REDIS_URL", "localhost:6379")
	productAddr := config.GetEnv("PRODUCT_SERVICE_ADDR", "localhost:50052")

	repo, err := repository.NewCartRepository(redisURL)
	if err != nil {
		log.Fatalf("Failed to connect to Redis: %v", err)
	}
	defer repo.Close()

	productConn, err := grpc.NewClient(productAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("Failed to create product-service client: %v", err)
	}
	defer productConn.Close()

	svc := service.NewCartService(repo, gen.NewProductServiceClient(productConn))
	h := handler.NewCartHandler(svc)

	log.Printf("Cart Service using product-service at %s", productAddr)
	grpcserver.Serve("Cart Service", port, func(s *grpc.Server) {
		gen.RegisterCartServiceServer(s, h)
	})
}
