package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"

	"github.com/hashicorp/yamux"
	"github.com/mirmudasir692/burrow/src/utils"
)

type Config struct {
	Domain string // base domain, e.g. "tunnel.example.com" or "burrow"
	Log    *slog.Logger
}

type Server struct {
	domain string
	log    *slog.Logger
	reg    *registry
}

func New(cfg Config) *Server {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	return &Server{
		domain: strings.ToLower(strings.TrimSuffix(cfg.Domain, ".")),
		log:    log,
		reg:    newRegistry(),
	}
}

type registry struct {
	mu       sync.RWMutex
	sessions map[string]*yamux.Session
}

func newRegistry() *registry {
	return &registry{sessions: make(map[string]*yamux.Session)}
}

func (r *registry) set(sub string, sess *yamux.Session) {
	r.mu.Lock()
	old := r.sessions[sub]
	r.sessions[sub] = sess
	r.mu.Unlock()
	if old != nil && old != sess {
		old.Close()
	}
}

func (r *registry) get(sub string) *yamux.Session {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sessions[sub]
}

func (r *registry) remove(sub string, sess *yamux.Session) {
	r.mu.Lock()
	if r.sessions[sub] == sess {
		delete(r.sessions, sub)
	}
	r.mu.Unlock()
}

// ServeControl accepts tunnelling clients on ln until ln is closed.
func (s *Server) ServeControl(ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go s.handleControlConn(conn)
	}
}

func (s *Server) handleControlConn(conn net.Conn) {
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil {
		conn.Close()
		s.log.Error("control read failed", "remote", conn.RemoteAddr(), "err", err)
		return
	}
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[0] != "REGISTER" {
		fmt.Fprint(conn, "ERR expected REGISTER <subdomain>\n")
		conn.Close()
		s.log.Error("invalid control handshake", "remote", conn.RemoteAddr(), "line", strings.TrimSpace(line))
		return
	}
	sub := strings.ToLower(fields[1])
	if !validSubdomain(sub) {
		fmt.Fprint(conn, "ERR invalid subdomain\n")
		conn.Close()
		s.log.Error("invalid subdomain", "remote", conn.RemoteAddr(), "subdomain", sub)
		return
	}
	if _, err := fmt.Fprint(conn, "OK\n"); err != nil {
		conn.Close()
		return
	}

	conn = utils.WrapBuffered(conn, br)
	sess, err := yamux.Server(conn, nil)
	if err != nil {
		conn.Close()
		s.log.Error("yamux server failed", "subdomain", sub, "err", err)
		return
	}

	s.reg.set(sub, sess)
	s.log.Info("client registered", "subdomain", sub, "remote", conn.RemoteAddr())

	<-sess.CloseChan()
	s.reg.remove(sub, sess)
	s.log.Info("client disconnected", "subdomain", sub)
}

// Handler proxies public requests to the matching client tunnel.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.handleHTTP)
}

func (s *Server) handleHTTP(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.subdomainFromHost(r.Host)
	if !ok {
		http.NotFound(w, r)
		return
	}

	sess := s.reg.get(sub)
	if sess == nil || sess.IsClosed() {
		http.Error(w, "tunnel not found", http.StatusBadGateway)
		return
	}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return sess.OpenStream()
		},
		// One stream per request keeps the mapping simple and avoids keeping
		// stale streams open when the client reconnects.
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()

	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = "http"
			req.URL.Host = "local"
		},
		Transport: transport,
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			s.log.Error("proxy error", "subdomain", sub, "err", err)
			http.Error(w, "bad gateway", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

func (s *Server) subdomainFromHost(host string) (string, bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	domain := s.domain
	if domain == "" {
		return "", false
	}
	suffix := "." + domain
	if !strings.HasSuffix(host, suffix) {
		return "", false
	}
	sub := strings.TrimSuffix(host, suffix)
	if !validSubdomain(sub) {
		return "", false
	}
	return sub, true
}

func validSubdomain(sub string) bool {
	if sub == "" || len(sub) > 63 {
		return false
	}
	for _, c := range sub {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			continue
		}
		return false
	}
	return true
}
