package fair

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"

	"github.com/6586x57890143/skua/internal/brand"
)

// The nightly prizes: codes an admin loaded for a night are drawn when it's
// paid, among the members of its top team who took part. Each code someone
// already won makes them far less likely to win another, so winning twice
// takes real luck.

// prizeOdds is how many tickets someone holds who has won before: nine for
// nobody yet, then one in nine as many after each win.
func prizeOdds(won int) int {
	n := 9
	for range won {
		n /= 9
	}
	return max(n, 0)
}

// pickWinners draws n of who by their tickets, each at most once. who comes
// sorted, so the same secret draws the same winners.
func pickWinners(r *rand.Rand, who []snowflake.ID, won map[snowflake.ID]int, n int) []snowflake.ID {
	type ticket struct {
		user snowflake.ID
		n    int
	}
	var pool []ticket
	for _, u := range who {
		// One past nine wins is a ticket in eighty-one: kept above zero so
		// someone can still be drawn when everyone has won.
		pool = append(pool, ticket{u, max(prizeOdds(won[u])*9, 1)})
	}
	var out []snowflake.ID
	for len(out) < n && len(pool) > 0 {
		sum := 0
		for _, t := range pool {
			sum += t.n
		}
		at := r.IntN(sum)
		for i, t := range pool {
			if at < t.n {
				out = append(out, t.user)
				pool = slices.Delete(pool, i, i+1)
				break
			}
			at -= t.n
		}
	}
	return out
}

// nightPrizes draws night's codes among its top team, and says so even on
// a try after one that drew them and failed to.
func (m *Module) nightPrizes(ctx context.Context, s server, night int) error {
	free, err := nightCodes(ctx, m.db, s.id, night)
	if err != nil {
		return err
	}
	given, err := nightGiven(ctx, m.db, s.id, night)
	if err != nil || len(free)+given == 0 {
		return err
	}
	// The snow weighs in who tops the night, and settling it is once
	// however many times it's asked.
	if _, err := m.settleSnow(ctx, s, night); err != nil {
		return err
	}
	lights, err := nightLights(ctx, m.db, s.id, night)
	if err != nil {
		return err
	}
	most := slices.Max(lights[:])
	if most <= 0 {
		return nil
	}
	var tops []int
	for i, n := range lights {
		if n == most {
			tops = append(tops, i)
		}
	}
	played, err := tookPartAll(ctx, m.db, s.id, night)
	if err != nil {
		return err
	}
	top, err := m.admins(ctx, s.id)
	if err != nil {
		return err
	}
	won, err := codeWins(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	placed, err := loadPlaced(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	// Nobody wins two in a night, a try after one that failed included.
	tonight, err := codeHolders(ctx, m.db, s.id, night)
	if err != nil {
		return err
	}
	var who []snowflake.ID
	for _, p := range played {
		is, ok := placed[p.user]
		if ok && !is.out && !is.gone && !tonight[p.user] && slices.Contains(tops, p.stall) && !top[p.user] && !slices.Contains(who, p.user) {
			who = append(who, p.user)
		}
	}
	slices.Sort(who)
	winners := pickWinners(draw(s.secret, "codes", night, 0), who, won, len(free))
	for i, u := range winners {
		if err := giveCode(ctx, m.db, free[i], u, night); err != nil {
			return err
		}
	}
	if given += len(winners); given == 0 || s.channel == 0 {
		return nil
	}
	row := discord.NewActionRow(withEmoji(discord.NewPrimaryButton("is one mine?", id+":prize"), "pp_key"))
	return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorOK, Name, fmt.Sprintf("night %d's prizes", night),
		fmt.Sprintf("%s drawn among %s who played on night %d, the team with the most lights. anyone who already won one is much less likely to win again. press the button to see if it's you. only you will see the answer",
			plural(given, "prize code was", "prize codes were"), stallNames(tops), night), row))
}

// nightCodes is night's codes not yet drawn, in the order they were loaded.
func nightCodes(ctx context.Context, db DB, guild snowflake.ID, night int) ([]int64, error) {
	rows, err := db.Query(ctx, `select id from fair_code where guild_id = $1 and night = $2 and user_id = 0 order by id`, int64(guild), night)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// nightGiven is how many of night's codes have been drawn.
func nightGiven(ctx context.Context, db DB, guild snowflake.ID, night int) (int, error) {
	var n int
	err := db.QueryRow(ctx, `select count(*) from fair_code where guild_id = $1 and night = $2 and user_id <> 0`, int64(guild), night).Scan(&n)
	return n, err
}

// codeWins is how many codes each winner has.
func codeWins(ctx context.Context, db DB, guild snowflake.ID) (map[snowflake.ID]int, error) {
	rows, err := db.Query(ctx, `select user_id, count(*) from fair_code where guild_id = $1 and user_id <> 0 group by user_id`, int64(guild))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[snowflake.ID]int{}
	for rows.Next() {
		var u int64
		var n int
		if err := rows.Scan(&u, &n); err != nil {
			return nil, err
		}
		out[snowflake.ID(u)] = n
	}
	return out, rows.Err()
}
