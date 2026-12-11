package kafka

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"
	"time"

	"github.com/segmentio/kafka-go"
)

// EnsureTopics creates the given topics if they do not exist yet, retrying
// until the broker is reachable or ctx expires.
func EnsureTopics(ctx context.Context, brokers []string, partitions int, topics ...string) error {
	delay := time.Second
	for {
		err := createTopics(brokers[0], partitions, topics)
		if err == nil {
			return nil
		}
		log.Printf("Waiting for Kafka to create topics: %v", err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("creating topics: %w", err)
		case <-time.After(delay):
		}
		if delay < 10*time.Second {
			delay *= 2
		}
	}
}

func createTopics(broker string, partitions int, topics []string) error {
	conn, err := kafka.Dial("tcp", broker)
	if err != nil {
		return err
	}
	defer conn.Close()
	controller, err := conn.Controller()
	if err != nil {
		return err
	}
	cc, err := kafka.Dial("tcp", net.JoinHostPort(controller.Host, strconv.Itoa(controller.Port)))
	if err != nil {
		return err
	}
	defer cc.Close()

	configs := make([]kafka.TopicConfig, 0, len(topics))
	for _, t := range topics {
		configs = append(configs, kafka.TopicConfig{Topic: t, NumPartitions: partitions, ReplicationFactor: 1})
	}
	err = cc.CreateTopics(configs...)
	if errors.Is(err, kafka.TopicAlreadyExists) {
		return nil
	}
	return err
}
