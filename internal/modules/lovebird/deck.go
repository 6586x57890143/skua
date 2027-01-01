package lovebird

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/guard"
)

// perDay is how many people a deck holds: few enough to read each one, and
// few enough that nobody can leaf through a whole server in an evening.
const perDay = 8

// table is what dealing to one member needs: everyone who suits them, what
// they've already been dealt, and how many more today could hold.
type table struct {
	pool  []*profile
	cards map[string]*card
	left  int
}

func (m *Module) table(ctx context.Context, p *profile) (table, error) {
	now, t := m.now(), table{left: perDay}
	var err error
	if t.cards, err = m.book.cards(ctx, p); err != nil {
		return t, err
	}
	if t.pool, err = m.book.pool(ctx, p.guild, now); err != nil {
		return t, err
	}
	blocks, err := m.book.blocks(ctx, p.guild)
	if err != nil {
		return t, err
	}
	for _, c := range t.cards {
		if c.on.Equal(day(now)) {
			t.left--
		}
	}
	t.left = max(t.left, 0)
	t.pool = slices.DeleteFunc(t.pool, func(o *profile) bool {
		return !suits(&p.body, &o.body) || m.book.blocked(blocks, p.guild, p.User, o.User)
	})
	return t, nil
}

// next is the card on top of p's deck: one dealt and not yet judged, or a
// new one while today's has room. A nil profile means the deck is dry.
func (m *Module) next(ctx context.Context, p *profile) (*profile, *card, int, error) {
	t, err := m.table(ctx, p)
	if err != nil {
		return nil, nil, 0, err
	}
	var fresh []*profile
	for _, o := range t.pool {
		if c := t.cards[string(o.id)]; c == nil {
			fresh = append(fresh, o)
		} else if c.Verdict == dealt {
			return o, c, t.left, nil
		}
	}
	if t.left == 0 || len(fresh) == 0 {
		return nil, nil, t.left, nil
	}
	o := fresh[m.pick(len(fresh))]
	if err := m.book.deal(ctx, p, o.id, m.now()); err != nil {
		return nil, nil, 0, err
	}
	c, err := m.book.card(ctx, p, o.id)
	return o, c, t.left - 1, err
}

// gone is o's card on its way out, judged verdict by c's owner, or nil when
// it can't be shown, which costs only the animation. It's drawn from the
// pixel art, so a photo is never opened just to be thrown away.
func (m *Module) gone(ctx context.Context, o *profile, c *card, verdict string) *leaving {
	photos, err := m.book.photos(ctx, o, false)
	if err != nil {
		return nil
	}
	s, err := sit(o, c, photos)
	if err != nil {
		return nil
	}
	return &leaving{s, verdict}
}

// deck shows whoever is next, after out has gone.
func (m *Module) deck(ctx context.Context, v visitor, p *profile, lead string, out *leaving) error {
	if p.state != open {
		return m.home(ctx, v, p) // you see people only while they can see you
	}
	o, c, left, err := m.next(ctx, p)
	if err != nil {
		return err
	}
	if o != nil {
		return m.showCard(ctx, v, p, o, c, left, lead, out, fromDeck)
	}
	text := "## that's everyone for today\nthe deck fills again at <t:" + strconv.FormatInt(day(m.now()).AddDate(0, 0, 1).Unix(), 10) + ":t>, if there's anyone you haven't met"
	if lead != "" {
		text = lead + "\n" + text
	}
	s := page("the deck", text)
	s.scene(asleep, p)
	if out != nil {
		s.pic.key, s.pic.draw = "", out.dusted
	}
	row := []discord.ActionRowSubComponent{back("back", "home")}
	if !p.Stolen.Equal(day(m.now())) {
		s.text("-# skuas steal for a living. once a day she can bring back someone you passed on")
		row = append(row, icon(discord.NewPrimaryButton("steal one back", custom("steal")), "steal"))
	}
	s.add(discord.NewActionRow(row...))
	return v.show(s)
}

// showCard is somebody in the deck, their photos clear only once earned.
// how is what brought them there.
func (m *Module) showCard(ctx context.Context, v visitor, p, o *profile, c *card, left int, lead string, out *leaving, how int) error {
	pixels, err := m.book.photos(ctx, o, false)
	if err != nil {
		return err
	}
	var clear [][]byte
	if c.Right {
		if clear, err = m.book.photos(ctx, o, true); err != nil {
			return err
		}
	}
	s := cardScreen(o, c, len(pixels), clear, left, lead)
	s.pic = &picture{alt: "their card", still: p.Still, draw: func(still bool) (drawing, error) {
		them, err := sit(o, c, pixels)
		if err != nil {
			return drawing{}, err
		}
		if c.Right {
			return reveal(them, clear, left, still || how != fromGuess)
		}
		return deal(them, out, how, left, still)
	}}
	if len(pixels) > 0 && !c.Right {
		s.pic.alt = "their card, with the photos hidden as pixel art"
	}
	return v.show(s)
}

func cardScreen(o *profile, c *card, photos int, clear [][]byte, left int, lead string) screen {
	what := "the last one today"
	if left > 0 {
		what = fmt.Sprintf("the deck, up to %d more today", left)
	}
	s := page(what, lead)
	s.gallery(clear, false)
	s.who(o)
	them := o.id.String()
	switch {
	case c.Guess < 0:
		hint := "-# one of these is a cuckoo's. you get one guess"
		if photos > 0 {
			hint += ", and a right one clears up the photos"
		}
		s.text(hint)
		for i, e := range o.Eggs {
			s.add(discord.NewSection(discord.NewTextDisplay(plain(e))).WithAccessory(icon(discord.NewSecondaryButton("cuckoo?", custom("guess", them, fmt.Sprintf("%d.%d", o.Clutch, i))), "egg")))
		}
	case c.Clutch != o.Clutch: // first: a right guess at the old ones says nothing of these
		t := "-# they've laid new eggs since your guess, and one is a cuckoo's; you'll find out if you match"
		for _, e := range o.Eggs {
			t += "\n▸ " + plain(e)
		}
		s.text(t)
	case c.Right:
		s.told(o)
	default:
		t := "-# one of the others is the cuckoo's; you'll find out if you match"
		for i, e := range o.Eggs {
			mark := "\n▸ "
			if i == c.Guess {
				mark = "\n✓ true after all: "
			}
			t += mark + plain(e)
		}
		s.text(t)
	}
	s.add(discord.NewSmallSeparator(), discord.NewActionRow(
		icon(discord.NewSecondaryButton("pass", custom("pass", them)), "pass"),
		icon(discord.NewPrimaryButton("like", custom("like", them)), "like"),
		discord.NewSecondaryButton("block or report", custom("safety", them)),
	))
	return s
}

func (m *Module) guess(ctx context.Context, v visitor, p, o *profile, c *card, arg string) error {
	clutch, egg, _ := strings.Cut(arg, ".")
	n, err := strconv.Atoi(egg)
	if err != nil || n < 0 || n >= eggs {
		return errOld
	}
	// A card from before either closed up, or changed who they'd meet, is
	// no way to a clear photo.
	if c.Verdict != dealt || p.state != open || o.state != open || !suits(&p.body, &o.body) {
		return errGone
	}
	lead, how := "", fromHere
	if c.Guess < 0 && clutch != strconv.Itoa(o.Clutch) {
		lead = "they laid new eggs while you were looking, so that guess didn't count. have another look"
	} else if c.Guess < 0 {
		c.Guess, c.Right, c.Clutch = n, n == o.Cuckoo, o.Clutch
		if err := m.book.judge(ctx, p, c, m.now()); err != nil {
			return err
		}
		if how = fromShake; c.Right {
			how = fromGuess
		}
		all, waiting, err := m.book.photoCount(ctx, o.id)
		if err != nil {
			return err
		}
		switch photos := all - waiting; {
		case c.Right && photos > 0:
			lead = "✓ that's the cuckoo's. here they are properly"
		case c.Right:
			lead = "✓ that's the cuckoo's"
		case photos > 0:
			lead = "that one's true, so the photos stay as they are for now"
		default:
			lead = "that one's true"
		}
	}
	t, err := m.table(ctx, p)
	if err != nil {
		return err
	}
	return m.showCard(ctx, v, p, o, c, t.left, lead, nil, how)
}

func (m *Module) pass(ctx context.Context, v visitor, p, o *profile, c *card) error {
	var out *leaving
	if c.Verdict == dealt {
		out = m.gone(ctx, o, c, passed)
		c.Verdict = passed
		if err := m.book.judge(ctx, p, c, m.now()); err != nil {
			return err
		}
	}
	return m.deck(ctx, v, p, "", out)
}

// parts are what a like can be for.
func parts(o *profile) []choice {
	var out []choice
	for i, a := range o.Answers {
		if a.Text != "" {
			out = append(out, choice{"answer" + strconv.Itoa(i), label(asks, a.Prompt)})
		}
	}
	return append(out, choice{"eggs", "the eggs"}, choice{"all", "all of it, honestly"})
}

func likeForm(o *profile) discord.ModalCreate {
	return modal("what got you?", "like:"+o.id.String(),
		labelled("the thing you liked", "they see this only if they like you back", radios("part", parts(o), "", true)),
		labelled("say something about it", "this too", input("note", "", "", maxNote, discord.TextInputStyleParagraph, false)),
	)
}

func (m *Module) like(ctx context.Context, e *events.ModalSubmitInteractionCreate, v visitor, p, o *profile, c *card) error {
	if c.Verdict != dealt {
		return m.deck(ctx, v, p, "", nil)
	}
	// Either may have closed up, been held or changed who they'd like to
	// meet since the card was dealt.
	if p.state != open || o.state != open || !suits(&p.body, &o.body) {
		return errGone
	}
	part := label(parts(o), chosen(e.Data, "part", parts(o)))
	if part == "" {
		return core.Tell("pick the thing you liked")
	}
	if strings.TrimSpace(e.Data.Text("note")) != "" {
		note, err := tidy(m.filter, "your note", e.Data.Text("note"), maxNote, true)
		if err != nil {
			return err
		}
		c.Note = note
	}
	c.Verdict, c.Part = liked, part
	if err := m.book.judge(ctx, p, c, m.now()); err != nil {
		return err
	}
	// Both write before either reads, so of two likes at once at least one
	// sees the other.
	_, theirs, err := m.mutual(ctx, p, c)
	if err != nil {
		return err
	}
	if theirs == nil {
		return m.deck(ctx, v, p, "✓ she'll keep that to herself unless they like you too", m.gone(ctx, o, c, liked))
	}
	if o.Nudge && !theirs.Seen {
		ctx, r := context.WithoutCancel(ctx), e.Client().Rest
		m.work.Go(func() { m.nudge(ctx, r, o.guild, o.User) })
	}
	return m.showMatch(ctx, v, p, o, c)
}

// nudge is the dm a member asked for. It names nobody and nothing, since a
// phone shows it on a locked screen.
func (m *Module) nudge(ctx context.Context, r rest.Rest, guild, user snowflake.ID) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if m.guard.Allow(guild, guard.MessageSend) != nil {
		return // it's on their home screen either way
	}
	dm, err := r.CreateDMChannel(user, rest.WithCtx(ctx))
	if err == nil {
		_, err = r.CreateMessage(dm.ID(), discord.MessageCreate{Content: "something hatched. have a look when you've got a minute to yourself", AllowedMentions: core.NoPings()}, rest.WithCtx(ctx))
	}
	m.guard.Done(guild, err)
}

func (m *Module) steal(ctx context.Context, v visitor, p *profile) error {
	today := day(m.now())
	if p.state != open || p.Stolen.Equal(today) {
		return m.deck(ctx, v, p, "", nil)
	}
	t, err := m.table(ctx, p)
	if err != nil {
		return err
	}
	lost := slices.DeleteFunc(t.pool, func(o *profile) bool {
		c := t.cards[string(o.id)]
		return c == nil || c.Verdict != passed
	})
	if len(lost) == 0 {
		return core.Tell("there's nobody to steal back: you haven't passed on anyone who's still here")
	}
	p.Stolen = today
	if err := m.book.save(ctx, p); err != nil {
		return err
	}
	o := lost[m.pick(len(lost))]
	c := t.cards[string(o.id)]
	if !c.on.Equal(today) {
		t.left = max(t.left-1, 0) // it takes one of today's places
	}
	if err := m.book.redeal(ctx, p, c, m.now()); err != nil {
		return err
	}
	return m.showCard(ctx, v, p, o, c, t.left, "she dropped this one back in your lap. look again", nil, fromBeak)
}

// pairing is a match from one side.
type pairing struct {
	other *profile
	card  *card // the viewer's
}

// found is everyone p is matched with, new ones first, then by name.
func (m *Module) found(ctx context.Context, p *profile) ([]pairing, error) {
	mine, err := m.book.cards(ctx, p)
	if err != nil {
		return nil, err
	}
	blocks, err := m.book.blocks(ctx, p.guild)
	if err != nil {
		return nil, err
	}
	var out []pairing
	// ponytail: two reads a like, at most 480 likes in 60 days; one join if
	// home ever shows slow on /perf.
	for _, c := range mine {
		o, theirs, err := m.mutual(ctx, p, c)
		if err != nil {
			return nil, err
		}
		if theirs != nil && !m.book.blocked(blocks, p.guild, p.User, o.User) {
			out = append(out, pairing{o, c})
		}
	}
	slices.SortFunc(out, func(a, b pairing) int {
		if a.card.Seen != b.card.Seen {
			if b.card.Seen {
				return -1
			}
			return 1
		}
		return strings.Compare(a.other.Name+a.other.id.String(), b.other.Name+b.other.id.String())
	})
	return out, nil
}

// mutual is who c is of and their card of p, or nil when it isn't a match:
// both like, and neither profile is held or waiting on consent.
func (m *Module) mutual(ctx context.Context, p *profile, c *card) (*profile, *card, error) {
	if c.Verdict != liked || p.state == held {
		return nil, nil, nil
	}
	o, err := m.book.byID(ctx, p.guild, c.subject)
	if errors.Is(err, errNone) || err == nil && (o.state == held || o.Agreed != noticeVersion()) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	theirs, err := m.book.card(ctx, o, p.id)
	if errors.Is(err, errNone) || err == nil && theirs.Verdict != liked {
		return nil, nil, nil
	}
	return o, theirs, err
}

func (m *Module) matches(ctx context.Context, v visitor, p *profile, lead, at string) error {
	found, err := m.found(ctx, p)
	if err != nil {
		return err
	}
	// Always there and naming nobody, so it can't tell anyone they were
	// blocked or by whom.
	row := []discord.ActionRowSubComponent{back("back", "home"), discord.NewSecondaryButton("report someone", custom("safety", someone))}
	if lead != "" {
		lead += "\n"
	}
	if len(found) == 0 {
		s := page("matches", lead+"## nobody yet\na match turns up here when someone you liked likes you too", discord.NewActionRow(row...))
		s.scene(alone, p)
		return v.show(s)
	}
	const most = 25 // options in a select
	n, _ := strconv.Atoi(at)
	n = min(max(n, 0), (len(found)-1)/most)
	if n > 0 {
		row = append(row, discord.NewSecondaryButton("◂ earlier ones", custom("matches", strconv.Itoa(n-1))))
	}
	if (n+1)*most < len(found) {
		row = append(row, discord.NewSecondaryButton("more ▸", custom("matches", strconv.Itoa(n+1))))
	}
	found = found[n*most : min(len(found), (n+1)*most)]
	menu := discord.NewStringSelectMenu(custom("match"), "open one")
	for _, f := range found {
		lead += "**" + plain(f.other.Name) + "**, " + strconv.Itoa(f.other.Age)
		if !f.card.Seen {
			lead += " · new"
		}
		lead += "\n"
		menu.Options = append(menu.Options, discord.NewStringSelectMenuOption(f.other.Name+", "+strconv.Itoa(f.other.Age), f.other.id.String()))
	}
	s := page("matches", strings.TrimSuffix(lead, "\n"), discord.NewActionRow(menu))
	s.add(discord.NewActionRow(row...))
	s.text(fmt.Sprintf("-# a match is kept %d days, so say hello before then", cardLife))
	return v.show(s)
}

func (m *Module) showMatch(ctx context.Context, v visitor, p, o *profile, c *card) error {
	_, theirs, err := m.mutual(ctx, p, c)
	if err != nil {
		return err
	}
	if theirs == nil {
		return errGone
	}
	first := !c.Seen
	if first {
		c.Seen = true
		if err := m.book.judge(ctx, p, c, c.kept); err != nil { // looking isn't doing
			return err
		}
	}
	photos, err := m.book.photos(ctx, o, true)
	if err != nil {
		return err
	}
	mine, err := m.book.photos(ctx, p, true)
	if err != nil {
		return err
	}
	s := matchScreen(o, c, theirs, photos, first)
	s.pic = &picture{alt: "the two of you, side by side with a heart between", still: p.Still || !first, draw: func(still bool) (drawing, error) {
		me, err := snapshot(p, mine)
		if err != nil {
			return drawing{}, err
		}
		them, err := snapshot(o, photos)
		if err != nil {
			return drawing{}, err
		}
		return match(me, them, still)
	}}
	return v.show(s)
}

func matchScreen(o *profile, mine, theirs *card, photos [][]byte, first bool) screen {
	s := page("a match", "they're <@"+o.User.String()+">")
	if first {
		s = page("a match", "# it's a match\nyou liked each other. they're <@"+o.User.String()+">, and one of you has to say hello first")
	}
	s.gallery(photos, false)
	s.who(o)
	s.told(o)
	because := func(who string, c *card) string {
		t := "-# " + who + " liked: " + c.Part
		if c.Note != "" {
			t += "\n" + quote(c.Note)
		}
		return t
	}
	them := o.id.String()
	s.add(discord.NewSmallSeparator(), discord.NewTextDisplay(because("they", theirs)+"\n"+because("you", mine)),
		discord.NewActionRow(
			back("matches", "matches"),
			discord.NewSecondaryButton("the deck", custom("deck")),
			discord.NewSecondaryButton("unmatch", custom("unmatch", them)),
			discord.NewSecondaryButton("block or report", custom("safety", them)),
		))
	return s
}

// unmatch is a block. Their cards stay until they run out, shown to
// neither, so either can still report the other by name.
func (m *Module) unmatch(ctx context.Context, v visitor, p, o *profile) error {
	if err := m.book.block(ctx, p.guild, p.User, o.User, m.now()); err != nil {
		return err
	}
	return m.matches(ctx, v, p, "✓ gone from both your lists, and you won't be dealt each other again. they aren't told", "")
}
