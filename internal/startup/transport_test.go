package startup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
)

// After negotiation, the renderer may stop consuming messages for an
// arbitrary time. Transport and state requests must still complete in order.
func TestTransportDuringStalledFrontend(t *testing.T) {
	m, conn, decoder := client(t, false, "")
	send(t, m, conn, `{"type":"client_hello","client":"neoviolet-gui","protocol":1,"capabilities":["settings_preferences"]}`)
	read(t, decoder, "preferences")
	m.initPlayer()
	wait := m.waitIPC()
	frontend := make(chan any, 1)
	go func() { frontend <- wait() }()
	write := func(msg ipc.Message) {
		t.Helper()
		if err := json.NewEncoder(conn).Encode(msg); err != nil {
			t.Fatal(err)
		}
	}
	receipt := func(id, status string) {
		t.Helper()
		result := read(t, decoder, "result")
		if result["request_id"] != id || result["status"] != status {
			t.Fatalf("expected %s %s, got %v", id, status, result)
		}
	}
	before := m.player.Audio.Volume
	volume := .36
	write(ipc.Message{Type: "set_volume", RequestID: "v", Volume: &volume})
	receipt("v", "succeeded")
	write(ipc.Message{Type: "get_state", RequestID: "g"})
	if got := read(t, decoder, "preferences")["revision"]; got != float64(2) {
		t.Fatalf("stale preferences %v", got)
	}
	receipt("g", "succeeded")
	if m.player.Audio.Volume != before || m.host.Driver().Snapshot().Volume != volume {
		t.Fatal("transport depended on a UI update")
	}
	path := filepath.Join(t.TempDir(), "broken.wav")
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	write(ipc.Message{Type: "open", Path: path, RequestID: "bad"})
	receipt("bad", "accepted")
	receipt("bad", "failed")
	if _, err := fmt.Fprintln(conn, `{"type":"open_settings","request_id":"ui"}`); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-frontend:
		e, ok := msg.(ipc.Event)
		if !ok || e.Message.Type != "open_settings" {
			t.Fatalf("unexpected UI message %T", msg)
		}
		m.Update(e)
	case <-time.After(2 * time.Second):
		t.Fatal("presentation request never reached UI")
	}
	if m.player.Audio.Volume != volume || m.cfg.DefaultVolume != volume {
		t.Fatal("volume not reflected when UI resumed")
	}
}
