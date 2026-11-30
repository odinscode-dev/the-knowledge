package graph

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"testing"
	"time"
)

// TestOpen_UnparsableURLGivesNoClient: a configuration that can never work switches GraphRAG
// off, and says so.
func TestOpen_UnparsableURLGivesNoClient(t *testing.T) {
	c, err := Open(context.Background(), "postgres://%zz")
	if c != nil || err == nil || errors.Is(err, ErrUnreachable) {
		t.Errorf("Open = %v, %v; want no client and a configuration error", c, err)
	}
}

// TestOpen_ComesBackWhenTheDatabaseDoes (2026-10-28): after a Docker restart the server was up
// before the graph database, and GraphRAG stayed off for the life of the process. The client
// now survives an unreachable database and works as soon as it answers.
func TestOpen_ComesBackWhenTheDatabaseDoes(t *testing.T) {
	target, err := url.Parse(startAGE(t))
	if err != nil {
		t.Fatal(err)
	}
	// A port nothing listens on yet: the database is "not up".
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	front := *target
	front.Host = addr

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Open(ctx, front.String())
	if !errors.Is(err, ErrUnreachable) || c == nil {
		t.Fatalf("Open while down = %v, %v; want the client and ErrUnreachable", c, err)
	}
	defer c.Close()
	if _, err := c.DocumentsWithEdges(ctx); err == nil {
		t.Error("a call while down succeeded")
	}

	// The database comes up behind the same address.
	l, err = net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listen again on %s: %v", addr, err)
	}
	defer l.Close()
	go proxy(l, target.Host)

	if _, err := c.DocumentsWithEdges(context.Background()); err != nil {
		t.Errorf("after the database came up: %v", err)
	}
}

// proxy forwards every connection on l to target.
func proxy(l net.Listener, target string) {
	for {
		in, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			out, err := net.Dial("tcp", target)
			if err != nil {
				in.Close()
				return
			}
			go func() { _, _ = io.Copy(out, in); out.Close() }()
			_, _ = io.Copy(in, out)
			in.Close()
		}()
	}
}
