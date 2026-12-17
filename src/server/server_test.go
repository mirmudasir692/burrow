package server_test

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/mirmudasir692/burrow/src/server"
	"github.com/mirmudasir692/burrow/src/services"
)

func TestTunnelForwardsConcurrentRequests(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test", "ok")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("hello from local"))
	}))
	defer backend.Close()

	backendURL, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}

	controlLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer controlLn.Close()

	srv := server.New(server.Config{Domain: "burrow.test", Log: log})
	go func() { _ = srv.ServeControl(controlLn) }()

	public := httptest.NewServer(srv.Handler())
	defer public.Close()

	svc := &services.Service{
		BaseHost:    "burrow.test",
		Scheme:      "http",
		ControlAddr: controlLn.Addr().String(),
		Log:         log,
	}
	tunnelURL, err := svc.ForwardPort(mustPort(t, backendURL))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.StopPortForwarding()

	parsed, err := url.Parse(tunnelURL)
	if err != nil {
		t.Fatal(err)
	}

	do := func() (*http.Response, error) {
		req, err := http.NewRequest(http.MethodGet, public.URL+"/", nil)
		if err != nil {
			return nil, err
		}
		req.Host = parsed.Host
		return http.DefaultClient.Do(req)
	}

	// Wait for the client to register with burrowd.
	deadline := time.Now().Add(2 * time.Second)
	for {
		resp, err := do()
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusCreated && string(body) == "hello from local" {
				if resp.Header.Get("X-Test") != "ok" {
					t.Fatalf("expected X-Test header, got %q", resp.Header.Get("X-Test"))
				}
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("tunnel did not become ready: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := do()
			if err != nil {
				errs <- err
				return
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusCreated || string(body) != "hello from local" {
				t.Errorf("unexpected response: status=%d body=%q", resp.StatusCode, body)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestUnknownSubdomainReturnsBadGateway(t *testing.T) {
	srv := server.New(server.Config{Domain: "burrow.test"})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://nobody.burrow.test/", nil)
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d", rec.Code)
	}
}

func mustPort(t *testing.T, u *url.URL) int {
	t.Helper()
	_, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := net.LookupPort("tcp", portStr)
	if err != nil {
		t.Fatal(err)
	}
	return port
}
