package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mirmudasir692/burrow/src/server"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	controlAddr := flag.String("control", ":7000", "control listener address for burrow clients")
	publicAddr := flag.String("public", ":443", "public HTTP(S) listener address")
	domain := flag.String("domain", "burrow", "base domain served by this tunnel (wildcard cert must cover *.<domain>)")
	certFile := flag.String("cert", "", "TLS certificate file (wildcard or covering *.<domain>)")
	keyFile := flag.String("key", "", "TLS private key file")
	flag.Parse()

	if *domain == "" {
		logger.Error("domain must not be empty")
		os.Exit(1)
	}
	if (*certFile == "") != (*keyFile == "") {
		logger.Error("both -cert and -key must be provided to enable HTTPS")
		os.Exit(1)
	}

	srv := server.New(server.Config{Domain: *domain, Log: logger})

	controlLn, err := net.Listen("tcp", *controlAddr)
	if err != nil {
		logger.Error("listen control failed", "addr", *controlAddr, "err", err)
		os.Exit(1)
	}
	publicLn, err := net.Listen("tcp", *publicAddr)
	if err != nil {
		controlLn.Close()
		logger.Error("listen public failed", "addr", *publicAddr, "err", err)
		os.Exit(1)
	}

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logger.Info("control listening", "addr", controlLn.Addr().String())
		if err := srv.ServeControl(controlLn); err != nil {
			logger.Error("control server failed", "err", err)
		}
	}()

	go func() {
		if *certFile != "" {
			logger.Info("public listening", "addr", publicLn.Addr().String(), "scheme", "https", "domain", *domain)
			if err := httpSrv.ServeTLS(publicLn, *certFile, *keyFile); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("public server failed", "err", err)
			}
		} else {
			logger.Warn("no TLS certificate configured; serving plain HTTP", "addr", publicLn.Addr().String(), "domain", *domain)
			if err := httpSrv.Serve(publicLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("public server failed", "err", err)
			}
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	_ = controlLn.Close()
}
