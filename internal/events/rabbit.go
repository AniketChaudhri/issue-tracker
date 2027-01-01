// Package events publishes and consumes issue events over RabbitMQ.
//
// Topology: producers publish to the "issues" topic exchange with routing key
// "issue.upserted". The durable queue "search-indexer" is bound to it, so the
// message waits there even if the indexer is down.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/domain"
	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	Exchange    = "issues"
	IndexQueue  = "search-indexer"
	RoutingKey  = "issue.upserted"
	bindPattern = "issue.*"
)

// DeclareTopology creates the exchange, queue and binding. Declaring is
// idempotent, so every service does it on startup.
func DeclareTopology(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(Exchange, "topic", true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare exchange: %w", err)
	}
	if _, err := ch.QueueDeclare(IndexQueue, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare queue: %w", err)
	}
	return ch.QueueBind(IndexQueue, bindPattern, Exchange, false, nil)
}

// Publisher keeps one connection and channel, and redials lazily after a failure.
type Publisher struct {
	url  string
	mu   sync.Mutex
	conn *amqp.Connection
	ch   *amqp.Channel
}

func NewPublisher(url string) *Publisher { return &Publisher{url: url} }

func (p *Publisher) channel() (*amqp.Channel, error) {
	if p.ch != nil && !p.ch.IsClosed() {
		return p.ch, nil
	}
	if p.conn == nil || p.conn.IsClosed() {
		conn, err := amqp.DialConfig(p.url, amqp.Config{Dial: amqp.DefaultDial(3 * time.Second)})
		if err != nil {
			return nil, err
		}
		p.conn = conn
	}
	ch, err := p.conn.Channel()
	if err != nil {
		return nil, err
	}
	if err := DeclareTopology(ch); err != nil {
		return nil, err
	}
	// Confirm mode: the broker acks each message once it has taken responsibility for it.
	if err := ch.Confirm(false); err != nil {
		return nil, err
	}
	p.ch = ch
	return ch, nil
}

// Publish sends the event and waits for the broker's confirmation.
func (p *Publisher) Publish(ctx context.Context, e domain.IssueEvent) error {
	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	ch, err := p.channel()
	if err != nil {
		return fmt.Errorf("rabbitmq unavailable: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conf, err := ch.PublishWithDeferredConfirmWithContext(ctx, Exchange, RoutingKey, false, false, amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent, // written to disk by the broker
		MessageId:    fmt.Sprintf("%d-%d", e.IssueID, e.Version),
		Timestamp:    e.OccurredAt,
		Body:         body,
	})
	if err != nil {
		p.ch = nil
		return fmt.Errorf("publish: %w", err)
	}
	ok, err := conf.WaitContext(ctx)
	if err != nil {
		p.ch = nil
		return fmt.Errorf("wait for confirm: %w", err)
	}
	if !ok {
		return fmt.Errorf("broker nacked the message")
	}
	return nil
}

func (p *Publisher) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn != nil {
		p.conn.Close()
	}
}
