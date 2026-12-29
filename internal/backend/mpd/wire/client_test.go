package wire

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"
)

type exchange struct {
	want, reply string
}

func serve(t *testing.T, network, greeting string, script ...exchange) string {
	t.Helper()
	address := "127.0.0.1:0"
	if network == "unix" {
		address = t.TempDir() + "/mpd"
	}
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
		fmt.Fprintln(conn, greeting)
		r := bufio.NewReader(conn)
		for _, s := range script {
			got, err := r.ReadString('\n')
			if err != nil || got != s.want+"\n" {
				t.Errorf("got %q, %v, want %q", got, err, s.want)
				return
			}
			fmt.Fprint(conn, s.reply)
		}
	}()
	return listener.Addr().String()
}

func TestSession(t *testing.T) {
	addr := serve(t, "tcp", "OK MPD 0.23.0",
		exchange{`password "a \\b\"c"`, "OK\n"},
		exchange{`partition "room 1"`, "OK\n"},
		exchange{"commands", "command: status\ncommand: playid\nOK\n"},
		exchange{`playid "23"`, "ACK [50@0] {playid} No such song\n"},
		exchange{"status", "Id: 2\nsongid: 3\nArtist: a\nArtist: b: c\nOK\n"},
	)
	ctx := t.Context()
	c, err := Dial(ctx, addr, `a \b"c`, "room 1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	commands, err := c.Commands(ctx)
	if err != nil || len(commands) != 2 || !commands["status"] || !commands["playid"] {
		t.Fatalf("commands = %v, %v", commands, err)
	}
	if _, err := c.Do(ctx, "playid", "23"); !IsACK(err) {
		t.Fatalf("expected ACK, got %v", err)
	}
	fields, err := c.Do(ctx, "status")
	if err != nil || fields["Id"] != "2" || fields["songid"] != "3" || fields["Artist"] != "b: c" {
		t.Fatalf("status = %v, %v", fields, err)
	}
}

func TestDialErrors(t *testing.T) {
	addr := serve(t, "tcp", "OK")
	if _, err := Dial(t.Context(), addr, "", ""); err == nil {
		t.Fatal("accepted wrong greeting")
	}
	addr = serve(t, "tcp", "OK MPD 0.24.0", exchange{`password "secret"`, "ACK [3@0] {password} secret\n"})
	_, err := Dial(t.Context(), addr, "secret", "")
	if !IsACK(err) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unsafe authentication failure: %v", err)
	}
}

func TestUnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix paths only")
	}
	addr := serve(t, "unix", "OK MPD 0.23.0")
	c, err := Dial(t.Context(), addr, "", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
}

func TestRejectInvalidInput(t *testing.T) {
	for _, s := range []string{"a\nb", "\r", "\t", "\x00", "\x7f", "\xff", strings.Repeat("a", maxLine)} {
		if _, err := encode(s, nil); err == nil {
			t.Fatal("invalid command accepted")
		}
		if _, err := encode("add", []string{s}); err == nil {
			t.Fatal("invalid argument accepted")
		}
	}
}

func TestResponseErrors(t *testing.T) {
	for name, reply := range map[string]string{
		"malformed":      "garbage\nOK\n",
		"binary":         "binary: 3\nabc\nOK\n",
		"long line":      strings.Repeat("x", maxLine),
		"too many lines": strings.Repeat("x: "+strings.Repeat("a", 1020)+"\n", 1024) + "OK\n",
		"truncated":      "Id: 1\nOK",
	} {
		t.Run(name, func(t *testing.T) {
			addr := serve(t, "tcp", "OK MPD 0.23.0", exchange{"status", reply})
			c, err := Dial(t.Context(), addr, "", "")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			if fields, err := c.Do(t.Context(), "status"); err == nil || IsACK(err) || fields != nil {
				t.Fatalf("got %v, %v", fields, err)
			}
		})
	}
}

func TestInterruptIdle(t *testing.T) {
	for _, action := range []string{"close", "cancel", "deadline"} {
		t.Run(action, func(t *testing.T) {
			conn, server := net.Pipe()
			defer func() { _ = server.Close() }()
			c := &Client{conn: conn, reader: bufio.NewReader(conn), busy: make(chan struct{}, 1)}
			defer func() { _ = c.Close() }()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if action == "deadline" {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 100*time.Millisecond)
				defer stop()
			}
			done := make(chan error, 1)
			go func() { _, err := c.Do(ctx, "idle"); done <- err }()
			if action != "deadline" {
				if _, err := io.ReadFull(server, make([]byte, len("idle\n"))); err != nil {
					t.Fatal(err)
				}
			}
			switch action {
			case "close":
				_ = c.Close()
			case "cancel":
				cancel()
			}
			select {
			case err := <-done:
				if err == nil || (action != "close" && !errors.Is(err, ctx.Err())) {
					t.Fatalf("unexpected result %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("blocked I/O")
			}
		})
	}
}

func TestCommandTimeout(t *testing.T) {
	conn, server := net.Pipe()
	defer func() { _ = server.Close() }()
	c := &Client{conn: conn, reader: bufio.NewReader(conn), busy: make(chan struct{}, 1)}
	defer func() { _ = c.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	_, err := c.Do(ctx, "status")
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("command timeout = %v, parent context = %v", err, ctx.Err())
	}
}
