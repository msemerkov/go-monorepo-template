package systeminfo_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	systemv1 "example.com/acme/gen/go/acme/system/v1"
	"example.com/acme/gen/go/acme/system/v1/systemv1connect"
	"example.com/acme/pkg/systeminfo"
)

func setBuildInfo(t *testing.T, version, commit string) {
	t.Helper()
	oldVersion, oldCommit := systeminfo.Version, systeminfo.Commit
	t.Cleanup(func() {
		systeminfo.Version, systeminfo.Commit = oldVersion, oldCommit
	})
	systeminfo.Version, systeminfo.Commit = version, commit
}

func TestBuildInfoDefaultsWithoutLdflags(t *testing.T) {
	if systeminfo.Version != "dev" {
		t.Errorf("Version = %q, want dev", systeminfo.Version)
	}
	if systeminfo.Commit != "unknown" {
		t.Errorf("Commit = %q, want unknown", systeminfo.Commit)
	}
	if got := systeminfo.BuildVersion(); got != "dev" {
		t.Errorf("BuildVersion() = %q, want dev", got)
	}
	if got := systeminfo.BuildCommit(); got != "unknown" {
		t.Errorf("BuildCommit() = %q, want unknown", got)
	}
}

func TestBuildInfo(t *testing.T) {
	tests := []struct {
		name                    string
		version, commit         string
		wantVersion, wantCommit string
	}{
		{name: "empty values fall back", version: "", commit: "", wantVersion: "dev", wantCommit: "unknown"},
		{name: "ldflags values", version: "v1.2.3-4-gabcdef0-dirty", commit: "abcdef0", wantVersion: "v1.2.3-4-gabcdef0-dirty", wantCommit: "abcdef0"},
		{name: "only version set", version: "v0.1.0", commit: "", wantVersion: "v0.1.0", wantCommit: "unknown"},
		{name: "only commit set", version: "", commit: "1234567", wantVersion: "dev", wantCommit: "1234567"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setBuildInfo(t, tt.version, tt.commit)
			if got := systeminfo.BuildVersion(); got != tt.wantVersion {
				t.Errorf("BuildVersion() = %q, want %q", got, tt.wantVersion)
			}
			if got := systeminfo.BuildCommit(); got != tt.wantCommit {
				t.Errorf("BuildCommit() = %q, want %q", got, tt.wantCommit)
			}
		})
	}
}

func TestStartedAtIsUTC(t *testing.T) {
	if systeminfo.StartedAt.IsZero() {
		t.Fatal("StartedAt is zero")
	}
	if loc := systeminfo.StartedAt.Location(); loc != time.UTC {
		t.Errorf("StartedAt location = %v, want UTC", loc)
	}
	if systeminfo.StartedAt.After(time.Now()) {
		t.Errorf("StartedAt %v is in the future", systeminfo.StartedAt)
	}
}

func newClient(t *testing.T, service string) systemv1connect.SystemServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(systeminfo.NewHandler(service))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return systemv1connect.NewSystemServiceClient(srv.Client(), srv.URL)
}

func TestGetInfo(t *testing.T) {
	tests := []struct {
		name                    string
		version, commit         string
		wantVersion, wantCommit string
	}{
		{name: "build values", version: "v1.0.0", commit: "abc1234", wantVersion: "v1.0.0", wantCommit: "abc1234"},
		{name: "empty build values", version: "", commit: "", wantVersion: "dev", wantCommit: "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setBuildInfo(t, tt.version, tt.commit)
			client := newClient(t, "alpha")

			resp, err := client.GetInfo(context.Background(), connect.NewRequest(&systemv1.GetInfoRequest{}))
			if err != nil {
				t.Fatalf("GetInfo: %v", err)
			}
			msg := resp.Msg
			if msg.GetService() != "alpha" {
				t.Errorf("service = %q, want alpha", msg.GetService())
			}
			if msg.GetVersion() != tt.wantVersion {
				t.Errorf("version = %q, want %q", msg.GetVersion(), tt.wantVersion)
			}
			if msg.GetCommit() != tt.wantCommit {
				t.Errorf("commit = %q, want %q", msg.GetCommit(), tt.wantCommit)
			}
			if msg.GetStartedAt() == nil {
				t.Fatal("started_at is missing")
			}
			startedAt := msg.GetStartedAt().AsTime()
			if !startedAt.Equal(systeminfo.StartedAt) {
				t.Errorf("started_at = %v, want %v", startedAt, systeminfo.StartedAt)
			}
			if startedAt.Location() != time.UTC {
				t.Errorf("started_at location = %v, want UTC", startedAt.Location())
			}
		})
	}
}

func TestGetInfoServiceName(t *testing.T) {
	for _, service := range []string{"gateway", "alpha", "foxtrot", "hotel", "ai", "charlie", "golf", "echo", "bravo"} {
		t.Run(service, func(t *testing.T) {
			client := newClient(t, service)
			resp, err := client.GetInfo(context.Background(), connect.NewRequest(&systemv1.GetInfoRequest{}))
			if err != nil {
				t.Fatalf("GetInfo: %v", err)
			}
			if got := resp.Msg.GetService(); got != service {
				t.Errorf("service = %q, want %q", got, service)
			}
		})
	}
}
