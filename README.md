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

Seven Go services, each in its own container, sit behind a REST API gateway. Every stateful service owns a
**dedicated PostgreSQL instance** (or Redis for the cart): no service can read another one's data.
The gateway authenticates requests (JWT) and translates REST/JSON into gRPC. Reads and commands are gRPC;
the **order workflow is event-driven over Apache Kafka** (a choreography saga), and e-mails are sent from the
same events.

![Architecture diagram](./diagram.png)

### Checkout saga (Kafka)

```
POST /api/orders ─► order-service ── order.created ──────────► inventory-service
                    (order + event in one DB tx)               reserves ALL lines in one tx
                                                                    │
         ◄── inventory.reservation_failed (order cancelled) ────────┤
                                                                    └─ inventory.reserved ─► payment-service
                                                                                             creates pending payment
PUT /api/payments/{id}/status ─► payment-service ── payment.completed ─► order-service: confirmed
                                                 └─ payment.failed ────► order-service: cancelled
order.status.updated (cancelled) ─► inventory-service releases stock   (shipped ─► stock consumed)
user/order/payment events ─► notification-service ─► e-mails
```

| Topic | Producer | Consumers (groups) |
|-------|----------|--------------------|
| `order-events` | order-service | inventory-service, notification-service |
| `inventory-events` | inventory-service | order-service, payment-service |
| `payment-events` | payment-service | order-service, notification-service |
| `user-events` | user-service | notification-service |

- **Transactional outbox:** every event is written to an `outbox` table in the same transaction as the state
  change and relayed to Kafka afterwards, so an event is published if and only if its change commits.
- **Ordering & parallelism:** events are keyed by order ID (3 partitions per topic, one consumer per partition),
  so all events of one order are processed in order while different orders are processed in parallel.
- **At-least-once + idempotency:** offsets are committed after processing; consumers are idempotent
  (processed-event table, conditional state transitions, one payment per order).
- **Compensation:** a reservation is all-or-nothing; if it fails the order is cancelled, and cancelling or
  failing payment releases exactly what was reserved.
- `POST /api/orders` does a fast stock pre-check for a friendly `409`; the reservation itself is authoritative.

---

## Services

| Service | Port | Responsibility | Data store |
|---------|------|----------------|------------|
| **API Gateway** | 8080 | REST API, JWT auth, admin authorisation, ownership checks, CORS, Swagger | — |
| **User Service** | 50051 | Registration, login, JWT issuing, profiles | PostgreSQL `users-db` |
| **Product Service** | 50052 | Product catalogue (soft delete) | PostgreSQL `products-db` |
| **Cart Service** | 50053 | Per-user carts priced from the catalogue | Redis |
| **Order Service** | 50054 | Order lifecycle, saga state machine | PostgreSQL `orders-db` |
| **Payment Service** | 50055 | One payment per order, created from events | PostgreSQL `payments-db` |
| **Inventory Service** | 50056 | Atomic stock reservation / release / commit | PostgreSQL `inventory-db` |
| **Notification Service** | — | E-mails from Kafka events (SMTP or log) | — |

Every gRPC service implements the standard gRPC health-checking protocol, shuts down gracefully and applies
its own SQL migrations on start-up. Internal gRPC clients retry `UNAVAILABLE` calls, so redeploying a service
does not surface errors to users.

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

Databases are exposed on host ports 15431–15435 (users, products, orders, payments, inventory).

> If ports 6379 / 8080 / 8090 are already used on your machine, create a `docker-compose.override.yml`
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
| `KAFKA_BROKERS` | Kafka bootstrap servers | `kafka:29092` (in Compose) |

---

## Testing

```bash
make test                         # unit tests (all modules)
make e2e                          # end-to-end tests against the running stack
make loadtest                     # k6 load test: 300 virtual users, zero-error threshold
VUS=50 DURATION=30s make loadtest
```

Latency limits are opt-in (`P95_READ_MS=500 P95_CHECKOUT_MS=1500 make loadtest`), because they depend on the host.

**Measured locally** (whole stack + k6 on one laptop: Docker VM with 4 GB RAM / 12 vCPU, 300 virtual users, 2 min):
126,697 requests at ~760 req/s, **0 failed**; 60,984/60,984 checks passed; 10,164 checkouts completed through the
Kafka saga, each with a payment equal to its order total. p95 latency: 419 ms reads, 583 ms checkout; checkout →
payment ready (saga, end to end): 2.4 s average, 4.4 s p95. Afterwards: every live order had exactly one payment,
reserved stock matched reservations exactly and the outboxes were empty.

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

- **Kafka UI** (http://localhost:8090): the four event topics, their messages and the lag of each
  consumer group (order-, inventory-, payment- and notification-service).
- `docker compose ps` shows health of every service (gRPC health checks).
- `docker compose logs -f notification-service` shows e-mails when SMTP is disabled.

## Known limitations

- Payments are recorded, not captured: there is no payment-provider (e.g. Stripe) integration yet; the admin
  status endpoint stands in for the provider's webhook.
- Internal gRPC traffic is plaintext; terminate TLS at a load balancer and use mTLS inside production networks.
- A payment completed for an order that was cancelled in the meantime is logged as "refund required"; there is
  no automated refund (no payment provider).
- No rate limiting on login/registration yet.
