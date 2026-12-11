MODULES := pkg services/api-gateway services/user-service services/product-service services/cart-service \
           services/order-service services/payment-service services/inventory-service services/notification-service
SERVICES := user-service product-service cart-service order-service payment-service inventory-service \
            notification-service api-gateway
GATEWAY_URL ?= http://localhost:8080

.PHONY: proto
proto:
	@echo "Generating Go code from proto files..."
	buf generate
	@echo "Proto generation complete!"

.PHONY: proto-lint
proto-lint:
	buf lint

.PHONY: swagger
swagger:
	@echo "Generating Swagger docs..."
	cd services/api-gateway && swag init -g main.go -o docs --parseDependency --parseInternal
	@echo "Swagger docs generated!"

.PHONY: infra-up
infra-up:
	@echo "Starting infrastructure..."
	docker compose up -d users-db products-db orders-db payments-db inventory-db redis zookeeper kafka kafka-ui
	@echo "Infrastructure started!"
	@echo "Kafka UI: http://localhost:8090"

# Builds images one at a time (parallel Go builds can exhaust memory on small Docker VMs).
.PHONY: build
build:
	@for s in $(SERVICES); do echo "==> building $$s"; docker compose build $$s || exit 1; done

.PHONY: up
up: build
	docker compose up -d

.PHONY: down
down:
	docker compose down

.PHONY: clean
clean:
	docker compose down -v
	@echo "All containers and volumes removed!"

.PHONY: logs
logs:
	docker compose logs -f $(SERVICE)

.PHONY: run-user
run-user:
	cd services/user-service && go run .

.PHONY: run-product
run-product:
	cd services/product-service && go run .

.PHONY: run-cart
run-cart:
	cd services/cart-service && go run .

.PHONY: run-order
run-order:
	cd services/order-service && go run .

.PHONY: run-payment
run-payment:
	cd services/payment-service && go run .

.PHONY: run-inventory
run-inventory:
	cd services/inventory-service && go run .

.PHONY: run-notification
run-notification:
	cd services/notification-service && go run .

.PHONY: run-gateway
run-gateway:
	cd services/api-gateway && go run .

# Unit tests for every module.
.PHONY: test
test:
	@for m in $(MODULES); do (cd $$m && go vet ./... && go test ./...) || exit 1; done

# End-to-end tests against a running stack (needs ADMIN_EMAILS=admin@forgecart.local in .env).
.PHONY: e2e
e2e:
	cd services/api-gateway && FORGECART_URL=$(GATEWAY_URL) go test -tags e2e -count=1 -v ./e2e

# Load test with k6 (runs in Docker inside the gateway's network). Override VUS / DURATION.
.PHONY: loadtest
loadtest:
	docker run --rm -i --network container:$$(docker compose ps -q api-gateway) \
		-e BASE_URL=http://localhost:8080 -e VUS=$${VUS:-300} -e DURATION=$${DURATION:-2m} \
		grafana/k6 run - < scripts/loadtest/k6.js

.PHONY: deps
deps:
	go install github.com/bufbuild/buf/cmd/buf@latest
	go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
	go install github.com/swaggo/swag/cmd/swag@v1.16.6
	@echo "All dependencies installed!"

.PHONY: tidy
tidy:
	@for m in $(MODULES); do (cd $$m && go mod tidy) || exit 1; done

.PHONY: help
help:
	@echo "ForgeCart Makefile Commands:"
	@echo ""
	@echo "  make up             - Build images (one at a time) and start everything"
	@echo "  make down           - Stop everything"
	@echo "  make clean          - Stop and remove all data"
	@echo "  make infra-up       - Start infrastructure only (5 Postgres instances, Redis, Kafka)"
	@echo "  make test           - Run unit tests for all modules"
	@echo "  make e2e            - Run end-to-end tests against the running stack"
	@echo "  make loadtest       - Run the k6 load test (VUS=300 DURATION=2m by default)"
	@echo "  make proto          - Generate Go code from .proto files"
	@echo "  make swagger        - Regenerate Swagger docs"
	@echo "  make run-user       - Run user-service locally (similar targets for other services)"
	@echo "  make deps           - Install development tools"
