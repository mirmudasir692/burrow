package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mirmudasir692/burrow/src/server"
	"github.com/mirmudasir692/burrow/src/services"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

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
		fs := flag.NewFlagSet("http", flag.ExitOnError)
		control := fs.String("control", envOr("BURROW_CONTROL", "localhost:7000"), "burrowd control address (or built-in local server address)")
		domain := fs.String("domain", os.Getenv("BURROW_DOMAIN"), "base domain for generated URL")
		scheme := fs.String("scheme", os.Getenv("BURROW_SCHEME"), "public URL scheme (https or http)")
		publicAddr := fs.String("public", os.Getenv("BURROW_PUBLIC"), "public listener address used by the built-in local server (default :80 for http, :443 for https)")
		certFile := fs.String("cert", "", "TLS certificate file for the built-in local server")
		keyFile := fs.String("key", "", "TLS key file for the built-in local server")
		noLocal := fs.Bool("no-local", false, "never auto-start a built-in local burrowd")
		_ = fs.Parse(os.Args[3:])

		domainSet := flagWasSet(fs, "domain") || os.Getenv("BURROW_DOMAIN") != ""
		schemeSet := flagWasSet(fs, "scheme") || os.Getenv("BURROW_SCHEME") != ""

		runHTTP(logger, port, options{
			control:   *control,
			domain:    *domain,
			scheme:    *scheme,
			public:    *publicAddr,
			certFile:  *certFile,
			keyFile:   *keyFile,
			domainSet: domainSet,
			schemeSet: schemeSet,
			noLocal:   *noLocal,
		})
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		usage()
		os.Exit(1)
	}
}

type options struct {
	control   string
	domain    string
	scheme    string
	public    string
	certFile  string
	keyFile   string
	domainSet bool
	schemeSet bool
	noLocal   bool
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  burrow http <port> [flags]
    forward a local HTTP port through burrowd.
    If the control address is local and no burrowd is listening there,
    a built-in local burrowd is started automatically for development.

environment (used as defaults):
  BURROW_CONTROL   control address (default localhost:7000)
  BURROW_DOMAIN    hosted base domain (e.g. tunnel.example.com)
  BURROW_SCHEME    https or http
  BURROW_PUBLIC    public address for built-in server (default :80 http / :443 https)`)
}

func flagWasSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func isLocalAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	return host == "" || host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func isListening(addr string, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func runHTTP(logger *slog.Logger, port int, opts options) {
	var embedded *localServer

	if !opts.noLocal && isLocalAddr(opts.control) && !isListening(opts.control, 200*time.Millisecond) {
		domain := opts.domain
		if !opts.domainSet || domain == "" {
			domain = "burrow"
		}
		scheme := opts.scheme
		if !opts.schemeSet || scheme == "" {
			scheme = "http"
		}
		if opts.public == "" {
			if scheme == "https" {
				opts.public = ":443"
			} else {
				opts.public = ":80"
			}
		}
		if scheme == "https" && (opts.certFile == "" || opts.keyFile == "") {
			logger.Error("built-in local server cannot serve https without --cert and --key; using --scheme http or providing a certificate")
			os.Exit(1)
		}

		ls, err := startLocalServer(logger, opts.control, opts.public, domain, opts.certFile, opts.keyFile)
		if err != nil {
			logger.Error("start built-in local server failed", "err", err)
			logger.Error("port 80/443 needs privileges; allow unprivileged binding with: sudo sysctl -w net.ipv4.ip_unprivileged_port_start=80")
			logger.Error("also map the hostname locally, e.g.: echo '127.0.0.1 kitten-gem-torch.burrow' | sudo tee -a /etc/hosts")
			os.Exit(1)
		}
		embedded = ls
		opts.domain = domain
		opts.scheme = scheme
		logger.Info("built-in local server started", "control", opts.control, "public", opts.public, "domain", domain)
	}

	svc := &services.Service{
		BaseHost:    opts.domain,
		PublicPort:  443,
		Scheme:      opts.scheme,
		ControlAddr: opts.control,
		Log:         logger,
	}

	url, err := svc.ForwardPort(port)
	if err != nil {
		if embedded != nil {
			embedded.close()
		}
		log.Fatal(err)
	}
	logger.Info("tunnel up", "url", url, "local", port)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	logger.Info("shutting down")
	if _, err := svc.StopPortForwarding(); err != nil {
		logger.Error("stop failed", "err", err)
		os.Exit(1)
	}
	if embedded != nil {
		embedded.close()
	}
}

type localServer struct {
	httpSrv   *http.Server
	controlLn net.Listener
}

func startLocalServer(logger *slog.Logger, controlAddr, publicAddr, domain, certFile, keyFile string) (*localServer, error) {
	srv := server.New(server.Config{Domain: domain, Log: logger})

	controlLn, err := net.Listen("tcp", controlAddr)
	if err != nil {
		return nil, fmt.Errorf("listen control %s: %w", controlAddr, err)
	}
	publicLn, err := net.Listen("tcp", publicAddr)
	if err != nil {
		controlLn.Close()
		return nil, fmt.Errorf("listen public %s: %w", publicAddr, err)
	}

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := srv.ServeControl(controlLn); err != nil {
			logger.Error("control server failed", "err", err)
		}
	}()
	go func() {
		if certFile != "" {
			if err := httpSrv.ServeTLS(publicLn, certFile, keyFile); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("public server failed", "err", err)
			}
		} else {
			if err := httpSrv.Serve(publicLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("public server failed", "err", err)
			}
		}
	}()

	return &localServer{httpSrv: httpSrv, controlLn: controlLn}, nil
}

func (l *localServer) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = l.httpSrv.Shutdown(ctx)
	_ = l.controlLn.Close()
}
