package purge

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/guard"
)

// Active catches the index up, then counts each member's messages since a
// time: everything skua can read, nothing before it.
func TestActive(t *testing.T) {
	now := time.Now()
	f := server(t, now)
	m := New(guard.New(), nil, slog.New(slog.DiscardHandler), nil)
	m.pace = newPacer(1e9)
	got, err := m.Active(context.Background(), f, guildID, now.Add(-7*24*time.Hour), []snowflake.ID{me, them, 99})
	if err != nil {
		t.Fatal(err)
	}
	// In the last week: 95 recent in the text channel each, and my three in
	// the active thread; the month old ones and the archived thread's don't
	// count.
	if got[me] != 98 || got[them] != 95 || got[99] != 0 {
		t.Fatalf("active %v", got)
	}
	got, _ = m.Active(context.Background(), f, guildID, now.Add(-90*24*time.Hour), []snowflake.ID{me})
	if got[me] != 129 {
		t.Fatalf("over 90 days %v", got)
	}
	// Asked to stop waiting, it stops.
	f.hold = make(chan struct{})
	defer close(f.hold)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.Active(ctx, f, guildID, now, []snowflake.ID{me}); err == nil {
		t.Fatal("a cancelled ask answered")
	}
}
