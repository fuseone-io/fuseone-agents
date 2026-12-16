package main

import (
	"bufio"
	"io"
	"net"
	"sync"
	"time"
)

const stdioProxyTunnelIdleTimeout = 5 * time.Minute

// tunnelConns relays bytes both ways until either side ends or neither has sent
// anything for the idle window. The window belongs to the tunnel and not to a
// direction: during a long upload or download one side is silent throughout, and
// a window of its own would cut a healthy transfer.
//
// The client is read through buffered, which the hijack returned: it holds any
// bytes sent right after CONNECT and then goes on reading the connection.
func tunnelConns(client, upstream net.Conn, buffered *bufio.Reader) {
	window := idleWindow{conns: [2]net.Conn{client, upstream}, idle: stdioProxyTunnelIdleTimeout}
	window.extend()
	var wg sync.WaitGroup
	wg.Add(2)
	go proxyCopy(&wg, upstream, idleReader{buffered, window}, client, upstream)
	go proxyCopy(&wg, client, idleReader{upstream, window}, upstream, client)
	wg.Wait()
}

type idleWindow struct {
	conns [2]net.Conn
	idle  time.Duration
}

// extend also covers writes, so a peer that stops reading cannot hold the
// tunnel open.
func (w idleWindow) extend() {
	deadline := time.Now().Add(w.idle)
	for _, conn := range w.conns {
		// Fails only on a closed connection, which the copy itself reports.
		_ = conn.SetDeadline(deadline)
	}
}

// idleReader extends the whole tunnel's window whenever its side sends bytes.
type idleReader struct {
	io.Reader
	window idleWindow
}

func (r idleReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.window.extend()
	}
	return n, err
}

func proxyCopy(wg *sync.WaitGroup, dst io.Writer, src io.Reader, closers ...io.Closer) {
	defer wg.Done()
	_, _ = io.Copy(dst, src)
	for _, closer := range closers {
		_ = closer.Close()
	}
}
