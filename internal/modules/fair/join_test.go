package fair

import (
	"context"
	"math/rand/v2"
	"testing"

	"github.com/disgoorg/snowflake/v2"
)

// A joiner goes where the fewest play, unless that team has grown well past
// the rest.
func TestShortest(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	size := [Stalls]int{26, 26, 27, 25, 26, 26, 28, 28, 29}
	keen := [Stalls]int{7, 4, 3, 5, 6, 9, 1, 5, 4}
	if got := shortest(size, keen, r); got != 6 {
		t.Fatal("not the quietest", got)
	}
	size[6] = 25 + joinSlack + 1
	if got := shortest(size, keen, r); got != 2 {
		t.Fatal("the quietest took everyone", got)
	}
	seen := map[int]bool{}
	for range 200 {
		seen[shortest([Stalls]int{}, [Stalls]int{}, r)] = true
	}
	if len(seen) != Stalls {
		t.Fatal("level teams aren't drawn evenly", seen)
	}
}

// Pranking, cleaning up and the night's games all count as playing, for
// three days.
func TestPlaying(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.people(20, 3, 5, roleOf(1))
	fx.dealt(t)
	if _, err := addPrank(ctx, fx.db, guildID, 0, 10, 1, 0, "", fx.clock); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.db.Exec(ctx, `update fair_prank set cleaned_by = 20, cleaned_at = $1`, fx.clock); err != nil {
		t.Fatal(err)
	}
	for _, u := range []snowflake.ID{21, 20} {
		if err := addDeed(ctx, fx.db, guildID, 1, 1, u, deedWord, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fx.db.Exec(ctx, `update fair_deed set at = $1`, fx.clock); err != nil {
		t.Fatal(err)
	}
	got, err := playing(ctx, fx.db, guildID, fx.clock.Add(-playingFor))
	if want := ([Stalls]int{1, 2}); err != nil || got != want {
		t.Fatal(got, err)
	}
	if got, err := playing(ctx, fx.db, guildID, fx.clock); err != nil || got != [Stalls]int{} {
		t.Fatal("still playing after it's old", got, err)
	}
}
