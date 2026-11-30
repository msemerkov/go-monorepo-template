package natsx_test

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/acme/pkg/natsx"
	"example.com/acme/pkg/testenv"
)

func closedAddr(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestConnect(t *testing.T) {
	url := testenv.URL(t, "TEST_NATS_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	nc, err := natsx.Connect(ctx, url, "alpha")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(nc.Close)

	if nc.Status() != nats.CONNECTED {
		t.Errorf("status = %v, want CONNECTED", nc.Status())
	}
	if err := natsx.Ready(nc); err != nil {
		t.Errorf("Ready = %v, want nil", err)
	}
	if nc.Opts.Name != "alpha" {
		t.Errorf("connection name = %q, want alpha", nc.Opts.Name)
	}
	if nc.Opts.MaxReconnect >= 0 {
		t.Errorf("MaxReconnect = %d, want unlimited (negative)", nc.Opts.MaxReconnect)
	}

	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatalf("JetStream: %v", err)
	}
	if _, err := js.AccountInfo(ctx); err != nil {
		t.Errorf("JetStream account info: %v", err)
	}
}

func TestReadyAfterClose(t *testing.T) {
	url := testenv.URL(t, "TEST_NATS_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	nc, err := natsx.Connect(ctx, url, "foxtrot")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	nc.Close()
	err = natsx.Ready(nc)
	if err == nil {
		t.Fatal("Ready = nil for a closed connection")
	}
	if !strings.Contains(err.Error(), "CLOSED") {
		t.Errorf("error = %q, want it to name the status", err.Error())
	}
}

func TestReadyNotConnected(t *testing.T) {
	if err := natsx.Ready(&nats.Conn{}); err == nil {
		t.Error("Ready = nil for a connection that never connected")
	}
}

func TestConnectFailsAtDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()

	start := time.Now()
	nc, err := natsx.Connect(ctx, "nats://"+closedAddr(t), "alpha")
	elapsed := time.Since(start)
	if err == nil {
		nc.Close()
		t.Fatal("Connect succeeded against a closed port")
	}
	if !strings.Contains(err.Error(), "nats: not ready") {
		t.Errorf("error = %v", err)
	}
	if elapsed < time.Second {
		t.Errorf("Connect gave up after %v, before the deadline", elapsed)
	}
	if elapsed > 3*time.Second {
		t.Errorf("Connect overran the deadline: %v", elapsed)
	}
}

func TestConnectExpiredContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()

	start := time.Now()
	if _, err := natsx.Connect(ctx, "nats://"+closedAddr(t), "alpha"); err == nil {
		t.Fatal("Connect succeeded with an expired context")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("Connect with an expired context took %v", elapsed)
	}
}
