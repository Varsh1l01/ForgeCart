package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/config"
	"github.com/ayushdevani/forgecart/pkg/grpcclient"
	"github.com/ayushdevani/forgecart/pkg/kafka"
	"github.com/ayushdevani/forgecart/services/notification-service/email"
)

// Notifier turns domain events into e-mails. Events carry user IDs; e-mail
// addresses are looked up from user-service (and cached).
type Notifier struct {
	mail  *email.EmailService
	users gen.UserServiceClient

	mu     sync.Mutex
	emails map[string]string
}

func main() {
	brokers := strings.Split(config.GetEnv("KAFKA_BROKERS", "localhost:9092"), ",")
	groupID := config.GetEnv("KAFKA_GROUP_ID", "notification-service")
	userAddr := config.GetEnv("USER_SERVICE_ADDR", "localhost:50051")

	conn, err := grpcclient.New(userAddr)
	if err != nil {
		log.Fatalf("Failed to create user-service client: %v", err)
	}
	defer conn.Close()

	n := &Notifier{
		mail:   email.NewEmailService(),
		users:  gen.NewUserServiceClient(conn),
		emails: map[string]string{},
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		log.Println("Shutting down Notification Service...")
		cancel()
	}()

	if err := kafka.EnsureTopics(ctx, brokers, 3, kafka.AllTopics...); err != nil {
		log.Fatalf("Kafka: %v", err)
	}
	topics := []string{kafka.TopicUsers, kafka.TopicOrders, kafka.TopicPayments}
	log.Printf("Notification Service started, consuming %v", topics)
	kafka.ConsumeGroup(ctx, brokers, groupID, 3, n.Handle, topics...)
}

// emailFor returns the user's e-mail address, or "" if it cannot be found.
func (n *Notifier) emailFor(ctx context.Context, userID string) (string, error) {
	n.mu.Lock()
	addr, ok := n.emails[userID]
	n.mu.Unlock()
	if ok {
		return addr, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	user, err := n.users.GetUser(cctx, &gen.GetUserRequest{Id: userID})
	if err != nil {
		return "", err // retried by the consumer
	}
	n.mu.Lock()
	n.emails[userID] = user.Email
	n.mu.Unlock()
	return user.Email, nil
}

func (n *Notifier) Handle(ctx context.Context, event kafka.Event) error {
	log.Printf("[EVENT] Type: %s", event.Type)

	switch event.Type {
	case kafka.UserRegistered:
		var e kafka.UserEvent
		if err := event.Decode(&e); err != nil {
			return nil
		}
		return n.mail.SendWelcome(e.Email, e.FirstName)

	case kafka.OrderCreated, kafka.OrderStatusUpdated:
		var e kafka.OrderEvent
		if err := event.Decode(&e); err != nil {
			return nil
		}
		to, err := n.emailFor(ctx, e.UserID)
		if err != nil {
			return err
		}
		if event.Type == kafka.OrderCreated {
			return n.mail.SendOrderConfirmation(to, e.OrderID, e.Total)
		}
		status := e.Status
		if e.Reason != "" {
			status += " (" + e.Reason + ")"
		}
		return n.mail.SendOrderStatusUpdate(to, e.OrderID, status)

	case kafka.PaymentCompleted, kafka.PaymentFailed:
		var e kafka.PaymentEvent
		if err := event.Decode(&e); err != nil {
			return nil
		}
		to, err := n.emailFor(ctx, e.UserID)
		if err != nil {
			return err
		}
		if event.Type == kafka.PaymentCompleted {
			return n.mail.SendPaymentReceipt(to, e.PaymentID, e.OrderID, e.Amount)
		}
		return n.mail.SendPaymentFailed(to, e.OrderID, e.Amount)
	}
	return nil
}
