package lovebird

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
)

// TestTheCard goes up once lovebird is set up, moves with it and comes down
// when it's shut.
func TestTheCard(t *testing.T) {
	h := newHouse(t)
	delete(h.m.set, guildID)
	h.rest.everyone = discord.PermissionViewChannel
	cards := func(want int, deleted ...snowflake.ID) {
		t.Helper()
		if n := len(h.rest.sent[loveCh]); n != want || !slices.Equal(h.rest.deleted, deleted) {
			t.Fatalf("%d cards posted, %v deleted; want %d, %v", n, h.rest.deleted, want, deleted)
		}
	}
	h.press(admin, custom("card")).has(t, "pick both channels first")
	h.pickChannel(admin, "channel", "4")
	cards(0)
	h.pickChannel(admin, "mods", "70").has(t, "a card that explains it goes up in <#4>")
	cards(1)
	c := h.rest.sent[loveCh][0]
	raw, _ := json.Marshal(c.Components)
	if c.Flags.Has(discord.MessageFlagEphemeral) || len(c.Files) != 1 || !strings.Contains(string(raw), custom("start")) {
		t.Errorf("the card: %+v", c)
	}
	// Set again as it was, there's nothing to do, and a restart remembers.
	h.pickChannel(admin, "mods", "70").hasnt(t, "goes up")
	cards(1)
	var err error
	if h.m.set, err = h.m.book.settings(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.pickChannel(admin, "channel", "4")
	cards(1)

	h.press(robin, custom("card")).has(t, "only this server's admins")
	h.press(admin, custom("card")).has(t, "✓ its card goes up again")
	cards(2, 1)
	h.pickChannel(admin, "mods")
	cards(2, 1, 2)
	if s := h.m.settingsOf(guildID); s.card != 0 || s.cardAt != 0 {
		t.Errorf("%+v", s)
	}

	// One she can't post is said, and tried again when asked.
	h.rest.told = nil
	h.pickChannel(admin, "mods", "70")
	cards(3, 1, 2)
	h.rest.fail = errors.New("no")
	h.press(admin, custom("card"))
	if len(h.rest.told) != 1 || !strings.Contains(h.rest.told[0], "couldn't post") || h.m.settingsOf(guildID).card != 3 {
		t.Errorf("told %q, %+v", h.rest.told, h.m.settingsOf(guildID))
	}
}

// TestOpeningFromTheCard answers beside it: the card is everyone's.
func TestOpeningFromTheCard(t *testing.T) {
	h := newHouse(t)
	h.press(robin, custom("start")).has(t, "find your bird", "before you join")
	h.settle(robin, "robin", "man")
	r := h.press(robin, custom("start"))
	r.has(t, "hello again, robin")
	if r.updated {
		t.Error("it wrote over the card")
	}
	h.nsfw = false
	h.press(robin, custom("start")).has(t, "isn't age-restricted")
}
