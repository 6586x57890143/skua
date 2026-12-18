package fair

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core/coretest"
)

// pull is user sending a prank of kind on team to, with note.
func (fx *fixture) pull(t *testing.T, user snowflake.ID, to, kind int, note string) (string, error) {
	t.Helper()
	e, sent := coretest.Modal(t, fmt.Sprintf("fair:prank:%d", to), map[string]string{"note": note}, func(p map[string]any) {
		p["member"].(map[string]any)["user"].(map[string]any)["id"] = user.String()
		d := p["data"].(map[string]any)
		d["components"] = append(d["components"].([]any), map[string]any{"type": 18, "component": map[string]any{"type": 3, "custom_id": "kind", "values": []any{fmt.Sprint(kind)}}})
	})
	e.GenericEvent = events.NewGenericEvent(&bot.Client{Rest: fx.r}, 0, 0)
	e.Respond = func(_ discord.InteractionResponseType, d discord.InteractionResponseData, _ ...rest.RequestOpt) error {
		if m, ok := d.(discord.MessageCreate); ok {
			*sent = append(*sent, m)
		}
		return nil
	}
	err := fx.m.modal(context.Background(), e)
	return fx.said(*sent), err
}

func TestPranks(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	fx.people(10, 8, 5, roleOf(0))
	fx.people(20, 2, 5, roleOf(1))
	if _, err := fx.act(t, 10, "fair:prank"); err == nil {
		t.Fatal("a prank before the teams were picked")
	}
	fx.dealt(t)
	fx.keep()
	if got := text(fx.r.posts[channelOf(1)]); !strings.Contains(got, "prank the other teams") || !strings.Contains(got, "your team pranks with headless gingerbread men") {
		t.Fatal("no guide in a team channel", got)
	}
	if !strings.Contains(text(fx.r.posts[callsCh]), "press **pull a prank** in your team channel") {
		t.Fatal("the server wasn't told")
	}
	if said, err := fx.act(t, 10, "fair:prank"); err != nil || !strings.Contains(said, "which team gets it") || strings.Contains(said, "candy canes") {
		t.Fatal(said, err)
	}
	// Picking a team opens the prank form at once, reading nothing.
	if _, err := fx.act(t, 10, "fair:prankat:0", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.act(t, 10, "fair:prankat:0", "0"); err == nil {
		t.Fatal("a form to prank your own team")
	}
	if _, err := fx.act(t, 10, "fair:prankat", "1"); err != nil {
		t.Fatal("a menu from before the fix", err)
	}
	if _, err := fx.pull(t, 10, 0, 0, ""); err == nil || !strings.Contains(err.Error(), "own team") {
		t.Fatal("pranked its own team", err)
	}
	fx.m.Screen = blocks("rude")
	if _, err := fx.pull(t, 10, 1, 0, "how rude"); err == nil || !strings.Contains(err.Error(), "won't send") {
		t.Fatal("sent a blocked note", err)
	}
	if said, err := fx.pull(t, 10, 1, 0, "nice `stall`"); err != nil || !strings.Contains(said, "have been pranked") {
		t.Fatal(said, err)
	}
	theirs, ours := text(fx.r.posts[channelOf(1)]), text(fx.r.posts[channelOf(0)])
	if !strings.Contains(theirs, "pranked by the candy canes") || !strings.Contains(theirs, "the candy canes buried your gumdrop roof under a mountain of half-licked candy canes") || !strings.Contains(theirs, "more arrive") || !strings.Contains(theirs, "`nice 'stall'`") || strings.Contains(theirs, "<@10>") {
		t.Fatal("the victims saw", theirs)
	}
	if got := fx.r.posts[channelOf(1)]; len(got[len(got)-1].Files) != 1 || got[len(got)-1].Files[0].Name != prankPic {
		t.Fatal("the victims got no picture")
	}
	if !strings.Contains(ours, "someone from your team buried the gingerbread's gumdrop roof under a mountain of half-licked candy canes") {
		t.Fatal("the pranksters saw", ours)
	}
	if said, err := fx.pull(t, 10, 1, 1, ""); err == nil && !strings.Contains(said, "not long ago") {
		t.Fatal("two pranks in two hours", said, err)
	}
	// The button says when, before any menu.
	if _, err := fx.act(t, 10, "fair:prank"); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("your next prank is ready <t:%d:R>", fx.clock.Add(prankEvery).Unix())) {
		t.Fatal("the button didn't say when", err)
	}
	// Six an hour at most on one team.
	for u := snowflake.ID(11); u < 16; u++ {
		if said, err := fx.pull(t, u, 1, int(u)%len(pranks), ""); err != nil || !strings.Contains(said, "have been pranked") {
			t.Fatal(u, said, err)
		}
	}
	if said, _ := fx.pull(t, 16, 1, 2, ""); !strings.Contains(said, "already a mess") {
		t.Fatal("a seventh prank in an hour", said)
	}

	// Cleaning up: only the victims, once.
	var first int64
	if err := fx.db.QueryRow(ctx, `select min(id) from fair_prank`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	clean := fmt.Sprintf("fair:clean:%d", first)
	if _, err := fx.act(t, 10, clean); err == nil || !strings.Contains(err.Error(), "only the gingerbread") {
		t.Fatal("the pranksters cleaned up", err)
	}
	if said, err := fx.act(t, 20, clean); err != nil || !strings.Contains(said, "cleaned up by the gingerbread") || strings.Contains(said, "nice stall") {
		t.Fatal(said, err)
	}
	if _, err := fx.act(t, 21, clean); err == nil || !strings.Contains(err.Error(), "already cleaned") {
		t.Fatal("cleaned twice", err)
	}
	by := fmt.Sprintf("fair:prankby:%d", first)
	if _, err := fx.act(t, 20, by); err == nil || !strings.Contains(err.Error(), "only admins") {
		t.Fatal("a member saw who pulled it", err)
	}
	if said, err := fx.asAdmin(t, 99, by); err != nil || !strings.Contains(said, "<@10> pulled it for the candy canes") {
		t.Fatal(said, err)
	}

	// The fair card keeps the tally.
	s := fx.m.server(guildID)
	card, _, err := fx.m.ladderCard(ctx, s, s.when(fx.clock))
	if err != nil {
		t.Fatal(err)
	}
	if got := coretest.Text("", []discord.LayoutComponent{card}); !strings.Contains(got, "most pranks: the **candy canes** (6) · most pranked: the **gingerbread** (6) · cleaned up: 1 of 6") {
		t.Fatal(got)
	}

	// The fair opens: it's over.
	fx.clock = opening
	fx.keep()
	if got := text(fx.r.posts[fairCh]); !strings.Contains(got, "the mischief is over") || !strings.Contains(got, "the **candy canes** pulled the most, 6 pranks") {
		t.Fatal(got)
	}
	if _, err := fx.act(t, 16, "fair:prank"); err == nil || !strings.Contains(err.Error(), "pranks are over") {
		t.Fatal("a prank after the open", err)
	}
}

// Every prank reads right for every pair of teams, and fits a menu.
func TestPrankLines(t *testing.T) {
	for k := range pranks {
		for from := range Stalls {
			for to := range Stalls {
				if from == to {
					continue
				}
				for _, line := range []string{did(k, from, to, true), did(k, from, to, false), after(k, from)} {
					if strings.Contains(line, "%!") || strings.Contains(line, "  ") {
						t.Fatal(k, from, to, line)
					}
				}
				if got := clip(did(k, from, to, false), 100); len([]rune(got)) > 100 {
					t.Fatal("too long for a menu", got)
				}
			}
		}
	}
}

// noPranks is posts without the prank game's.
func noPranks(posts []discord.MessageCreate) (out []discord.MessageCreate) {
	for _, p := range posts {
		if !strings.Contains(text([]discord.MessageCreate{p}), "prank") {
			out = append(out, p)
		}
	}
	return out
}

// A prank card talked over is posted again at the bottom, the old one taken
// down, and one nobody wrote under stays where it is.
func TestPrankCardStaysDown(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 18, 5)
	fx.dealt(t)
	fx.keep()
	ch := channelOf(1)
	_, first, err := loadPost(context.Background(), fx.db, guildID, mischiefKey(1))
	if err != nil || first == 0 {
		t.Fatal("no card", err)
	}
	cards := func() int { return strings.Count(text(fx.r.posts[ch]), "prank the other teams") }
	fx.r.history = map[snowflake.ID][]discord.Message{ch: {{ID: first}}}
	fx.later(bumpEvery)
	if n := cards(); n != 1 {
		t.Fatalf("%d cards with nothing under the first", n)
	}
	fx.r.mu.Lock()
	fx.r.history[ch] = []discord.Message{{ID: first + 500}}
	fx.r.mu.Unlock()
	fx.later(time.Minute)
	if n := cards(); n != 1 {
		t.Fatalf("moved down %d times within %s", n-1, bumpEvery)
	}
	fx.later(bumpEvery)
	_, now, _ := loadPost(context.Background(), fx.db, guildID, mischiefKey(1))
	if n := cards(); n != 2 || now == first || !fx.r.deleted[first] {
		t.Fatalf("%d cards, kept %d, old one deleted: %v", n, now, fx.r.deleted[first])
	}
}
