package playback

import (
	"context"
	"errors"
	"testing"
)

type openingPlayer struct {
	Player
	cancel context.CancelFunc
	closed int
}

func (p *openingPlayer) OpenContext(context.Context, string) error {
	p.cancel()
	return nil
}
func (p *openingPlayer) OpenReaderContext(context.Context, string, []byte) error {
	return errors.New("unexpected byte source")
}
func (p *openingPlayer) Close() error { p.closed++; return nil }

func TestCanceledPreparationNeverTransfersPlayer(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := &openingPlayer{cancel: cancel}
	calls := 0
	factory := PlayerFactory(func(Options) LoadablePlayer { calls++; return p })
	for range 2 {
		got, err := factory.Prepare(ctx, Source{Path: "song"}, Options{})
		if !errors.Is(err, context.Canceled) || got != nil {
			t.Fatalf("Prepare = %v, %v", got, err)
		}
	}
	if calls != 1 || p.closed != 1 {
		t.Fatalf("constructed %d players, closed %d", calls, p.closed)
	}
}
