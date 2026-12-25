package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	dialTimeout    = 20 * time.Second
	udpIdle        = 2 * time.Minute
	udpMaxSessions = 1024
)

type dialFunc func(ctx context.Context) (net.Conn, error)

// counters tracks the traffic of one bridge or local port.
type counters struct {
	active, total    atomic.Int64
	toTarget, toPeer atomic.Int64

	mu      sync.Mutex
	lastErr string
	gate    *gate // nil for anything but a bridge
}

func (c *counters) setErr(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastErr = ""
	if err != nil {
		c.lastErr = err.Error()
	}
}

func (c *counters) err() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

type countingWriter struct {
	w io.Writer
	n *atomic.Int64
	r *connRecord // may be nil
}

func (w countingWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.n.Add(int64(n))
	if w.r != nil {
		w.r.bytes.Add(int64(n))
	}
	return n, err
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		cw.CloseWrite()
		return
	}
	c.Close()
}

// relayTCP dials the target and copies both directions until both are done.
// Canceling ctx tears the connection down.
func relayTCP(ctx context.Context, in net.Conn, dial dialFunc, cnt *counters) {
	defer in.Close()
	rec, ok := cnt.gate.enter(addrOf(in.RemoteAddr()), addrOf(in.LocalAddr()))
	if !ok {
		return
	}
	cnt.total.Add(1)
	cnt.active.Add(1)
	defer cnt.active.Add(-1)

	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	out, err := dial(dctx)
	cancel()
	defer func() { cnt.gate.leave(rec, err) }()
	if ctx.Err() == nil {
		cnt.setErr(err)
	}
	if err != nil {
		return
	}
	defer out.Close()
	stop := context.AfterFunc(ctx, func() { in.Close(); out.Close() })
	defer stop()

	var wg sync.WaitGroup
	wg.Go(func() {
		io.Copy(countingWriter{out, &cnt.toTarget, rec}, in)
		closeWrite(out)
	})
	wg.Go(func() {
		io.Copy(countingWriter{in, &cnt.toPeer, rec}, out)
		closeWrite(in)
	})
	wg.Wait()
}

func serveTCP(ctx context.Context, ln net.Listener, dial dialFunc, cnt *counters) {
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	defer ln.Close()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			// For example, out of file descriptors: let some connections finish.
			cnt.setErr(err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
			continue
		}
		go relayTCP(ctx, c, dial, cnt)
	}
}

// udpSession is one client address of a UDP relay.
type udpSession struct {
	in   chan []byte
	last atomic.Int64
}

func serveUDP(ctx context.Context, pc net.PacketConn, dial dialFunc, cnt *counters) {
	stop := context.AfterFunc(ctx, func() { pc.Close() })
	defer stop()
	defer pc.Close()
	var mu sync.Mutex
	sessions := map[string]*udpSession{}
	buf := make([]byte, 65535)
	for {
		n, src, err := pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			// Windows reports ICMP "port unreachable" for an earlier reply here.
			time.Sleep(10 * time.Millisecond)
			continue
		}
		key := src.String()
		mu.Lock()
		s := sessions[key]
		if s == nil {
			if len(sessions) >= udpMaxSessions {
				mu.Unlock()
				continue
			}
			s = &udpSession{in: make(chan []byte, 64)}
			sessions[key] = s
			go func() {
				runUDPSession(ctx, pc, src, s, dial, cnt)
				mu.Lock()
				delete(sessions, key)
				mu.Unlock()
			}()
		}
		mu.Unlock()
		select {
		case s.in <- append([]byte(nil), buf[:n]...):
		default: // a slow target drops packets, as UDP does
		}
	}
}

func runUDPSession(ctx context.Context, pc net.PacketConn, src net.Addr, s *udpSession, dial dialFunc, cnt *counters) {
	rec, ok := cnt.gate.enter(addrOf(src), addrOf(pc.LocalAddr()))
	if !ok {
		time.Sleep(time.Second) // drops the client's packets without checking each
		return
	}
	cnt.total.Add(1)
	cnt.active.Add(1)
	defer cnt.active.Add(-1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	dctx, dcancel := context.WithTimeout(ctx, dialTimeout)
	out, err := dial(dctx)
	dcancel()
	defer func() { cnt.gate.leave(rec, err) }()
	if ctx.Err() == nil {
		cnt.setErr(err)
	}
	if err != nil {
		return
	}
	defer out.Close()
	s.last.Store(time.Now().UnixNano())
	go func() {
		defer cancel()
		buf := make([]byte, 65535)
		for {
			n, err := out.Read(buf)
			if err != nil {
				return
			}
			s.last.Store(time.Now().UnixNano())
			if _, err := pc.WriteTo(buf[:n], src); err != nil {
				return
			}
			cnt.toPeer.Add(int64(n))
			if rec != nil {
				rec.bytes.Add(int64(n))
			}
		}
	}()
	tick := time.NewTicker(udpIdle / 4)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if time.Since(time.Unix(0, s.last.Load())) > udpIdle {
				return
			}
		case b := <-s.in:
			s.last.Store(time.Now().UnixNano())
			n, err := out.Write(b)
			if err != nil {
				cnt.setErr(err)
				return
			}
			cnt.toTarget.Add(int64(n))
			if rec != nil {
				rec.bytes.Add(int64(n))
			}
		}
	}
}
