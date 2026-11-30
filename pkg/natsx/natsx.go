package natsx

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	retryInterval  = 500 * time.Millisecond
	connectTimeout = 2 * time.Second
)

// Connect retries until it holds a connection with JetStream available or ctx
// is done. The returned connection reconnects without limit.
func Connect(ctx context.Context, url, name string) (*nats.Conn, error) {
	for {
		nc, err := connect(ctx, url, name)
		if err == nil {
			return nc, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("nats: not ready: %w", err)
		case <-time.After(retryInterval):
		}
	}
}

func connect(ctx context.Context, url, name string) (*nats.Conn, error) {
	timeout := connectTimeout
	if deadline, ok := ctx.Deadline(); ok {
		timeout = min(timeout, time.Until(deadline))
	}
	if timeout <= 0 {
		return nil, context.DeadlineExceeded
	}
	nc, err := nats.Connect(url,
		nats.Name(name),
		nats.Timeout(timeout),
		nats.MaxReconnects(-1),
	)
	if err != nil {
		return nil, err
	}
	js, err := jetstream.New(nc)
	if err == nil {
		_, err = js.AccountInfo(ctx)
	}
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("jetstream: %w", err)
	}
	return nc, nil
}

func Ready(nc *nats.Conn) error {
	if status := nc.Status(); status != nats.CONNECTED {
		return errors.New("nats: connection is " + status.String())
	}
	return nil
}
