package service

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/grpchealth"
)

func TestHealthCheckerMirrorsReadiness(t *testing.T) {
	tests := []struct {
		name  string
		ready error
		want  grpchealth.Status
	}{
		{name: "ready", ready: nil, want: grpchealth.StatusServing},
		{name: "not ready", ready: errors.New("postgres down"), want: grpchealth.StatusNotServing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := healthChecker{ready: func(context.Context) error { return tt.ready }}
			resp, err := c.Check(context.Background(), &grpchealth.CheckRequest{})
			if err != nil {
				t.Fatalf("Check returned an error: %v", err)
			}
			if resp.Status != tt.want {
				t.Errorf("status = %v, want %v", resp.Status, tt.want)
			}
		})
	}
}
