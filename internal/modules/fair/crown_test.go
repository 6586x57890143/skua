package fair

import (
	"bytes"
	"context"
	"slices"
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

const queenRole = snowflake.ID(77)

func (f *fake) DeleteRole(_, role snowflake.ID, _ ...rest.RequestOpt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.roles = slices.DeleteFunc(f.roles, func(r discord.Role) bool { return r.ID == role })
	f.deleted++
	for u, m := range f.members {
		m.RoleIDs = slices.DeleteFunc(m.RoleIDs, func(r snowflake.ID) bool { return r == role })
		f.members[u] = m
	}
	return nil
}

func (f *fake) UpdateRolePositions(_ snowflake.ID, to []discord.RolePositionUpdate, _ ...rest.RequestOpt) ([]discord.Role, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range to {
		for i := range f.roles {
			if f.roles[i].ID == u.ID {
				f.roles[i].Position = *u.Position
			}
		}
	}
	return f.roles, nil
}

// crownAs is user sending the crown form with queen as the queen role.
func (fx *fixture) crownAs(t *testing.T, k crowns, user snowflake.ID, isAdmin bool, queen snowflake.ID) (string, error) {
	t.Helper()
	e, sent := coretest.Modal(t, "fair:"+k.verb, nil, func(p map[string]any) {
		if isAdmin {
			admin(p)
		}
		p["member"].(map[string]any)["user"].(map[string]any)["id"] = user.String()
		p["data"].(map[string]any)["components"] = []any{map[string]any{"type": 18, "component": map[string]any{"type": 6, "custom_id": "queen", "values": []any{queen.String()}}}}
	})
	e.GenericEvent = events.NewGenericEvent(&bot.Client{Rest: fx.r}, 0, 0)
	e.Respond = func(_ discord.InteractionResponseType, d discord.InteractionResponseData, _ ...rest.RequestOpt) error {
		if m, ok := d.(discord.MessageCreate); ok {
			*sent = append(*sent, m)
		}
		return nil
	}
	answers := len(fx.r.answers)
	err := fx.m.modal(context.Background(), e)
	said := fx.said(*sent)
	for _, a := range fx.r.answers[answers:] {
		if a.Components != nil {
			said += coretest.Text("", *a.Components)
		}
	}
	return said, err
}

func (fx *fixture) roleNamed(name string) snowflake.ID {
	n, id := 0, snowflake.ID(0)
	for _, r := range fx.r.roles {
		if r.Name == name {
			n, id = n+1, r.ID
		}
	}
	if n > 1 {
		return 0
	}
	return id
}

func TestCrown(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	fx.people(10, 3, 5, roleOf(0))
	fx.r.members[11].RoleIDs = append(fx.r.members[11].RoleIDs, queenRole)
	fx.people(20, 2, 5, roleOf(1))
	feats := map[snowflake.ID]Crown{}
	fx.m.Feat = func(_ context.Context, _, user snowflake.ID, crown Crown, role snowflake.ID, until time.Time) error {
		if role == 0 || !until.Equal(fx.m.server(guildID).crownEnds(prankCrowns)) {
			t.Error("a feat without its role or day", role, until)
		}
		feats[user] = crown
		return nil
	}
	fx.dealt(t)
	fx.keep()
	for _, u := range []snowflake.ID{10, 11} {
		if _, err := fx.pull(t, u, 1, 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fx.pull(t, 20, 0, 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.crownAs(t, prankCrowns, 10, true, queenRole); err == nil || !strings.Contains(err.Error(), "still on") {
		t.Fatal("crowned before the fair opened", err)
	}
	fx.clock = fx.m.server(guildID).opens.Add(time.Minute)
	if _, err := fx.crownAs(t, prankCrowns, 10, false, queenRole); err == nil || !strings.Contains(err.Error(), "only this server's admins") {
		t.Fatal("a member crowned the winners", err)
	}
	said, err := fx.crownAs(t, prankCrowns, 99, true, queenRole)
	if err != nil || !strings.Contains(said, "**candy canes** won the prank war") || !strings.Contains(said, "**king of mischief:** <@10>") || !strings.Contains(said, "**queen of mischief:** <@11>") || strings.Contains(said, "<@12>") || strings.Contains(said, "<@20>") {
		t.Fatal(said, err)
	}
	kingName, queenName := prankCrowns.name[0], prankCrowns.name[1]
	king, queen := fx.roleNamed(kingName), fx.roleNamed(queenName)
	if king == 0 || queen == 0 {
		t.Fatal("the crowns weren't made once each", fx.r.roles)
	}
	has := func(u, role snowflake.ID) bool { return slices.Contains(fx.r.members[u].RoleIDs, role) }
	if !has(10, king) || has(10, queen) || !has(11, queen) || has(11, king) || has(12, king) || has(20, king) {
		t.Fatal("the crowns went to the wrong people")
	}
	if len(feats) != 2 || feats[10] != MischiefKing || feats[11] != MischiefQueen {
		t.Fatal("the feats", feats)
	}
	// Again, with a different queen role: nobody gets a second crown, and
	// the one who isn't a queen any more is a king.
	if _, err := fx.crownAs(t, prankCrowns, 99, true, snowflake.ID(78)); err != nil {
		t.Fatal(err)
	}
	if fx.roleNamed(kingName) != king || !has(11, king) || has(11, queen) {
		t.Fatal("crowning again changed the wrong things")
	}
	// The fair never deletes them: /pp keeps them after.
	fx.later(fx.m.server(guildID).crownEnds(prankCrowns).Sub(fx.clock) + time.Minute)
	if fx.roleNamed(kingName) != king || fx.roleNamed(queenName) != queen {
		t.Fatal("the fair took the crowns back")
	}
	var kept int
	if err := fx.db.QueryRow(ctx, `select count(*) from fair_crown where guild_id = $1`, int64(guildID)).Scan(&kept); err != nil || kept != 1 {
		t.Fatal("the crowns were forgotten", kept, err)
	}
	if png, err := prankCrowns.icon(); err != nil || len(png) == 0 || len(png) > 256<<10 {
		t.Fatal("the crown's icon", len(png), err)
	}
}

// The fair's winners are crowned once it's over, for a year: whoever played
// a night for the team that won, beside any crown from the prank war.
func TestWinterCrown(t *testing.T) {
	ctx := context.Background()
	fx := newFixture(t)
	fx.people(10, 4, 5, roleOf(0))
	fx.r.members[11].RoleIDs = append(fx.r.members[11].RoleIDs, queenRole)
	fx.people(20, 2, 5, roleOf(1))
	feats, given := map[snowflake.ID][]Crown{}, map[snowflake.ID]snowflake.ID{}
	fx.m.Feat = func(_ context.Context, _, user snowflake.ID, crown Crown, role snowflake.ID, until time.Time) error {
		if crown >= WinterGod && !until.Equal(time.Date(2028, time.January, 1, 5, 0, 0, 0, time.UTC)) {
			t.Error("free until", until)
		}
		feats[user], given[user] = append(feats[user], crown), role
		return nil
	}
	fx.dealt(t)
	fx.keep()
	if _, err := fx.pull(t, 10, 1, 0, ""); err != nil {
		t.Fatal(err)
	}
	s := fx.m.server(guildID)
	fx.clock = s.opens.Add(time.Minute)
	if _, err := fx.crownAs(t, prankCrowns, 99, true, queenRole); err != nil {
		t.Fatal(err)
	}
	// 10, 11 and 20 play a night; 12 does one thing, 13 nothing.
	for _, d := range []struct {
		u     snowflake.ID
		stall int
		kind  string
	}{{10, 0, deedClue}, {10, 0, deedFile}, {11, 0, deedClue}, {11, 0, deedSign}, {12, 0, deedClue}, {20, 1, deedClue}, {20, 1, deedFile}} {
		if err := addDeed(ctx, fx.db, guildID, 1, d.stall, d.u, d.kind, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fx.crownAs(t, winterCrowns, 99, true, queenRole); err == nil || !strings.Contains(err.Error(), "isn't over yet") {
		t.Fatal("crowned before the end", err)
	}
	fx.m.change(guildID, false, func(s *server) { s.won = []int{0} })
	if _, err := fx.crownAs(t, winterCrowns, 10, false, queenRole); err == nil {
		t.Fatal("a member crowned the winners")
	}
	for range 2 { // safe to press again
		said, err := fx.crownAs(t, winterCrowns, 99, true, queenRole)
		if err != nil || !strings.Contains(said, "**candy canes** won the midwinter fair") || !strings.Contains(said, "**winter god:** <@10>") || !strings.Contains(said, "**winter goddess:** <@11>") || strings.Contains(said, "<@12>") || strings.Contains(said, "<@13>") || strings.Contains(said, "<@20>") {
			t.Fatal(said, err)
		}
	}
	god, queen, king := fx.roleNamed("winter god"), fx.roleNamed("winter goddess"), fx.roleNamed("king of mischief")
	has := func(u, role snowflake.ID) bool { return role != 0 && slices.Contains(fx.r.members[u].RoleIDs, role) }
	if !has(10, god) || !has(10, king) || !has(11, queen) || has(11, god) || has(12, god) || has(13, god) || has(20, god) {
		t.Fatal("the crowns went to the wrong people", fx.r.roles)
	}
	if !slices.Equal(feats[10], []Crown{MischiefKing, WinterGod, WinterGod}) || !slices.Equal(feats[11], []Crown{WinterGoddess, WinterGoddess}) {
		t.Fatal("the feats", feats)
	}
	// Roles deleted by hand are made again on the next press, one or both,
	// and everyone gets the new ones.
	for _, names := range [][]string{{"winter god"}, {"winter god", "winter goddess"}} {
		var lost []snowflake.ID
		for _, name := range names {
			lost = append(lost, fx.roleNamed(name))
		}
		for _, role := range lost {
			_ = fx.r.DeleteRole(guildID, role)
		}
		if said, err := fx.crownAs(t, winterCrowns, 99, true, queenRole); err != nil || !strings.Contains(said, "<@10>") {
			t.Fatal(said, err)
		}
		g, q := fx.roleNamed("winter god"), fx.roleNamed("winter goddess")
		if slices.Contains(lost, g) || slices.Contains(lost, q) || !has(10, g) || !has(11, q) || !has(10, king) || given[10] != g || given[11] != q {
			t.Fatal("deleted crowns weren't made again", lost, g, q, given)
		}
	}
	ice, err := winterCrowns.icon()
	if gold, _ := prankCrowns.icon(); err != nil || bytes.Equal(ice, gold) {
		t.Fatal("the winter crown isn't ice", err)
	}
}
