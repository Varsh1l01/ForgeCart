package kafka

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/segmentio/kafka-go"
)

// Consumer reads one or more topics as part of a consumer group.
// Offsets are committed only after the handler has processed a message
// (at-least-once delivery), so handlers must be idempotent.
type Consumer struct {
	reader *kafka.Reader
	group  string
}

type Handler func(ctx context.Context, event Event) error

// handlerAttempts is how often a failing message is retried before it is
// logged and skipped, so one bad message cannot block the partition forever.
const handlerAttempts = 8

func NewConsumer(brokers []string, groupID string, topics ...string) *Consumer {
	return &Consumer{
		group: groupID,
		reader: kafka.NewReader(kafka.ReaderConfig{
			Brokers:        brokers,
			GroupID:        groupID,
			GroupTopics:    topics,
			MinBytes:       1,
			MaxBytes:       10e6,
			MaxWait:        500 * time.Millisecond,
			CommitInterval: 200 * time.Millisecond,
			StartOffset:    kafka.FirstOffset,
		}),
	}
}

// Consume processes events until ctx is cancelled.
func (c *Consumer) Consume(ctx context.Context, handler Handler) error {
	backoff := time.Second
	for {
		msg, err := c.reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("[%s] error fetching message (retrying in %s): %v", c.group, backoff, err)
			if !sleep(ctx, backoff) {
				return ctx.Err()
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second

		var event Event
		if err := json.Unmarshal(msg.Value, &event); err != nil {
			log.Printf("[%s] skipping malformed message on %s: %v", c.group, msg.Topic, err)
		} else {
			c.handle(ctx, handler, event)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := c.reader.CommitMessages(ctx, msg); err != nil && ctx.Err() == nil {
			log.Printf("[%s] commit failed: %v", c.group, err)
		}
	}
}

func (c *Consumer) handle(ctx context.Context, handler Handler, event Event) {
	delay := 200 * time.Millisecond
	for attempt := 1; ; attempt++ {
		err := handler(ctx, event)
		if err == nil {
			return
		}
		if attempt == handlerAttempts {
			log.Printf("[%s] giving up on %s after %d attempts: %v", c.group, event.Type, attempt, err)
			return
		}
		log.Printf("[%s] error handling %s (attempt %d, retrying): %v", c.group, event.Type, attempt, err)
		if !sleep(ctx, delay) {
			return
		}
		if delay < 10*time.Second {
			delay *= 2
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (c *Consumer) Close() error {
	return c.reader.Close()
}

// ConsumeGroup runs n consumers in the same group so that up to n partitions
// are processed in parallel (events with the same key stay on one partition
// and therefore stay ordered). It blocks until ctx is cancelled.
func ConsumeGroup(ctx context.Context, brokers []string, groupID string, n int, handler Handler, topics ...string) {
	done := make(chan struct{}, n)
	for i := 0; i < n; i++ {
		c := NewConsumer(brokers, groupID, topics...)
		go func() {
			defer func() { c.Close(); done <- struct{}{} }()
			c.Consume(ctx, handler)
		}()
	}
	for i := 0; i < n; i++ {
		<-done
	}
}
