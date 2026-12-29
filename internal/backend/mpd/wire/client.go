// Package wire implements single-command MPD text sessions.
package wire

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	timeout     = 2 * time.Second
	maxLine     = 64 << 10
	maxResponse = 1 << 20
)

type ackError string

func (a ackError) Error() string { return string(a) }

// IsACK reports whether MPD rejected a command and finished its response.
func IsACK(err error) bool {
	var ack ackError
	return errors.As(err, &ack)
}

// Client serializes requests on one connection. Use a separate session for idle.
type Client struct {
	conn   net.Conn
	reader *bufio.Reader
	busy   chan struct{}
}

// Dial connects to a TCP address or absolute Unix socket path and starts a session.
func Dial(ctx context.Context, address, password, partition string) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	network := "tcp"
	if strings.HasPrefix(address, "/") {
		network = "unix"
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, reader: bufio.NewReaderSize(conn, maxLine), busy: make(chan struct{}, 1)}
	if err := c.handshake(ctx, password, partition); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) handshake(ctx context.Context, password, partition string) error {
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	line, err := c.readLine()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	version, ok := strings.CutPrefix(line, "OK MPD ")
	if !ok || strings.TrimSpace(version) == "" {
		return errors.New("mpd: invalid greeting")
	}
	if password != "" {
		if _, err := c.Do(ctx, "password", password); err != nil {
			return fmt.Errorf("mpd authentication: %w", err)
		}
	}
	if partition != "" {
		if _, err := c.Do(ctx, "partition", partition); err != nil {
			return fmt.Errorf("mpd partition: %w", err)
		}
	}
	return ctx.Err()
}

// Close interrupts outstanding I/O and can run concurrently with Do.
func (c *Client) Close() error {
	err := c.conn.Close()
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// Do returns the last value of each case-sensitive response field.
// A canceled in-flight command or incomplete response closes the session.
func (c *Client) Do(ctx context.Context, command string, args ...string) (map[string]string, error) {
	fields := make(map[string]string)
	err := c.request(ctx, command, args, func(k, v string) { fields[k] = v })
	if err != nil {
		return nil, err
	}
	return fields, nil
}

// Commands lists all commands permitted for this session.
func (c *Client) Commands(ctx context.Context) (map[string]bool, error) {
	commands := make(map[string]bool)
	err := c.request(ctx, "commands", nil, func(k, v string) {
		if k == "command" {
			commands[v] = true
		}
	})
	if err != nil {
		return nil, err
	}
	return commands, nil
}

func (c *Client) request(ctx context.Context, command string, args []string, field func(string, string)) error {
	if command != "idle" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	line, err := encode(command, args)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case c.busy <- struct{}{}:
		defer func() { <-c.busy }()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// MPD has no request IDs. Discard the connection if we lose framing.
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	if _, err = io.WriteString(c.conn, line); err == nil {
		err = c.response(field)
	}
	if !stop() {
		return ctx.Err()
	}
	if err != nil && !IsACK(err) {
		_ = c.Close()
	}
	if command == "password" && IsACK(err) {
		return ackError("mpd: password rejected")
	}
	return err
}

var escape = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

func encode(command string, args []string) (string, error) {
	if command == "" || len(command) >= maxLine || strings.Trim(command, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		return "", errors.New("mpd: invalid command")
	}
	var b strings.Builder
	b.WriteString(command)
	for _, arg := range args {
		if len(arg) >= maxLine || !utf8.ValidString(arg) || strings.IndexFunc(arg, unicode.IsControl) >= 0 {
			return "", errors.New("mpd: invalid argument")
		}
		b.WriteString(` "`)
		b.WriteString(escape.Replace(arg))
		b.WriteByte('"')
		if b.Len() >= maxLine {
			return "", errors.New("mpd: command too long")
		}
	}
	b.WriteByte('\n')
	return b.String(), nil
}

func (c *Client) readLine() (string, error) {
	line, err := c.reader.ReadSlice('\n')
	if err != nil {
		return "", err
	}
	return string(line[:len(line)-1]), nil
}

func (c *Client) response(field func(string, string)) error {
	for total := 0; total < maxResponse; {
		line, err := c.readLine()
		if err != nil {
			return err
		}
		total += len(line) + 1
		if line == "OK" {
			return nil
		}
		if strings.HasPrefix(line, "ACK ") {
			return ackError(line)
		}
		k, v, ok := strings.Cut(line, ": ")
		if !ok || k == "" || k == "binary" {
			return errors.New("mpd: invalid text response")
		}
		field(k, v)
	}
	return errors.New("mpd: response too large")
}
