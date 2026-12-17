package services

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/mirmudasir692/burrow/src/utils"
)

type Service struct {
	BaseHost    string // domain suffix, e.g. "tunnel.example.com" (may include :port)
	PublicPort  int
	Scheme      string // "https" (default) or "http"
	ControlAddr string // burrowd control addr, e.g. "localhost:7000"
	Log         *slog.Logger

	mu     sync.Mutex
	conn   net.Conn
	sess   *yamux.Session
	cancel context.CancelFunc
}

func (s *Service) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Service) ForwardPort(localPort int) (string, error) {
	sub, err := utils.GenerateSubdomain()
	if err != nil {
		return "", err
	}

	baseHost := s.BaseHost
	if baseHost == "" {
		baseHost = "burrow"
	}
	scheme := s.Scheme
	if scheme == "" {
		scheme = "https"
	}
	controlAddr := s.ControlAddr
	if controlAddr == "" {
		controlAddr = "localhost:7000"
	}

	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return "", fmt.Errorf("port forwarding already active")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.mu.Unlock()

	go s.controlLoop(ctx, controlAddr, sub, localPort)

	return fmt.Sprintf("%s://%s.%s", scheme, sub, baseHost), nil
}

func (s *Service) controlLoop(ctx context.Context, controlAddr, sub string, localPort int) {
	log := s.logger()
	for {
		if ctx.Err() != nil {
			return
		}

		if err := s.runSession(ctx, controlAddr, sub, localPort); err != nil && ctx.Err() == nil {
			log.Error("session ended", "err", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (s *Service) runSession(ctx context.Context, controlAddr, sub string, localPort int) error {
	log := s.logger()

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", controlAddr)
	if err != nil {
		return fmt.Errorf("dial burrowd: %w", err)
	}

	if _, err := fmt.Fprintf(conn, "REGISTER %s\n", sub); err != nil {
		conn.Close()
		return err
	}

	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil {
		conn.Close()
		return fmt.Errorf("read register ack: %w", err)
	}
	if strings.TrimSpace(line) != "OK" {
		conn.Close()
		return fmt.Errorf("unexpected register response %q", strings.TrimSpace(line))
	}

	conn = utils.WrapBuffered(conn, br)
	sess, err := yamux.Client(conn, nil)
	if err != nil {
		conn.Close()
		return fmt.Errorf("yamux client: %w", err)
	}

	s.mu.Lock()
	if ctx.Err() != nil {
		s.mu.Unlock()
		sess.Close()
		return ctx.Err()
	}
	s.conn = conn
	s.sess = sess
	s.mu.Unlock()

	log.Info("registered with burrowd", "subdomain", sub)
	defer func() {
		sess.Close()
		conn.Close()
		s.mu.Lock()
		if s.sess == sess {
			s.sess = nil
			s.conn = nil
		}
		s.mu.Unlock()
	}()

	for {
		stream, err := sess.AcceptStream()
		if err != nil {
			return err
		}
		go s.handleStream(stream, localPort)
	}
}

func (s *Service) handleStream(stream *yamux.Stream, localPort int) {
	log := s.logger()
	defer stream.Close()

	local, err := net.DialTimeout("tcp", fmt.Sprintf("localhost:%d", localPort), 10*time.Second)
	if err != nil {
		log.Error("dial local failed", "port", localPort, "err", err)
		return
	}
	defer local.Close()

	splice(stream, local)
}

// splice copies bidirectionally until either side finishes, then closes both
// so the other copy unblocks. This is sufficient for HTTP request/response
// cycles and keeps stream lifetimes bounded.
func splice(a, b net.Conn) {
	done := make(chan struct{}, 2)
	copyConn := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		done <- struct{}{}
	}
	go copyConn(a, b)
	go copyConn(b, a)
	<-done
	a.Close()
	b.Close()
	<-done
}

func (s *Service) StopPortForwarding() (int, error) {
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	sess := s.sess
	conn := s.conn
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if sess != nil {
		sess.Close()
	}
	if conn != nil {
		conn.Close()
	}
	return 0, nil
}
