package pp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// A feat is given once, kept across a restart, written up on the status
// card and crowns the screen.
func TestFeats(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	g := snowflake.New(time.Now()) + snowflake.ID(time.Now().UnixNano()%4096)
	m := &Module{db: db, now: time.Now}
	if err := m.Feat(ctx, g, 5, "nothing"); err == nil {
		t.Fatal("gave a feat that doesn't exist")
	}
	for range 2 {
		if err := m.Feat(ctx, g, 5, FeatMischiefQueen); err != nil {
			t.Fatal(err)
		}
	}
	if held := m.feats.of(g, 5); len(held) != 1 || !crowned(held) || crowned(m.feats.of(g, 6)) {
		t.Fatal("held", held)
	}
	var again featBook
	if err := loadFeats(ctx, db, &again); err != nil {
		t.Fatal(err)
	}
	held := again.of(g, 5)
	got := featLines(held)
	if len(held) != 1 || !strings.Contains(got, "**feat of strength: queen of mischief**") || !strings.Contains(got, "the 2026 midwinter fair's pre-event") || !strings.Contains(got, "-# reward: the queen of mischief role, worn until april 2027. earned <t:") {
		t.Fatal(got)
	}
	if featLines(nil) != "" {
		t.Fatal("lines for nobody")
	}
}
