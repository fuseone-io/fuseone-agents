package main

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// Each case moves data one way for several idle windows while the other side
// says nothing, which is what a large upload or download looks like inside TLS.
func TestStdioEgressTunnel_oneWayTransferOutlivesTheIdleWindow(t *testing.T) {
	for _, tc := range []struct {
		name string
		ends func(client, upstream net.Conn) (from, to net.Conn)
	}{
		{"upload", func(c, u net.Conn) (net.Conn, net.Conn) { return c, u }},
		{"download", func(c, u net.Conn) (net.Conn, net.Conn) { return u, c }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, upstream := hijackedTunnel(t)
				from, to := tc.ends(client, upstream)
				for sent := time.Duration(0); sent < 3*stdioProxyTunnelIdleTimeout; sent += time.Minute {
					relayByte(t, from, to, sent)
					time.Sleep(time.Minute)
				}
			})
		})
	}
}

func TestStdioEgressTunnel_closesWhenNeitherSideSendsForTheIdleWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, upstream := hijackedTunnel(t)
		// Traffic first, so the window is measured from the last byte and not
		// from when the tunnel opened.
		time.Sleep(time.Minute)
		relayByte(t, client, upstream, time.Minute)

		last := time.Now()
		_ = client.SetReadDeadline(last.Add(2 * stdioProxyTunnelIdleTimeout))
		if _, err := client.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("client read = %v, want EOF from a closed tunnel", err)
		}
		if quiet := time.Since(last); quiet != stdioProxyTunnelIdleTimeout {
			t.Fatalf("tunnel closed after %s of silence, want %s", quiet, stdioProxyTunnelIdleTimeout)
		}
	})
}

// A peer that stops reading blocks the relay in a write, not in a read.
func TestStdioEgressTunnel_closesWhenThePeerStopsReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, _ := hijackedTunnel(t)
		if _, err := client.Write([]byte("x")); err != nil {
			t.Fatalf("client write: %v", err)
		}
		start := time.Now()
		_ = client.SetReadDeadline(start.Add(2 * stdioProxyTunnelIdleTimeout))
		if _, err := client.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("client read = %v, want EOF from a closed tunnel", err)
		}
		if stalled := time.Since(start); stalled != stdioProxyTunnelIdleTimeout {
			t.Fatalf("stalled tunnel closed after %s, want %s", stalled, stdioProxyTunnelIdleTimeout)
		}
	})
}

func relayByte(t *testing.T, from, to net.Conn, at time.Duration) {
	t.Helper()
	if _, err := from.Write([]byte("x")); err != nil {
		t.Fatalf("write at %s: %v", at, err)
	}
	if _, err := io.ReadFull(to, make([]byte, 1)); err != nil {
		t.Fatalf("read at %s: %v", at, err)
	}
}

// hijackedTunnel opens a tunnel through a real http.Server over in-memory
// connections. The hijack has to be the real one: the buffered reader it returns
// keeps reading the client connection itself, and a reader made up by the test
// would hide a deadline that production never sets.
func hijackedTunnel(t *testing.T) (client, upstream net.Conn) {
	t.Helper()
	client, accepted := net.Pipe()
	upstream, dialed := net.Pipe()
	ln := &pipeListener{conns: make(chan net.Conn, 1), closed: make(chan struct{})}
	ln.conns <- accepted
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		(&stdioEgressProxy{}).hijackConnect(w, dialed)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = client.Close()
		_ = upstream.Close()
		_ = srv.Close()
	})

	if _, err := client.Write([]byte("CONNECT up:443 HTTP/1.1\r\nHost: up:443\r\n\r\n")); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatalf("read CONNECT response: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT status = %s, want 200", resp.Status)
	}
	return client, upstream
}

type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	close(l.closed)
	return nil
}

func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }
