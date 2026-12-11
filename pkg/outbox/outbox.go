// Package outbox implements the transactional outbox pattern: events are
// written to an "outbox" table in the same database transaction as the state
// change they describe, and a relay publishes them to Kafka afterwards.
// An event is therefore published if and only if its transaction commits.
//
// It also provides MarkProcessed, an inbox table that lets consumers ignore
// redelivered events (Kafka delivers at least once).
package outbox

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	kafkago "github.com/segmentio/kafka-go"

	"github.com/ayushdevani/forgecart/pkg/kafka"
)

// Schema creates the outbox and processed_events tables.
const Schema = `
CREATE TABLE IF NOT EXISTS outbox (
    id         BIGSERIAL PRIMARY KEY,
    topic      TEXT NOT NULL,
    key        TEXT NOT NULL,
    payload    JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE IF NOT EXISTS processed_events (
    event_key    TEXT PRIMARY KEY,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);`

// Execer is satisfied by pgx.Tx, *pgxpool.Pool and *pgx.Conn.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Message is an event to publish.
type Message struct {
	Topic string
	Key   string
	Type  string
	Data  any
}

// Add stores messages in the outbox. Call it inside the transaction that makes
// the state change.
func Add(ctx context.Context, tx Execer, msgs ...Message) error {
	for _, m := range msgs {
		payload, err := json.Marshal(kafka.Event{Type: m.Type, Data: m.Data, Timestamp: time.Now().UTC()})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO outbox (topic, key, payload) VALUES ($1, $2, $3)`, m.Topic, m.Key, payload); err != nil {
			return err
		}
	}
	return nil
}

// MarkProcessed records that the event identified by key was handled. It
// returns false if it had already been recorded (a redelivery). Call it inside
// the transaction that applies the event's effects.
func MarkProcessed(ctx context.Context, tx Execer, key string) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO processed_events (event_key) VALUES ($1) ON CONFLICT DO NOTHING`, key)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// Writer publishes messages (implemented by *kafka.Producer).
type Writer interface {
	WriteMessages(ctx context.Context, msgs ...kafkago.Message) error
}

// Relay moves events from the outbox to Kafka.
type Relay struct {
	pool      *pgxpool.Pool
	writer    Writer
	batchSize int
	interval  time.Duration
}

func NewRelay(pool *pgxpool.Pool, writer Writer) *Relay {
	return &Relay{pool: pool, writer: writer, batchSize: 200, interval: 50 * time.Millisecond}
}

// EnsureSchema creates the outbox tables.
func EnsureSchema(ctx context.Context, db Execer) error {
	_, err := db.Exec(ctx, Schema)
	return err
}

// Run publishes pending events until ctx is cancelled.
func (r *Relay) Run(ctx context.Context) {
	backoff := time.Second
	for {
		n, err := r.publishBatch(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("outbox relay: %v (retrying in %s)", err, backoff)
			if !wait(ctx, backoff) {
				return
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		if n == r.batchSize {
			continue // more waiting
		}
		if !wait(ctx, r.interval) {
			return
		}
	}
}

// publishBatch publishes the oldest pending events and deletes them once Kafka
// has acknowledged them. Rows are locked so that several replicas can run
// relays without publishing an event twice.
func (r *Relay) publishBatch(ctx context.Context) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, topic, key, payload FROM outbox
			ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, r.batchSize)
		if err != nil {
			return err
		}
		var ids []int64
		var msgs []kafkago.Message
		for rows.Next() {
			var id int64
			var topic, key string
			var payload []byte
			if err := rows.Scan(&id, &topic, &key, &payload); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
			msgs = append(msgs, kafkago.Message{Topic: topic, Key: []byte(key), Value: payload})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(msgs) == 0 {
			return nil
		}
		if err := r.writer.WriteMessages(ctx, msgs...); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM outbox WHERE id = ANY($1)`, ids); err != nil {
			return err
		}
		n = len(msgs)
		return nil
	})
	return n, err
}

func wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
