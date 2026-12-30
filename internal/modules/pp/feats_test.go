package pp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
)

// crownServer is liveryServer on the test database with a crown, role 40,
// sitting high above the anchor, and member 5's purse at purse.
func crownServer(t *testing.T, purse int64) (*Module, *roleRest) {
	t.Helper()
	db := testDB(t)
	for _, table := range []string{"pp_feat", "pp_ledger", "pp_member", "pp_guild"} {
		if _, err := db.Exec(context.Background(), `delete from `+table+` where guild_id = 3`); err != nil {
			t.Fatal(err)
		}
	}
	m, r := liveryServer()
	m.db = db
	r.roles = append(r.roles, discord.Role{ID: 40, Position: 8})
	s := m.st.server(3)
	today := DayOf(m.now())
	m.st.member(s, 3, 5, today).purse = purse
	s.append(5, today, reasonOpen, purse, nil)
	return m, r
}

// A feat is given once, kept across a restart and written up on the
// status card; its crown is worn free, then a week at a time.
func TestFeats(t *testing.T) {
	ctx := context.Background()
	m, r := crownServer(t, 0)
	today := DayOf(m.now())
	free := dayStart(today + 10)
	if err := m.Feat(ctx, 3, 5, "nothing", 0, time.Time{}); err == nil {
		t.Fatal("gave a feat that doesn't exist")
	}
	// Crowned king, then queen on a second crowning: one crown at a time.
	if err := m.Feat(ctx, 3, 5, FeatMischiefKing, 41, free); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.Feat(ctx, 3, 5, FeatMischiefQueen, 40, free); err != nil {
			t.Fatal(err)
		}
	}
	h, ok := m.feats.crown(3, 5, "")
	if held := m.feats.of(3, 5); len(held) != 2 || !ok || h.key != FeatMischiefQueen || h.role != 40 || !h.worn || h.until != today+10 || crowned(held) != "crown" || crowned(m.feats.of(3, 6)) != "" {
		t.Fatal("held", held)
	}
	if got := featLines(m.feats.of(3, 5)); !strings.Contains(got, "**feat of strength: queen of mischief**") || !strings.Contains(got, "the 2026 midwinter fair's pre-event") || !strings.Contains(got, "-# reward: the queen of mischief role, free until april 2027 and a week at a time after. earned <t:") || !strings.Contains(got, "worn until <t:") {
		t.Fatal(got)
	}
	if m.crownButtons(3, 5, today) != nil || m.crownButtons(3, 6, today) != nil {
		t.Fatal("the button to keep a crown shows with ten free days left, or to nobody's crown")
	}
	if m.crownButtons(3, 5, today+3) == nil {
		t.Fatal("no button to keep a crown a week before it runs out")
	}

	// A week costs half a silk livery with a device, and runs from the
	// end of what's paid, up to four weeks ahead.
	if err := m.wearCrown(ctx, 3, 5, ""); !errors.Is(err, errCrownShort) {
		t.Fatal("a crown worn without the pp", err)
	}
	s := m.st.server(3)
	price := m.st.crownPrice()
	if price != m.st.pot()*175/100 || price <= 0 {
		t.Fatal("a week of a crown costs", price)
	}
	s.mu.Lock()
	m.st.member(s, 3, 5, today).purse = 10 * price
	s.append(5, today, reasonOpen, 10*price, nil)
	s.mu.Unlock()
	for range 2 {
		if err := m.wearCrown(ctx, 3, 5, ""); err != nil {
			t.Fatal(err)
		}
	}
	if h, _ := m.feats.crown(3, 5, ""); h.until != today+24 || !h.worn {
		t.Fatal("two weeks paid run to", h.until-today)
	}
	if err := m.wearCrown(ctx, 3, 5, ""); !errors.Is(err, errCrownAhead) {
		t.Fatal("paid more than four weeks ahead", err)
	}
	s.mu.Lock()
	purse := m.st.member(s, 3, 5, today).purse
	s.mu.Unlock()
	rows, err := m.db.Query(ctx, `select reason, delta, inputs from pp_ledger where guild_id = 3 and user_id = 5 order by seq desc limit 1`)
	if err != nil {
		t.Fatal(err)
	}
	var reason string
	var delta int64
	var inputs []int64
	for rows.Next() {
		err = rows.Scan(&reason, &delta, &inputs)
	}
	rows.Close()
	if err != nil || purse != 8*price || reason != reasonCrown || delta != -price || len(inputs) != 1 || inputs[0] != today+24 {
		t.Fatal("the purse", purse, "and the ledger", reason, delta, inputs, err)
	}
	if !slices.Contains(r.writes, "add 40") {
		t.Fatal("the crown wasn't put on", r.writes)
	}

	// When it runs out it comes off, and the button wears it again.
	m.putAway(ctx, today+23)
	if h, _ := m.feats.crown(3, 5, ""); !h.worn {
		t.Fatal("put away a day early")
	}
	m.putAway(ctx, today+24)
	if h, _ := m.feats.crown(3, 5, ""); h.worn || !slices.Contains(r.writes, "remove 40") || !strings.Contains(featLines(m.feats.of(3, 5)), "put away for now") {
		t.Fatal("the crown stayed on", h, r.writes)
	}
	if m.crownButtons(3, 5, today+30) == nil {
		t.Fatal("no button to wear a put away crown again")
	}

	// The fair's crown is worn beside the prank war's, each with its own
	// button and week.
	r.roles = append(r.roles, discord.Role{ID: 42, Position: 9})
	if err := m.Feat(ctx, 3, 6, FeatMischiefKing, 40, free); err != nil {
		t.Fatal(err)
	}
	if err := m.Feat(ctx, 3, 6, FeatWinterGod, 42, dayStart(today+365)); err != nil {
		t.Fatal(err)
	}
	if held := m.feats.crowns(3, 6); len(held) != 2 || held[0].until != today+10 || held[1].until != today+365 {
		t.Fatal("two crowns", held)
	}
	if got := crowned(m.feats.of(3, 6)); got != "crown_ice" {
		t.Fatal("the winter crown shows as", got)
	}
	if row, ok := m.crownButtons(3, 6, today+9).(discord.ActionRowComponent); !ok || len(row.Components) != 1 {
		t.Fatal("a button for a crown with a year left", row)
	}
	if row, ok := m.crownButtons(3, 6, today+360).(discord.ActionRowComponent); !ok || len(row.Components) != 2 {
		t.Fatal("a button for each crown", row)
	}
	s.mu.Lock()
	m.st.member(s, 3, 6, today).purse = price
	s.append(6, today, reasonOpen, price, nil)
	s.mu.Unlock()
	if err := m.wearCrown(ctx, 3, 6, FeatWinterGoddess); !errors.Is(err, errNoCrown) {
		t.Fatal("wore a crown never won", err)
	}
	if err := m.wearCrown(ctx, 3, 6, FeatMischiefKing); err != nil {
		t.Fatal(err)
	}
	if held := m.feats.crowns(3, 6); held[0].until != today+17 || held[1].until != today+365 {
		t.Fatal("the week went to the wrong crown", held)
	}

	// Kept across a restart.
	var again featBook
	if err := loadFeats(ctx, m.db, &again); err != nil {
		t.Fatal(err)
	}
	if h, ok := again.crown(3, 5, ""); !ok || h.role != 40 || h.worn || h.until != today+24 || len(again.of(3, 5)) != 2 {
		t.Fatal("after a restart", again.of(3, 5))
	}

	// A crown an admin gave a permission is left alone.
	for i := range r.roles {
		if r.roles[i].ID == 40 {
			r.roles[i].Permissions = discord.PermissionAdministrator
		}
	}
	if err := m.wearCrown(ctx, 3, 5, ""); !errors.Is(err, errCrownMoved) {
		t.Fatal("handed out a role with a permission", err)
	}
	if featLines(nil) != "" {
		t.Fatal("lines for nobody")
	}
}

// Nobody leases a livery named for the fair's crowns.
func TestOwnNameCrown(t *testing.T) {
	for _, name := range []string{"king of mischief", "Lord of M i s-chief", "MISCHIEF", "winter god", "The Winter-Goddess"} {
		if _, err := ownName(name); !errors.Is(err, errOwnCrown) {
			t.Error(name, err)
		}
	}
	if _, err := ownName("the lamplighter"); err != nil {
		t.Fatal(err)
	}
}
