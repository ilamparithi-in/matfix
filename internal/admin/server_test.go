package admin

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestServer_StartDialShutdown(t *testing.T) {
	addr := testAdminAddr(t)
	srv := New(Config{SocketPath: addr})

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start()
	}()

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return DialContext(ctx, addr)
			},
		},
		Timeout: 2 * time.Second,
	}

	var resp *http.Response
	var lastErr error
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://matfix-admin/webhooks", nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		resp, lastErr = client.Do(req)
		if lastErr == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if lastErr != nil {
		t.Fatalf("failed to connect to admin server at %s: %v", addr, lastErr)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /webhooks status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Start returned unexpected error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Start to return after Shutdown")
	}
}
