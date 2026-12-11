package kafka

import (
	"context"
	"encoding/json"
	"time"

	"github.com/segmentio/kafka-go"
)

// Producer writes to any topic; messages with the same key go to the same partition.
type Producer struct {
	writer *kafka.Writer
}

func NewProducer(brokers []string) *Producer {
	return &Producer{
		writer: &kafka.Writer{
			Addr:                   kafka.TCP(brokers...),
			Balancer:               &kafka.Hash{},
			BatchTimeout:           10 * time.Millisecond,
			RequiredAcks:           kafka.RequireAll,
			AllowAutoTopicCreation: true,
		},
	}
}

// WriteMessages writes a batch of messages (each carrying its own topic).
func (p *Producer) WriteMessages(ctx context.Context, msgs ...kafka.Message) error {
	wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return p.writer.WriteMessages(wctx, msgs...)
}

// Publish writes one event directly (no outbox), retrying transient failures.
func (p *Producer) Publish(ctx context.Context, topic, key, eventType string, data interface{}) error {
	value, err := json.Marshal(Event{Type: eventType, Data: data, Timestamp: time.Now().UTC()})
	if err != nil {
		return err
	}
	msg := kafka.Message{Topic: topic, Key: []byte(key), Value: value}
	const attempts = 3
	for attempt := 1; ; attempt++ {
		err = p.WriteMessages(ctx, msg)
		if err == nil || attempt == attempts {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
		}
	}
}

func (p *Producer) Close() error {
	return p.writer.Close()
}
