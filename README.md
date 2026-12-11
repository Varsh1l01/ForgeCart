# ForgeCart

An **e-commerce microservices backend** built with Go, gRPC, PostgreSQL, Redis and Apache Kafka.

![Go](https://img.shields.io/badge/Go-1.24-00ADD8?style=flat&logo=go)
![Docker](https://img.shields.io/badge/Docker-Compose-2496ED?style=flat&logo=docker)
![gRPC](https://img.shields.io/badge/gRPC-Protocol-244C5A?style=flat&logo=grpc)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-15-4169E1?style=flat&logo=postgresql)
![Redis](https://img.shields.io/badge/Redis-7-DC382D?style=flat&logo=redis)
![Kafka](https://img.shields.io/badge/Kafka-7.5-231F20?style=flat&logo=apache-kafka)

---

## Architecture

Seven Go services, each in its own container and owning its own data store, sit behind a REST API gateway.
The gateway authenticates requests (JWT) and translates REST/JSON into gRPC calls. The checkout path is
synchronous gRPC orchestrated by the order service; side-effects (e-mails) are event-driven through Kafka.

![Architecture diagram](./diagram.png)

### Checkout flow

1. `POST /api/orders` → **order-service** reads the cart and **re-prices every item from product-service**.
2. The order and its items are stored in one transaction (`pending`).
3. **inventory-service** reserves stock per item (one reservation row per order line). If any item fails,
   *all* reservations of the order are released and the order is cancelled.
4. The cart is cleared, a pending **payment** for the order total is created, and `order.created` is published.
5. Completing the payment confirms the order; a failed payment cancels it and releases stock.
   Shipping the order commits (consumes) the reserved stock.

---

## Services

| Service | Port | Responsibility | Data store |
|---------|------|----------------|------------|
| **API Gateway** | 8080 | REST API, JWT auth, admin authorisation, ownership checks, CORS, Swagger | — |
| **User Service** | 50051 | Registration, login, JWT issuing, profiles | PostgreSQL `users_db` |
| **Product Service** | 50052 | Product catalogue (soft delete) | PostgreSQL `products_db` |
| **Cart Service** | 50053 | Per-user carts priced from the catalogue | Redis |
| **Order Service** | 50054 | Checkout orchestration, order lifecycle | PostgreSQL `orders_db` |
| **Payment Service** | 50055 | One idempotent payment per order | PostgreSQL `payments_db` |
| **Inventory Service** | 50056 | Stock reserve / release / commit | PostgreSQL `inventory_db` |
| **Notification Service** | — | E-mails from Kafka events (SMTP or log) | — |

Every gRPC service implements the standard gRPC health-checking protocol, shuts down gracefully and applies
its own SQL migrations on start-up.

---

## Quick start

Prerequisites: **Docker** with Docker Compose. (Go 1.24+, Make and Buf only for development.)

```bash
git clone https://github.com/Varsh1l01/ForgeCart.git
cd ForgeCart
cp .env.example .env        # set JWT_SECRET; ADMIN_EMAILS bootstraps the first admin
make up                     # builds images one at a time, then starts everything
docker compose ps           # all services should become "healthy"
```

Without Make: `docker compose build <service>` for each service, then `docker compose up -d`.

| URL | |
|-----|--|
| http://localhost:8080 | API Gateway |
| http://localhost:8080/swagger/index.html | Swagger UI |
| http://localhost:8090 | Kafka UI |
| http://localhost:8080/health | Health check |

> If ports 5432 / 6379 / 8080 / 8090 are already used on your machine, create a `docker-compose.override.yml`
> (git-ignored) that remaps the host ports, e.g. `ports: !override ["8081:8080"]` for `api-gateway`.

### First steps

```bash
# 1. Register the admin (its e-mail must be in ADMIN_EMAILS)
curl -X POST localhost:8080/api/auth/register -H 'Content-Type: application/json' \
  -d '{"email":"admin@forgecart.local","password":"password123","first_name":"Admin","last_name":"User"}'

# 2. Create a product (inventory is initialised with "stock")
curl -X POST localhost:8080/api/products -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"Wireless Mouse","price":29.99,"stock":100}'

# 3. As a customer: add to cart, check out, look at the payment
curl -X POST localhost:8080/api/cart/items -H "Authorization: Bearer $TOKEN" -d '{"product_id":"<id>","quantity":2}'
curl -X POST localhost:8080/api/orders     -H "Authorization: Bearer $TOKEN" -d '{"shipping_address":"1 Main St"}'
curl localhost:8080/api/payments/order/<order-id> -H "Authorization: Bearer $TOKEN"
```

---

## REST API

Errors are always JSON: `{"error": "message"}`. Full schemas are in Swagger.

| Method | Path | Access |
|--------|------|--------|
| POST | `/api/auth/register`, `/api/auth/login` | public |
| GET | `/api/products`, `/api/products/{id}`, `/api/inventory/{productId}` | public |
| GET | `/api/users/me` | user |
| GET / DELETE | `/api/cart` | user |
| POST / DELETE | `/api/cart/items`, `/api/cart/items/{productId}` | user |
| POST / GET | `/api/orders`, `/api/orders/{id}` | user (own orders) |
| POST | `/api/orders/{id}/cancel` | user (own orders) |
| POST / GET | `/api/payments`, `/api/payments/order/{orderId}` | user (own orders) |
| POST / PUT / DELETE | `/api/products`, `/api/products/{id}` | admin |
| PUT | `/api/inventory/{productId}` | admin |
| PUT | `/api/orders/{id}/status` | admin |
| PUT | `/api/payments/{id}/status` | admin (stands in for a payment-provider webhook) |

Order lifecycle: `pending → confirmed → shipped → delivered`, with `pending|confirmed → cancelled`.
Payment lifecycle: `pending → completed | failed`.

---

## Configuration

| Variable | Description | Default |
|----------|-------------|---------|
| `JWT_SECRET` | HMAC key for JWTs (gateway + user-service) | `super-secret-jwt-key` (dev only) |
| `ADMIN_EMAILS` | Comma-separated e-mails that register as admin | empty |
| `CORS_ORIGINS` | Allowed browser origins (`*` = any) | `*` |
| `SMTP_ENABLED` | `true` sends e-mail; otherwise e-mails are logged | `false` |
| `SMTP_HOST` / `SMTP_PORT` | SMTP server | `smtp.mailtrap.io` / `587` |
| `SMTP_USERNAME` / `SMTP_PASSWORD` | SMTP credentials | — |
| `EMAIL_FROM` | Sender address | `noreply@forgecart.local` |
| `KAFKA_TOPIC` | Event topic | `notifications` |

---

## Testing

```bash
make test                         # unit tests (all modules)
make e2e                          # end-to-end tests against the running stack
make loadtest                     # k6 load test: 300 virtual users, zero-error threshold
VUS=50 DURATION=30s make loadtest
```

Latency limits are opt-in (`P95_READ_MS=500 P95_CHECKOUT_MS=1500 make loadtest`), because they depend on the host.

**Measured locally** (whole stack + k6 on one laptop, Docker VM with 4 GB RAM / 12 vCPU, 300 virtual users for 2 min):
44,551 requests, **0 failed**, 44,244/44,244 checks passed (7,374 completed checkouts, every payment equal to its
order total); p95 latency 2.7 s for reads and 3.3 s for checkout, with the VM CPU-saturated.

The end-to-end suite covers registration/validation, admin and ownership guards, catalogue pricing in the
cart, checkout, stock reservation/release/commit, partial-reservation rollback, payment idempotency, payment
completion/failure and soft-deleted products.

---

## Development

```bash
make infra-up        # Postgres, Redis, Kafka only
make run-user        # run a service locally (run-product, run-cart, ...)
make proto           # regenerate gRPC code after editing proto/*.proto
make proto-lint      # buf lint
make swagger         # regenerate Swagger docs
make logs SERVICE=notification-service
```

## Monitoring

- **Kafka UI** (http://localhost:8090): topics, messages and consumer lag for `notifications`.
- `docker compose ps` shows health of every service (gRPC health checks).
- `docker compose logs -f notification-service` shows e-mails when SMTP is disabled.

## Known limitations

- Payments are recorded, not captured: there is no payment-provider (e.g. Stripe) integration yet; the admin
  status endpoint stands in for the provider's webhook.
- Internal gRPC traffic is plaintext; terminate TLS at a load balancer and use mTLS inside production networks.
- Kafka events are published after the database commit without an outbox, so an event can be lost if Kafka is
  down for longer than the retry window (notifications only; business data is unaffected).
- No rate limiting on login/registration yet.
