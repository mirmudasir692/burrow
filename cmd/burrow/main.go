package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/mirmudasir692/burrow/src/services"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	if len(os.Args) < 3 {
		usage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "http":
		port, err := strconv.Atoi(os.Args[2])
		if err != nil || port < 1 || port > 65535 {
			fmt.Fprintf(os.Stderr, "invalid port: %q\n", os.Args[2])
			os.Exit(1)
		}
		runHTTP(logger, port)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  burrow http <port>    forward a local HTTP port`)
}

func runHTTP(logger *slog.Logger, port int) {
	svc := &services.Service{
		BaseHost:   "burrow",
		PublicPort: 80,
		Log:        logger,
	}

	url, err := svc.ForwardPort(port)
	if err != nil {
		log.Fatal(err)
	}
	logger.Info("tunnel up", "url", url, "local", port)

	// Block until Ctrl+C / SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	logger.Info("shutting down")
	if _, err := svc.StopPortForwarding(); err != nil {
		logger.Error("stop failed", "err", err)
		os.Exit(1)
	}
}
