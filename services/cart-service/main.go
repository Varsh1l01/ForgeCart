package main

import (
	"log"

	"google.golang.org/grpc"

	"github.com/Varsh1l01/ForgeCart/gen"
	"github.com/Varsh1l01/ForgeCart/pkg/config"
	"github.com/Varsh1l01/ForgeCart/pkg/grpcclient"
	"github.com/Varsh1l01/ForgeCart/pkg/grpcserver"
	"github.com/Varsh1l01/ForgeCart/services/cart-service/handler"
	"github.com/Varsh1l01/ForgeCart/services/cart-service/repository"
	"github.com/Varsh1l01/ForgeCart/services/cart-service/service"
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

	productConn, err := grpcclient.New(productAddr)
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
