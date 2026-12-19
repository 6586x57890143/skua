package fair

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// The frosted word: every night each team has a five-letter word of its
// own to find, in six guesses the whole team shares and two a member at
// most, so it takes three of them. Each guess says which letters are in
// the right place, which are in the word elsewhere and which aren't in it.

const (
	kindWord    = "word"
	deedWord    = "word"
	wordLen     = 5
	wordGuesses = 6
	wordEach    = 2
)

// wordLights is a word found on each guess.
var wordLights = [wordGuesses]int{10, 10, 8, 6, 4, 2}

// wordBank is the words, each used once at most all fair long: nine teams
// over ten nights take ninety.
var wordBank = []string{
	"angel", "bells", "berry", "birch", "bough", "candy", "carol", "cedar", "chill", "cider",
	"cocoa", "comet", "crisp", "crumb", "dance", "eaves", "elves", "ember", "feast", "flake",
	"flame", "frost", "fudge", "gifts", "glaze", "gleam", "globe", "glove", "grace", "gravy",
	"happy", "hazel", "holly", "honey", "icing", "igloo", "ivory", "jolly", "knits", "lamps",
	"light", "lodge", "maple", "merry", "mince", "mirth", "mitts", "moose", "myrrh", "night",
	"noels", "north", "nutty", "party", "peace", "pears", "pines", "plums", "polar", "punch",
	"quilt", "robin", "roast", "scarf", "shine", "skate", "skier", "sleds", "sleet", "slope",
	"snowy", "socks", "spice", "stars", "steam", "stove", "sugar", "sweet", "swirl", "toast",
	"torch", "treat", "twine", "waltz", "white", "wings", "wraps", "chime", "cheer", "carve",
	"games", "hymns", "kings", "story", "visit", "drift", "flute", "harps", "piano", "cloak",
}

// wordOf is a team's word on night.
func (s server) wordOf(night, stall int) string {
	order := draw(s.secret, "words", 0, 0).Perm(len(wordBank))
	return wordBank[order[((night-1)*Stalls+stall)%len(order)]]
}

// Marks on a guessed letter.
const (
	markOut = iota
	markNear
	markHit
)

// marks is how guess reads against word: a letter in place is a hit, and
// one in the word elsewhere is near only as often as the word still has it.
func marks(guess, word string) [wordLen]int {
	var out [wordLen]int
	left := map[byte]int{}
	for i := range wordLen {
		if guess[i] == word[i] {
			out[i] = markHit
		} else {
			left[word[i]]++
		}
	}
	for i := range wordLen {
		if out[i] != markHit && left[guess[i]] > 0 {
			out[i] = markNear
			left[guess[i]]--
		}
	}
	return out
}

// guess is one of a team's guesses at its word.
type guess struct {
	user snowflake.ID
	word string
}

func wordKey(night, stall int) string { return fmt.Sprintf("word:%d:%d", night, stall) }

// wordCard is a team's word as it stands after guesses.
func wordCard(night int, word string, gs []guess) discord.ContainerComponent {
	squares := [3]string{"⬛", "🟨", "🟩"}
	var b strings.Builder
	b.WriteString("a five-letter word is frosted onto your stall's window. your team gets six guesses between you, two each at most, so it takes three of you\n-# 🟩 right letter in the right spot, 🟨 in the word but somewhere else, ⬛ not in the word\n")
	out := map[byte]bool{}
	solved := false
	for _, g := range gs {
		m := marks(g.word, word)
		fmt.Fprintf(&b, "\n`%s` ", strings.ToUpper(strings.Join(strings.Split(g.word, ""), " ")))
		for i, k := range m {
			b.WriteString(squares[k])
			if k == markOut && !strings.Contains(word, g.word[i:i+1]) {
				out[g.word[i]] = true
			}
		}
		fmt.Fprintf(&b, " <@%s>", g.user)
		solved = g.word == word
	}
	if len(out) > 0 {
		var letters []string
		for c := range out {
			letters = append(letters, string(c))
		}
		slices.Sort(letters)
		b.WriteString("\n**not in it** " + strings.Join(letters, " "))
	}
	done := solved || len(gs) >= wordGuesses
	switch {
	case solved:
		fmt.Fprintf(&b, "\n✓ found in %s for **%s**", plural(len(gs), "guess", "guesses"), lit(boost(wordLights[len(gs)-1], night)))
	case done:
		fmt.Fprintf(&b, "\nout of guesses. it was **%s**", word)
	default:
		fmt.Fprintf(&b, "\n-# %s left", plural(wordGuesses-len(gs), "guess", "guesses"))
	}
	button := withEmoji(discord.NewPrimaryButton("guess the word", id+":word"), "fair_window").WithDisabled(done)
	return brand.Card(brand.ColorNotice, Name, fmt.Sprintf("night %d's frosted word", night), b.String(), discord.NewActionRow(button))
}

// openWord is the guess the word button: the box to type a guess in.
func (m *Module) openWord(ctx context.Context, e *events.ComponentInteractionCreate) error {
	if _, _, _, err := m.smallNight(ctx, *e.GuildID(), e.User().ID); err != nil {
		return err
	}
	return e.Modal(discord.ModalCreate{
		CustomID: id + ":word",
		Title:    "the frosted word",
		Components: []discord.LayoutComponent{discord.NewLabel("your team's guess", discord.TextInputComponent{
			CustomID: "word", Style: discord.TextInputStyleShort, Required: true, MinLength: new(wordLen), MaxLength: wordLen, Placeholder: "five letters",
		})},
	})
}

// guessWord takes a guess from the box: one at a time, so a team never
// gets a seventh or a member a third.
func (m *Module) guessWord(ctx context.Context, e *events.ModalSubmitInteractionCreate) error {
	text := strings.ToLower(strings.TrimSpace(e.Data.Text("word")))
	if len(text) != wordLen || strings.Trim(text, "abcdefghijklmnopqrstuvwxyz") != "" {
		return core.Tell("a guess is five letters, a to z")
	}
	guild, user := *e.GuildID(), e.User().ID
	s, night, at, err := m.smallNight(ctx, guild, user)
	if err != nil {
		return err
	}
	word := s.wordOf(night, at)
	m.signing.Lock()
	gs, err := loadGuesses(ctx, m.db, guild, night, at)
	if err == nil {
		err = wordOpen(gs, word, user)
		// Found, but its lights may not have been written: they're written
		// once, so ask again.
		if i := slices.IndexFunc(gs, func(g guess) bool { return g.word == word }); i >= 0 {
			if aerr := m.payWord(ctx, guild, night, at, gs[i].user, i+1); aerr != nil {
				err = aerr
			}
		}
	}
	if err == nil {
		_, err = m.db.Exec(ctx, `insert into fair_word (guild_id, night, stall, n, user_id, guess) values ($1, $2, $3, $4, $5, $6)`,
			int64(guild), night, at, len(gs)+1, int64(user), text)
		gs = append(gs, guess{user, text})
	}
	if err == nil && text == word {
		err = m.payWord(ctx, guild, night, at, user, len(gs))
	}
	m.signing.Unlock()
	if err != nil {
		return err
	}
	card := wordCard(night, word, gs)
	err = e.CreateMessage(private(card))
	ctx = context.WithoutCancel(ctx)
	if derr := addDeed(ctx, m.db, guild, night, at, user, deedWord, len(gs)); derr != nil {
		m.log.Warn("fair: a guess's deed", "guild", guild, "err", derr)
	} else {
		m.hand(ctx, guild, night, at, user)
	}
	if ch, msg, perr := loadPost(ctx, m.db, guild, wordKey(night, at)); perr != nil {
		m.log.Warn("fair: finding a word's card", "guild", guild, "err", perr)
	} else if perr := m.editMessage(ctx, guild, ch, msg, card); perr != nil {
		m.log.Warn("fair: a word's card", "guild", guild, "err", perr)
	}
	return err
}

// payWord writes a team's lights for finding its word on guess n.
func (m *Module) payWord(ctx context.Context, guild snowflake.ID, night, at int, user snowflake.ID, n int) error {
	m.awards.Lock()
	lights := boost(wordLights[n-1], night)
	given, err := award(ctx, m.db, guild, light{night: night, stall: at, user: user, kind: kindWord, lights: lights, note: "the frosted word", key: wordKey(night, at)}, boost(wordLights[0], night))
	m.awards.Unlock()
	if given {
		m.redraw(guild)
	}
	return err
}

// wordOpen is why user can't guess now, or nil.
func wordOpen(gs []guess, word string, user snowflake.ID) error {
	mine := 0
	for _, g := range gs {
		if g.word == word {
			return core.Tell("your team already found tonight's word")
		}
		if g.user == user {
			mine++
		}
	}
	switch {
	case len(gs) >= wordGuesses:
		return core.Tell("your team has used all six guesses tonight")
	case mine >= wordEach:
		return core.Tell("you've made your two guesses tonight. a teammate takes the next one")
	}
	return nil
}

// postWord puts a team's word card up in its channel at the night's open.
func (m *Module) postWord(ctx context.Context, s server, night, stall int) error {
	ch := s.teams[stall].channel
	gs, err := loadGuesses(ctx, m.db, s.id, night, stall)
	if err != nil {
		return err
	}
	msg, err := m.sendID(ctx, s.id, ch, wordCard(night, s.wordOf(night, stall), gs))
	if err != nil {
		return err
	}
	return savePost(ctx, m.db, s.id, wordKey(night, stall), ch, msg)
}

func loadGuesses(ctx context.Context, db DB, guild snowflake.ID, night, stall int) ([]guess, error) {
	rows, err := db.Query(ctx, `select user_id, guess from fair_word where guild_id = $1 and night = $2 and stall = $3 order by n`, int64(guild), night, stall)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []guess
	for rows.Next() {
		var u int64
		var g guess
		if err := rows.Scan(&u, &g.word); err != nil {
			return nil, err
		}
		g.user = snowflake.ID(u)
		out = append(out, g)
	}
	return out, rows.Err()
}
