package fair

import (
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
func (fx *fixture) crownAs(t *testing.T, user snowflake.ID, isAdmin bool, queen snowflake.ID) (string, error) {
	t.Helper()
	e, sent := coretest.Modal(t, "fair:crown", nil, func(p map[string]any) {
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
	feats := map[snowflake.ID]bool{}
	fx.m.Feat = func(_ context.Context, _, user snowflake.ID, queen bool, role snowflake.ID, until time.Time) error {
		if role == 0 || !until.Equal(fx.m.server(guildID).crownEnds()) {
			t.Error("a feat without its role or day", role, until)
		}
		feats[user] = queen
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
	if _, err := fx.crownAs(t, 10, true, queenRole); err == nil || !strings.Contains(err.Error(), "still on") {
		t.Fatal("crowned before the fair opened", err)
	}
	fx.clock = fx.m.server(guildID).opens.Add(time.Minute)
	if _, err := fx.crownAs(t, 10, false, queenRole); err == nil || !strings.Contains(err.Error(), "only this server's admins") {
		t.Fatal("a member crowned the winners", err)
	}
	said, err := fx.crownAs(t, 99, true, queenRole)
	if err != nil || !strings.Contains(said, "**candy canes** won the prank war") || !strings.Contains(said, "**king of mischief:** <@10>") || !strings.Contains(said, "**queen of mischief:** <@11>") || strings.Contains(said, "<@12>") || strings.Contains(said, "<@20>") {
		t.Fatal(said, err)
	}
	king, queen := fx.roleNamed(kingName), fx.roleNamed(queenName)
	if king == 0 || queen == 0 {
		t.Fatal("the crowns weren't made once each", fx.r.roles)
	}
	has := func(u, role snowflake.ID) bool { return slices.Contains(fx.r.members[u].RoleIDs, role) }
	if !has(10, king) || has(10, queen) || !has(11, queen) || has(11, king) || has(12, king) || has(20, king) {
		t.Fatal("the crowns went to the wrong people")
	}
	if len(feats) != 2 || feats[10] || !feats[11] {
		t.Fatal("the feats", feats)
	}
	// Again, with a different queen role: nobody gets a second crown, and
	// the one who isn't a queen any more is a king.
	if _, err := fx.crownAs(t, 99, true, snowflake.ID(78)); err != nil {
		t.Fatal(err)
	}
	if fx.roleNamed(kingName) != king || !has(11, king) || has(11, queen) {
		t.Fatal("crowning again changed the wrong things")
	}
	// The fair never deletes them: /pp keeps them after.
	fx.later(fx.m.server(guildID).crownEnds().Sub(fx.clock) + time.Minute)
	if fx.roleNamed(kingName) != king || fx.roleNamed(queenName) != queen {
		t.Fatal("the fair took the crowns back")
	}
	var kept int
	if err := fx.db.QueryRow(ctx, `select count(*) from fair_crown where guild_id = $1`, int64(guildID)).Scan(&kept); err != nil || kept != 1 {
		t.Fatal("the crowns were forgotten", kept, err)
	}
	if png, err := crownIcon(); err != nil || len(png) == 0 || len(png) > 256<<10 {
		t.Fatal("the crown's icon", len(png), err)
	}
}
