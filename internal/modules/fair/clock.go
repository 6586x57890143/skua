package fair

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
)

// The fair's clock: each team's card for the night goes up in its channel
// as the night opens, and when it closes the fair channel hears how every
// stall did and each team's card says its answers. Every step is claimed once, and one
// that fails is let go to be tried again at the next turn.

// resultsFor is how long after a night closes its results still go up:
// skua down a whole day posts the night she missed, not all of them.
const resultsFor = 24 * time.Hour

// clock takes s's steps that are due.
func (m *Module) clock(ctx context.Context, s server) {
	if !s.dealt || len(s.secret) == 0 {
		return
	}
	now := m.now()
	m.mischiefClock(ctx, s, now)
	for n := 1; n <= finale; n++ {
		at, long, _ := rounds(n)
		for k, after := range at {
			start := s.opensAt(n).Add(after)
			if !now.Before(start) && now.Before(start.Add(long)) {
				m.step(ctx, s.id, fmt.Sprintf("bell:%d:%d", n, k), func() error { return m.ring(ctx, s, n, k) })
			}
			if end := start.Add(long); !now.Before(end) && now.Sub(end) < resultsFor {
				m.step(ctx, s.id, fmt.Sprintf("bellend:%d:%d", n, k), func() error { return m.bellEnd(ctx, s, n, k) })
			}
		}
		if hasSmall(n) {
			m.smallClock(ctx, s, n, now)
			m.tonightClock(ctx, s, n, now)
		}
		if n == christmas {
			m.christmasClock(ctx, s, now) // first: the windows weigh in the pay
		}
		ready := (hasCase(n) || n == christmas && m.stepDone(s.id, "windowsend")) && m.smallSettled(s.id, n)
		if pay := s.paysAt(n); m.Pay != nil && ready && !now.Before(pay) && now.Sub(pay) < resultsFor {
			m.step(ctx, s.id, fmt.Sprintf("pay:%d", n), func() error { return m.payNight(ctx, s, n) })
		}
		if pay := s.paysAt(n); ready && !now.Before(pay) && now.Sub(pay) < resultsFor {
			m.step(ctx, s.id, fmt.Sprintf("prizes:%d", n), func() error { return m.nightPrizes(ctx, s, n) })
		}
		if !hasCase(n) {
			continue
		}
		open, shut := s.opensAt(n), s.closesAt(n)
		if !now.Before(open) && now.Before(shut) {
			// Drawn here, off any interaction's clock: after a restart the
			// first press would otherwise wait on it.
			for i := range Stalls {
				m.caseFor(s, n, i)
			}
			m.step(ctx, s.id, "seal", func() error { return m.seal(ctx, s) })
			if n == splitNight {
				m.joinClock(ctx, s, n)
			}
		}
		if glass := shut.Add(-time.Hour); hasPowers(n) && !now.Before(glass) && now.Before(shut) {
			m.step(ctx, s.id, fmt.Sprintf("globe:%d", n), func() error { return m.glass(ctx, s, n) })
		}
		if !now.Before(shut) && now.Sub(shut) < resultsFor {
			if hasSnow(n) {
				m.step(ctx, s.id, fmt.Sprintf("snow:%d", n), func() error { return m.snowResults(ctx, s, n) })
			}
			m.step(ctx, s.id, fmt.Sprintf("close:%d", n), func() error { return m.results(ctx, s, n) })
		}
	}
	m.clearGames(ctx, s, now)
	m.newYear(ctx, s, now)
}

// joinClock tells each team that took all of its own third of the split
// case that its partners' clues are open to it.
func (m *Module) joinClock(ctx context.Context, s server, night int) {
	for i, t := range s.teams {
		name := fmt.Sprintf("joined:%d:%d", night, i)
		if t.channel == 0 || m.stepDone(s.id, name) {
			continue
		}
		c, err := m.caseNow(ctx, s, night, i)
		if err != nil {
			m.log.Warn("fair: a split case", "guild", s.id, "err", err)
			continue
		}
		if c.joined {
			m.step(ctx, s.id, name, func() error {
				return m.send(ctx, s.id, t.channel, brand.Card(brand.ColorOK, Name, "every clue is open", "✓ your team took all of its own clues, so the other two teams' clues are open to you too. press **take a clue** on tonight's card to see them all"))
			})
		}
	}
}

// resultUp is how long a finished game's card stays in the fair channel at
// least. The latest one stays until another finishes.
const resultUp = time.Hour

// clearGames takes the trivia, pop-ups and bells that are over out of the
// fair channel, but for the last to finish, so what's on isn't lost under
// what was. Their lights are kept; only the cards go.
func (m *Module) clearGames(ctx context.Context, s server, now time.Time) {
	type game struct {
		key string
		end time.Time
	}
	var over []game
	add := func(key, settled string, end time.Time) {
		if !now.Before(end) && now.Sub(end) < 2*resultsFor && m.stepDone(s.id, settled) {
			over = append(over, game{key, end})
		}
	}
	for n := 1; n <= finale; n++ {
		at, long, _ := rounds(n)
		for k, after := range at {
			add(bellKey(n, k), fmt.Sprintf("bellend:%d:%d", n, k), s.opensAt(n).Add(after+long))
		}
		if !hasSmall(n) {
			continue
		}
		for k := range carolsANight {
			add(carolKey(n, k), fmt.Sprintf("carolend:%d:%d", n, k), s.carolAt(n, k).Add(carolLong))
		}
		for k := range popupsANight {
			add(popupKey(n, k), fmt.Sprintf("popupend:%d:%d", n, k), s.popupAt(n, k).Add(popupLong))
		}
	}
	slices.SortFunc(over, func(a, b game) int { return a.end.Compare(b.end) })
	for i, g := range over {
		if i == len(over)-1 || now.Sub(g.end) < resultUp {
			return
		}
		m.step(ctx, s.id, "clear:"+g.key, func() error {
			ch, msg, err := loadPost(ctx, m.db, s.id, g.key)
			if err != nil || msg == 0 {
				return err
			}
			return m.takeDown(ctx, s.id, ch, msg)
		})
	}
}

// newYear is the tenth stall and the end.
func (m *Module) newYear(ctx context.Context, s server, now time.Time) {
	if s.lockOpen(now) {
		m.step(ctx, s.id, "tenth", func() error {
			return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorNotice, Name, "the tenth stall",
				fmt.Sprintf("the last night is over and the locked tenth stall in the middle of the fair can be opened. it takes ten numbers, one from each night, and each team was told the ones it earned in its own channel. the first three teams to open it win %d, %d and %d lights", lockLights[0], lockLights[1], lockLights[2])))
		})
		for i, t := range s.teams {
			if t.channel == 0 {
				continue
			}
			m.step(ctx, s.id, fmt.Sprintf("lock:%d", i), func() error {
				card, pic, err := m.lockCard(ctx, s, i)
				if err != nil {
					return err
				}
				return m.sendFile(ctx, s.id, t.channel, card, pic)
			})
		}
	}
	if end := s.ends(); now.Before(end) || now.Sub(end) >= resultsFor {
		return
	}
	m.step(ctx, s.id, "morning", func() error { return m.morning(ctx, s) })
	if s = m.server(s.id); len(s.won) == 0 {
		// Another skua may have said the morning: what it saved counts.
		won, err := loadWon(ctx, m.db, s.id)
		if err != nil || len(won) == 0 {
			return // the morning isn't said yet; the rest wait for it
		}
		m.change(s.id, false, func(s *server) { s.won = won })
		s.won = won
	}
	for _, i := range s.won {
		if s.teams[i].channel != 0 {
			m.step(ctx, s.id, fmt.Sprintf("cheer:%d", i), func() error { return m.cheer(ctx, s, i) })
		}
	}
	if m.Match != nil {
		m.step(ctx, s.id, "match", func() error { return m.match(ctx, s) })
	}
	m.step(ctx, s.id, "livery", func() error { return m.livery(ctx, s) })
	m.step(ctx, s.id, "codes", func() error { return m.drawCodes(ctx, s) })
}

// stepDone is whether name is done for guild, here or by another skua.
func (m *Module) stepDone(guild snowflake.ID, name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.done[guild.String()+":"+name]
}

// step does name once for guild.
func (m *Module) step(ctx context.Context, guild snowflake.ID, name string, do func() error) {
	key := guild.String() + ":" + name
	m.mu.Lock()
	done, wait := m.done[key], m.wait[key]
	m.mu.Unlock()
	if done || m.now().Before(wait) || !m.live(guild) {
		return
	}
	mine, err := claimStep(ctx, m.db, guild, name)
	if err == nil && mine {
		if err = do(); err != nil {
			if lerr := letStep(ctx, m.db, guild, name); lerr != nil {
				m.log.Warn("fair: letting a step go", "guild", guild, "step", name, "err", lerr)
				err = nil // claimed for good: better missed than posted twice
			}
		}
	}
	if err != nil {
		m.log.Warn("fair: the clock", "guild", guild, "step", name, "err", err)
		m.mu.Lock()
		m.wait[key] = m.now().Add(retryEvery)
		m.mu.Unlock()
		return
	}
	m.mu.Lock()
	m.done[key] = true
	delete(m.wait, key)
	m.mu.Unlock()
}

// seal posts the hash of the secret every draw comes from, for anyone to
// check the cases against once it's out.
func (m *Module) seal(ctx context.Context, s server) error {
	sum := sha256.Sum256(s.secret)
	return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorNotice, Name, "the seal",
		"every mystery and every random draw at this fair comes from one secret. skua reveals it on new year's morning, and anyone can check it against this sha-256 hash:\n```\n"+hex.EncodeToString(sum[:])+"\n```"))
}

// results is the night's recap in the fair channel: who solved the
// mystery, who's ahead and what the next night brings.
func (m *Module) results(ctx context.Context, s server, night int) error {
	var solvers []string
	for i := range Stalls {
		used, solved, err := triesUsed(ctx, m.db, s.id, night, i)
		if err != nil {
			return err
		}
		if solved {
			solvers = append(solvers, fmt.Sprintf("the **%s** (%s try)", stalls[i].name, ordinal(used)))
		}
	}
	sum, err := totals(ctx, m.db, s.id)
	if err != nil {
		return err
	}
	return m.send(ctx, s.id, s.channel, brand.Card(brand.ColorNotice, Name, fmt.Sprintf("night %d is over", night), recap(s, night, solvers, sum)))
}

// recap is what a night came to.
func recap(s server, night int, solvers []string, sum [Stalls]int) string {
	body := "nobody solved the mystery"
	if len(solvers) > 0 {
		body = "**solved the mystery** " + strings.Join(solvers, ", ")
	}
	if len(solvers) == Stalls {
		body = "every team solved the mystery"
	}
	var top []string
	for _, st := range standings(sum) {
		if st.place <= 3 && st.lights > 0 {
			top = append(top, fmt.Sprintf("%s the **%s** with %d", ordinal(st.place), stalls[st.stall].name, st.lights))
		}
	}
	if len(top) > 0 {
		body += "\n**most lights so far** " + strings.Join(top, ", ")
	}
	if night < Nights {
		body += fmt.Sprintf("\n**night %d** starts <t:%d:R>. %s", night+1, s.opensAt(night+1).Unix(), nightSays[night+1])
	} else {
		body += "\n**new year's eve** is next. the tenth stall is open, and the fair ends <t:" + strconv.FormatInt(s.ends().Unix(), 10) + ":F>"
	}
	return body + "\n-# each team's answer is on its card in its own channel"
}

func claimStep(ctx context.Context, db DB, guild snowflake.ID, name string) (bool, error) {
	tag, err := db.Exec(ctx, `insert into fair_step (guild_id, step) values ($1, $2) on conflict do nothing`, int64(guild), name)
	return tag.RowsAffected() == 1, err
}

func letStep(ctx context.Context, db DB, guild snowflake.ID, name string) error {
	_, err := db.Exec(ctx, `delete from fair_step where guild_id = $1 and step = $2`, int64(guild), name)
	return err
}
