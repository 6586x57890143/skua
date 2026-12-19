package fair

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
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
	if got := text(fx.r.posts[channelOf(1)]); !strings.Contains(got, "prank the other teams") || !strings.Contains(got, "can prank another team with headless gingerbread men") || !strings.Contains(got, "nobody has pranked your team yet") {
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
	theirs, ours := fx.prankCard(t, 1), fx.prankCard(t, 0)
	if !strings.Contains(theirs, "pranked by the candy canes") || !strings.Contains(theirs, "the candy canes buried your gumdrop roof under a mountain of half-licked candy canes") || !strings.Contains(theirs, "more arrive") || !strings.Contains(theirs, "`nice 'stall'`") || strings.Contains(theirs, "<@10>") {
		t.Fatal("the victims saw", theirs)
	}
	if got := fx.r.posts[channelOf(1)]; len(got[len(got)-1].Files) != 1 || got[len(got)-1].Files[0].Name != prankPic {
		t.Fatal("the victims got no picture")
	}
	if got := len(noGuide(fx.r.posts[channelOf(0)])); got != 0 {
		t.Fatalf("%d messages to the pranksters", got)
	}
	if !strings.Contains(ours, "**your team pulled** 1. the latest one buried the gingerbread's gumdrop roof under a mountain of half-licked candy canes") {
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

	fx.tidied()
	// Still one card up, each before it taken down.
	if up := fx.up(1); up != 1 {
		t.Fatalf("%d prank cards up after six pranks", up)
	}
	if got := fx.prankCard(t, 1); strings.Count(got, "\n- the candy canes") != messShows-1 || !strings.Contains(got, "and 2 more") {
		t.Fatal("the rest of the mess", got)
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
	if _, err := fx.act(t, 20, clean); err != nil {
		t.Fatal(err)
	}
	fx.tidied()
	if got := fx.prankCard(t, 1); !strings.Contains(got, "and 1 more") || !fx.r.deleted[9] {
		t.Fatal("after a clean-up from an old card", got, fx.r.deleted)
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

	if _, err := fx.act(t, 20, "fair:pranksby:1"); err == nil || !strings.Contains(err.Error(), "only admins") {
		t.Fatal("a member saw who pulled them", err)
	}
	if said, err := fx.asAdmin(t, 99, "fair:pranksby:1"); err != nil || strings.Count(said, "from the candy canes") != 6 || !strings.Contains(said, "<@10> from the candy canes, bury it `nice 'stall'`") {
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

// prankCard is team i's prank card as it stands.
func (fx *fixture) prankCard(t *testing.T, i int) string {
	t.Helper()
	_, msg, err := loadPost(context.Background(), fx.db, guildID, mischiefKey(i))
	if err != nil || msg == 0 {
		t.Fatal("no prank card", err)
	}
	if u, ok := fx.r.edited[msg]; ok {
		return coretest.Text("", *u.Components)
	}
	posts := fx.r.posts[channelOf(i)]
	return text(posts[len(posts)-1:])
}

// tidied has everything skua threw out taken down.
func (fx *fixture) tidied() {
	for len(fx.m.litter[guildID]) > 0 {
		fx.m.tidy(context.Background(), guildID)
	}
}

// A clean-up whose edit fails is shown at the next turn, and a card asked
// for once the fair is open is the closed one.
func TestPrankCardCatchesUp(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	fx.people(10, 2, 5, roleOf(0))
	fx.people(20, 2, 5, roleOf(1))
	fx.dealt(t)
	fx.keep()
	for _, u := range []snowflake.ID{10, 11} {
		if _, err := fx.pull(t, u, 1, 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	b, err := loadMess(ctx, fx.db, guildID, 1)
	if err != nil || len(b.standing) != 2 {
		t.Fatal(b, err)
	}
	fx.r.failEdit = answer(http.StatusBadGateway)
	if _, err := fx.act(t, 20, fmt.Sprintf("fair:clean:%d", b.standing[0].id)); err == nil {
		t.Fatal("the edit didn't fail")
	}
	fx.r.failEdit = nil
	fx.later(tick)
	if got := fx.prankCard(t, 1); strings.Contains(got, "also on your stall") || !strings.Contains(got, "pranked by the candy canes") {
		t.Fatal("the card never caught up", got)
	}
	fx.clock = opening
	fx.keep()
	if _, err := fx.act(t, 20, fmt.Sprintf("fair:clean:%d", b.standing[1].id)); err != nil {
		t.Fatal(err)
	}
	if got := fx.prankCard(t, 1); !strings.Contains(got, "the pranks are over") || strings.Contains(got, "pull a prank") {
		t.Fatal("open again", got)
	}
}

// up is how many prank cards team i has that weren't taken down.
func (fx *fixture) up(i int) int {
	n := strings.Count(text(fx.r.posts[channelOf(i)]), "prank the other teams")
	for id := range fx.r.deleted {
		if id > 1000 { // one skua posted, not the test's own button's
			n--
		}
	}
	return n
}

// noGuide is posts that are neither a greeting nor a prank card.
func noGuide(posts []discord.MessageCreate) (out []discord.MessageCreate) {
	for _, p := range posts {
		if s := text([]discord.MessageCreate{p}); !strings.Contains(s, "welcome to team") && !strings.Contains(s, "prank the other teams") {
			out = append(out, p)
		}
	}
	return out
}

// Pranks at once on one team leave one card, and cleaning them all up
// leaves it clean.
func TestPranksAtOnce(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	fx.people(10, 8, 5, roleOf(0))
	fx.people(20, 2, 5, roleOf(1))
	fx.dealt(t)
	fx.keep()
	s := fx.m.server(guildID)
	var wg sync.WaitGroup
	for u := snowflake.ID(10); u < 14; u++ {
		wg.Go(func() {
			if _, err := addPrank(ctx, fx.db, guildID, 0, u, 1, 2, "", fx.clock); err != nil {
				t.Error(err)
			}
			if err := fx.m.postMischief(ctx, s, 1); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	fx.tidied()
	if up := fx.up(1); up != 1 {
		t.Fatalf("%d cards up", up)
	}
	for range 4 {
		b, err := loadMess(ctx, fx.db, guildID, 1)
		if err != nil || len(b.standing) == 0 {
			t.Fatal("nothing to clean", err)
		}
		if _, err := fx.act(t, 20, fmt.Sprintf("fair:clean:%d", b.standing[0].id)); err != nil {
			t.Fatal(err)
		}
	}
	if got := fx.prankCard(t, 1); !strings.Contains(got, "your stall is clean. your team has cleaned up 4 pranks") || strings.Contains(got, "clean it up") {
		t.Fatal(got)
	}
}

// What pranks left behind when each had its own card is taken down, and
// nothing else in the channel is.
func TestPrankTidy(t *testing.T) {
	fx := newFixture(t)
	fx.people(10, 18, 5)
	fx.dealt(t)
	fx.keep()
	ctx, ch := context.Background(), channelOf(1)
	_, card, _ := loadPost(ctx, fx.db, guildID, mischiefKey(1))
	_, hello, _ := loadPost(ctx, fx.db, guildID, greetKey(1))
	// All of it older than the card and newer than the greeting.
	if err := savePost(ctx, fx.db, guildID, mischiefKey(1), ch, 5000); err != nil {
		t.Fatal(err)
	}
	msg := func(id, author snowflake.ID, c discord.ContainerComponent) discord.Message {
		return discord.Message{ID: id, Author: discord.User{ID: author}, Components: []discord.LayoutComponent{c}}
	}
	old := brand.Card(brand.ColorWarn, Name, "pranked by the trees", "x", discord.NewActionRow(discord.NewSecondaryButton("who", "fair:prankby:4")))
	line := brand.Card(brand.ColorInfo, Name, "mischief", "someone from your team hid the trees' golden star")
	other := brand.Card(brand.ColorOK, Name, "a new teammate", "<@1> joined the team")
	fx.r.history = map[snowflake.ID][]discord.Message{ch: {
		msg(5000, selfID, mischiefCard(fx.m.server(guildID), 1, mess{}, false)),
		msg(4004, selfID, old), msg(4003, selfID, other), msg(4002, 77, line), msg(4001, selfID, line),
		msg(4000, selfID, mischiefCard(fx.m.server(guildID), 1, mess{}, false)), msg(hello, selfID, old),
	}}
	fx.m.looked = map[snowflake.ID]bool{} // as after a restart
	fx.m.lookForLitter(ctx, fx.m.server(guildID))
	fx.r.failDelete = answer(http.StatusBadGateway) // they wait their turn
	fx.m.tidy(ctx, guildID)
	fx.r.failDelete = nil
	fx.m.tidy(ctx, guildID)
	if len(fx.r.deleted) != tidies {
		t.Fatalf("%d went at one turn", len(fx.r.deleted))
	}
	fx.tidied()
	if want := map[snowflake.ID]bool{4004: true, 4001: true, 4000: true}; !maps.Equal(fx.r.deleted, want) {
		t.Fatal("took down", fx.r.deleted, card)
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
