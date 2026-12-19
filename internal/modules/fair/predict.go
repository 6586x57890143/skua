package fair

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// Predictions: each night a team calls how the night goes, which team
// besides itself lights the most and how many teams solve their mystery.
// The team's call is the one most of its members make, and the middle of
// their counts. They close early in the night and are settled before it's
// paid, so the calls are made blind and checked against everyone's night.

const (
	kindPredict = "predict"
	deedPredict = "predict"
	// predictOpen is how long after a night opens its predictions close.
	predictOpen = 4 * time.Hour
	// predictSettle is how long after a night closes its predictions are
	// settled: after the mysteries, before the pay.
	predictSettle = 30 * time.Minute
	predictRight  = 5
	predictNear   = 2
	qTop          = 0
	qSolved       = 1
)

func predictKey(night, stall int) string { return fmt.Sprintf("predict:%d:%d", night, stall) }

// predictCard is a team's predictions for night: open with its menus, or
// settled with what happened.
func predictCard(s server, night, stall int, settled string) discord.ContainerComponent {
	shut := s.opensAt(night).Add(predictOpen)
	body := fmt.Sprintf("call tonight before it happens. your team's answer is the one most of you pick, so talk it over here first. each right call wins %s\n-# picks close <t:%d:R>. you can change yours until then",
		lit(boost(predictRight, night)), shut.Unix())
	if settled != "" {
		return brand.Card(brand.ColorInfo, Name, fmt.Sprintf("night %d's predictions", night), settled)
	}
	top := discord.NewStringSelectMenu(fmt.Sprintf("%s:predict:%d:%d", id, night, qTop), "which other team gets the most lights tonight?")
	for i, st := range stalls {
		if i != stall {
			top = top.AddOptions(discord.NewStringSelectMenuOption(st.name, strconv.Itoa(i)))
		}
	}
	rows := []discord.LayoutComponent{discord.NewActionRow(top)}
	if hasCase(night) {
		solved := discord.NewStringSelectMenu(fmt.Sprintf("%s:predict:%d:%d", id, night, qSolved), "how many teams solve tonight's mystery?")
		for n := 0; n <= Stalls; n++ {
			solved = solved.AddOptions(discord.NewStringSelectMenuOption(plural(n, "team", "teams"), strconv.Itoa(n)))
		}
		rows = append(rows, discord.NewActionRow(solved))
	}
	extras := make([]discord.ContainerSubComponent, 0, len(rows))
	for _, r := range rows {
		extras = append(extras, r.(discord.ContainerSubComponent))
	}
	return brand.Card(brand.ColorNotice, Name, fmt.Sprintf("night %d's predictions", night), body, extras...)
}

// predict is a member's pick from one of the menus.
func (m *Module) predict(ctx context.Context, e *events.ComponentInteractionCreate, args []string) error {
	if len(args) != 2 {
		return errOld
	}
	night, err1 := strconv.Atoi(args[0])
	q, err2 := strconv.Atoi(args[1])
	vals := e.StringSelectMenuInteractionData().Values
	if err1 != nil || err2 != nil || len(vals) != 1 || (q != qTop && q != qSolved) {
		return errOld
	}
	pick, err := strconv.Atoi(vals[0])
	if err != nil || pick < 0 || pick > Stalls {
		return errOld
	}
	guild, user := *e.GuildID(), e.User().ID
	s, tonight, at, err := m.smallNight(ctx, guild, user)
	if err != nil {
		return err
	}
	switch {
	case night != tonight || !m.now().Before(s.opensAt(night).Add(predictOpen)):
		return core.Tell("predictions for that night are closed")
	case q == qTop && (pick == at || pick >= Stalls):
		return core.Tell("pick a team other than your own")
	}
	if _, err := m.db.Exec(ctx, `insert into fair_predict (guild_id, night, q, user_id, stall, pick) values ($1, $2, $3, $4, $5, $6)
		on conflict (guild_id, night, q, user_id) do update set stall = excluded.stall, pick = excluded.pick, at = now()`,
		int64(guild), night, q, int64(user), at, pick); err != nil {
		return err
	}
	said := "✓ you think **" + stalls[min(pick, Stalls-1)].name + "** gets the most lights tonight"
	if q == qSolved {
		said = "✓ you think " + plural(pick, "team solves", "teams solve") + " tonight's mystery"
	}
	err = e.CreateMessage(discord.MessageCreate{Content: said + ". pick again to change it", Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings()})
	ctx = context.WithoutCancel(ctx)
	if derr := addDeed(ctx, m.db, guild, night, at, user, deedPredict, q); derr != nil {
		m.log.Warn("fair: a prediction's deed", "guild", guild, "err", derr)
	} else {
		m.hand(ctx, guild, night, at, user)
	}
	return err
}

// calls is each team's call on each question: the top pick of its members
// for the top team, the middle of their counts for the mysteries, -1 for
// none or a tie.
func calls(picks map[int]map[int][]int) (out [Stalls][2]int) {
	for i := range out {
		out[i] = [2]int{-1, -1}
		if ps := picks[i][qTop]; len(ps) > 0 {
			votes := map[int]int{}
			best, level := -1, false
			for _, p := range ps {
				votes[p]++
			}
			for p, n := range votes {
				switch {
				case best < 0 || n > votes[best]:
					best, level = p, false
				case n == votes[best]:
					level = true
				}
			}
			if !level {
				out[i][qTop] = best
			}
		}
		if ps := picks[i][qSolved]; len(ps) > 0 {
			out[i][qSolved] = middle(ps)
		}
	}
	return out
}

// predictWorth is what a team's calls win against what happened: tops are
// the teams level at the most, solved how many teams solved.
func predictWorth(call [2]int, tops []int, solved int, hasMystery bool) (n int, top, near bool) {
	for _, t := range tops {
		if call[qTop] == t {
			n, top = predictRight, true
		}
	}
	if hasMystery && call[qSolved] >= 0 {
		switch call[qSolved] - solved {
		case 0:
			n += predictRight
		case 1, -1:
			n, near = n+predictNear, true
		}
	}
	return n, top, near
}

// settlePredictions checks night's calls, pays them and puts the outcome on
// every team's card.
func (m *Module) settlePredictions(ctx context.Context, s server, night int) error {
	// The snow counts in who tops the night, and settling it is once
	// however many times it's asked.
	if _, err := m.settleSnow(ctx, s, night); err != nil {
		return err
	}
	picks := map[int]map[int][]int{}
	rows, err := m.db.Query(ctx, `select stall, q, pick from fair_predict where guild_id = $1 and night = $2`, int64(s.id), night)
	if err != nil {
		return err
	}
	for rows.Next() {
		var st, q, p int
		if err := rows.Scan(&st, &q, &p); err != nil {
			rows.Close()
			return err
		}
		if picks[st] == nil {
			picks[st] = map[int][]int{}
		}
		picks[st][q] = append(picks[st][q], p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var lights [Stalls]int
	var solved int
	rows, err = m.db.Query(ctx, `select stall, coalesce(sum(lights), 0), bool_or(kind = $3 and lights > 0) from fair_light
		where guild_id = $1 and night = $2 and kind <> $4 group by stall`, int64(s.id), night, kindCase, kindPredict)
	if err != nil {
		return err
	}
	for rows.Next() {
		var st, n int
		var won bool
		if err := rows.Scan(&st, &n, &won); err != nil {
			rows.Close()
			return err
		}
		if st >= 0 && st < Stalls {
			lights[st] = n
			if won {
				solved++
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	most := 0
	for _, n := range lights {
		most = max(most, n)
	}
	var names []string
	var topIDs []int
	for i, n := range lights {
		if n == most {
			topIDs, names = append(topIDs, i), append(names, stalls[i].name)
		}
	}
	happened := fmt.Sprintf("**most lights** %s, with %d", strings.Join(names, " and "), most)
	if hasCase(night) {
		happened += fmt.Sprintf("\n**mysteries solved** %d", solved)
	}
	team := calls(picks)
	for i, t := range s.teams {
		n, top, near := predictWorth(team[i], topIDs, solved, hasCase(night))
		if n > 0 {
			m.awards.Lock()
			_, err := award(ctx, m.db, s.id, light{night: night, stall: i, kind: kindPredict, lights: boost(n, night), note: "predictions", key: predictKey(night, i)}, boost(2*predictRight, night))
			m.awards.Unlock()
			if err != nil {
				return err
			}
		}
		if t.channel == 0 {
			continue
		}
		body := happened + "\n\n" + callLine(team[i], hasCase(night))
		if n == 0 {
			body += "\nnone of your calls came in this time"
		} else {
			body += fmt.Sprintf("\n✓ %s", lit(boost(n, night)))
			if top {
				body += " for calling the top team"
			}
			if near {
				body += ", and close on the mysteries"
			}
		}
		ch, msg, err := loadPost(ctx, m.db, s.id, predictKey(night, i))
		if err != nil {
			continue
		}
		if err := m.editMessage(ctx, s.id, ch, msg, predictCard(s, night, i, body)); err != nil {
			m.log.Warn("fair: settling a prediction card", "guild", s.id, "err", err)
		}
	}
	m.redraw(s.id)
	return nil
}

// callLine is what a team called.
func callLine(call [2]int, hasMystery bool) string {
	top := "no call, or a tie"
	if call[qTop] >= 0 && call[qTop] < Stalls {
		top = stalls[call[qTop]].name
	}
	out := "**your team called** " + top
	if hasMystery {
		solved := "no call"
		if call[qSolved] >= 0 {
			solved = strconv.Itoa(call[qSolved])
		}
		out += ", and " + solved + " solved"
	}
	return out
}

// postPredict puts a team's prediction card up.
func (m *Module) postPredict(ctx context.Context, s server, night, stall int) error {
	ch := s.teams[stall].channel
	msg, err := m.sendID(ctx, s.id, ch, predictCard(s, night, stall, ""))
	if err != nil {
		return err
	}
	return savePost(ctx, m.db, s.id, predictKey(night, stall), ch, msg)
}
