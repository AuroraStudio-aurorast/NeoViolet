package mpd

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Exercise the production wire client even when no daemon is installed.
// Simulate an external replacement reusing the same numeric song ID.
func TestLostOwnership(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var replaced atomic.Bool
	done := make(chan struct{})
	t.Cleanup(func() { _ = ln.Close(); <-done })
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprintln(conn, "OK MPD 0.23.5")
		r := bufio.NewScanner(conn)
		uri := ""
		state := "stop"
		for r.Scan() {
			cmd, arg, _ := strings.Cut(r.Text(), " ")
			switch cmd {
			case "commands":
				for _, c := range strings.Fields("status playlistid addid deleteid playid pause seekid single stop") {
					fmt.Fprintln(conn, "command: "+c)
				}
			case "status":
				fmt.Fprintln(conn, "repeat: 0\nrandom: 0\nconsume: 0\nsingle: 1\nstate: "+state)
				if uri == "" {
					fmt.Fprintln(conn, "playlistlength: 0")
				} else {
					fmt.Fprintln(conn, "playlistlength: 1")
					if replaced.Load() {
						fmt.Fprintln(conn, "playlist: 3")
					} else {
						fmt.Fprintln(conn, "playlist: 2")
					}
				}
				if state == "play" {
					fmt.Fprintln(conn, "songid: 7\naudio: 44100:16:2\nduration: 10")
				}
			case "addid":
				uri = strings.Trim(arg, "\"")
				fmt.Fprintln(conn, "Id: 7")
			case "playlistid":
				if replaced.Load() {
					uri = "someone-else.flac"
				}
				fmt.Fprintln(conn, "Id: 7\nfile: "+uri)
			case "playid":
				state = "play"
			default:
				t.Errorf("unexpected mutation: %s", cmd)
			}
			fmt.Fprintln(conn, "OK")
		}
	}()
	factory := Factory(config.MPDConfig{Address: ln.Addr().String()}, "")
	src := playback.Source{Path: "https://example.org/song.wav?token=private", Data: []byte("RIFF")}
	p, err := factory.Prepare(t.Context(), src, playback.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	if strings.Contains(p.Path(), "private") {
		t.Fatal("exposed URL credentials")
	}
	if err = p.Play(); err != nil {
		t.Fatal(err)
	}
	if err = p.Play(); err != nil {
		t.Fatal(err)
	}
	replaced.Store(true)
	if err = p.Seek(time.Second); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	if err = p.Close(); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
}
