package utils

import (
	"bufio"
	"bytes"
	"io"
	"net"
)

type bufferedConn struct {
	net.Conn
	r io.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.r.Read(p)
}

// WrapBuffered returns a net.Conn that first drains any bytes already buffered
// in br before reading from conn. This lets a line-based handshake (using
// bufio.Reader) hand the connection off to another protocol (yamux) without
// losing trailing bytes.
func WrapBuffered(conn net.Conn, br *bufio.Reader) net.Conn {
	n := br.Buffered()
	if n == 0 {
		return conn
	}
	b, _ := br.Peek(n)
	prefix := append([]byte(nil), b...)
	return &bufferedConn{
		Conn: conn,
		r:    io.MultiReader(bytes.NewReader(prefix), conn),
	}
}
