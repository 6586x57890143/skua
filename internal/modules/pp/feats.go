package pp

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

// Feats are things someone did once and keeps for good, written up the
// way an old MMO's feats of strength are: a name, what was done, and the
// reward. They show on the status card, and a crown on the screen.

// The prank war's feats, earned before the 2026 midwinter fair.
const (
	FeatMischiefKing  = "mischief_king_2026"
	FeatMischiefQueen = "mischief_queen_2026"
)

type feat struct{ name, did, reward string }

var featText = map[string]feat{
	FeatMischiefKing: {"king of mischief",
		"pull a prank for the team that won the prank war, the 2026 midwinter fair's pre-event",
		"the king of mischief role, worn until april 2027"},
	FeatMischiefQueen: {"queen of mischief",
		"pull a prank for the team that won the prank war, the 2026 midwinter fair's pre-event",
		"the queen of mischief role, worn until april 2027"},
}

// featHeld is a feat someone holds and when it was earned.
type featHeld struct {
	key string
	at  time.Time
}

// featBook is every feat held, by server and member.
type featBook struct {
	mu sync.Mutex
	by map[snowflake.ID]map[snowflake.ID][]featHeld
}

func (b *featBook) of(guild, user snowflake.ID) []featHeld {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.by[guild][user]
}

func (b *featBook) add(guild, user snowflake.ID, e featHeld) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.by == nil {
		b.by = map[snowflake.ID]map[snowflake.ID][]featHeld{}
	}
	if b.by[guild] == nil {
		b.by[guild] = map[snowflake.ID][]featHeld{}
	}
	for _, had := range b.by[guild][user] {
		if had.key == e.key {
			return
		}
	}
	b.by[guild][user] = append(b.by[guild][user], e)
}

// Feat gives user the feat key in guild, once.
func (m *Module) Feat(ctx context.Context, guild, user snowflake.ID, key string) error {
	if _, ok := featText[key]; !ok {
		return fmt.Errorf("pp: no feat %q", key)
	}
	if _, err := m.db.Exec(ctx, `insert into pp_feat (guild_id, user_id, feat) values ($1, $2, $3) on conflict do nothing`, int64(guild), int64(user), key); err != nil {
		return err
	}
	m.feats.add(guild, user, featHeld{key, m.now()})
	return nil
}

// loadFeats reads every feat held into b.
func loadFeats(ctx context.Context, db DB, b *featBook) error {
	rows, err := db.Query(ctx, `select guild_id, user_id, feat, at from pp_feat order by at`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var g, u int64
		var e featHeld
		if err := rows.Scan(&g, &u, &e.key, &e.at); err != nil {
			return err
		}
		b.add(snowflake.ID(g), snowflake.ID(u), e)
	}
	return rows.Err()
}

// crowned is whether held has a crown on the screen.
func crowned(held []featHeld) bool {
	for _, e := range held {
		if e.key == FeatMischiefKing || e.key == FeatMischiefQueen {
			return true
		}
	}
	return false
}

// featLines is held written up for the status card.
func featLines(held []featHeld) string {
	var b strings.Builder
	for _, e := range held {
		f, ok := featText[e.key]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "\n**feat of strength: %s**\n%s\n-# reward: %s. earned <t:%d:D>", f.name, f.did, f.reward, e.at.Unix())
	}
	return b.String()
}
