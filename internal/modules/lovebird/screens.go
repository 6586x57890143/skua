package lovebird

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

// screen is one card and its pictures. Every screen replaces the last in
// the same message, which only the member sees.
type screen struct {
	color int
	parts []discord.ContainerSubComponent
	files []*discord.File
	pic   *picture
}

// picture is a drawing still to be made, set under the screen's first
// line. key names one with nobody in it, which is drawn once and kept.
type picture struct {
	alt   string
	key   string
	still bool
	draw  func(still bool) (drawing, error)
}

// paint makes s's picture and puts it in. A screen says everything in
// words too, so one that can't be drawn, or not soon, goes without.
func (m *Module) paint(ctx context.Context, s *screen) {
	if s.pic == nil {
		return
	}
	pic := *s.pic
	s.pic = nil
	d, err := m.drawn(ctx, pic)
	if err != nil {
		m.log.Warn("lovebird: a screen went without its picture", "err", err)
		return
	}
	name := "lovebird." + d.ext
	s.files = append([]*discord.File{discord.NewFile(name, pic.alt, bytes.NewReader(d.raw))}, s.files...)
	s.parts = slices.Insert(s.parts, 1, discord.ContainerSubComponent(discord.NewMediaGallery(discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: pic.alt})))
}

// keptPictures bounds the scenes kept: past it they start over.
const keptPictures = 32

func (m *Module) drawn(ctx context.Context, p picture) (d drawing, err error) {
	defer func() {
		if recover() != nil { // whose text could hold the picture
			err = errors.New("lovebird: drawing a picture panicked")
		}
	}()
	key := ""
	if p.key != "" {
		key = fmt.Sprint(p.key, p.still)
		m.mu.Lock()
		d, ok := m.prints[key]
		m.mu.Unlock()
		if ok {
			return d, nil
		}
	}
	// Discord waits three seconds for an answer, so a queue isn't worth it.
	wait, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	select {
	case m.easels <- struct{}{}:
		defer func() { <-m.easels }()
	case <-wait.Done():
		return d, errors.New("lovebird: too many pictures at once")
	}
	if d, err = p.draw(p.still); err != nil || key == "" {
		return d, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.prints) >= keptPictures {
		clear(m.prints)
	}
	m.prints[key] = d
	return d, nil
}

// scene puts a perch on s.
func (s *screen) scene(kind string, p *profile) {
	alt := map[string]string{
		together: "two lovebirds side by side on a blossoming branch, hearts going up", apart: "two lovebirds at either end of a blossoming branch, looking over",
		alone: "a lovebird on a blossoming branch", asleep: "a lovebird asleep on a branch under the moon",
	}[kind]
	s.pic = &picture{alt: alt, key: kind, still: p != nil && p.Still, draw: func(still bool) (drawing, error) { return perch(kind, still) }}
}

func page(what, text string, parts ...discord.ContainerSubComponent) screen {
	head := "**lovebird**"
	if e := brand.Mention("mod_" + Name); e != "" {
		head = e + " " + head
	}
	if what != "" {
		head += " · " + what
	}
	if text != "" {
		head += "\n" + text
	}
	return screen{color: brand.ColorLove, parts: append([]discord.ContainerSubComponent{discord.NewTextDisplay(head)}, parts...)}
}

func (s screen) box() discord.ContainerComponent {
	return discord.NewContainer(s.parts...).WithAccentColor(s.color)
}

func (s screen) create() discord.MessageCreate {
	return discord.MessageCreate{
		Components: []discord.LayoutComponent{s.box()}, Files: s.files,
		Flags: discord.MessageFlagIsComponentsV2 | discord.MessageFlagEphemeral, AllowedMentions: core.NoPings(),
	}
}

func (s screen) update() discord.MessageUpdate {
	u := discord.NewMessageUpdateV2(s.box())
	u.AllowedMentions = core.NoPings()
	return core.Edit(u, s.files...)
}

func (s *screen) add(parts ...discord.ContainerSubComponent) { s.parts = append(s.parts, parts...) }
func (s *screen) text(t string)                              { s.add(discord.NewTextDisplay(t)) }

func custom(parts ...string) string { return id + ":" + strings.Join(parts, ":") }

func back(label, verb string) discord.ButtonComponent {
	return discord.NewSecondaryButton("◂ "+label, custom(verb))
}

// gallery is a profile's photos as they are, with words for whoever can't
// see them. covered puts each behind a spoiler.
func (s *screen) gallery(photos [][]byte, covered bool) {
	if len(photos) == 0 {
		return
	}
	items := make([]discord.MediaGalleryItem, 0, len(photos))
	for i, p := range photos {
		name, alt := "photo"+strconv.Itoa(i)+".jpg", "a photo of them"
		s.files = append(s.files, discord.NewFile(name, alt, bytes.NewReader(p)))
		items = append(items, discord.MediaGalleryItem{Media: discord.UnfurledMediaItem{URL: "attachment://" + name}, Description: alt, Spoiler: covered})
	}
	s.add(discord.NewMediaGallery(items...))
}

// who is a profile's name, age and what they're here for, then answers.
func (s *screen) who(p *profile) {
	s.text(fmt.Sprintf("## %s, %d\n-# here for %s", plain(p.Name), p.Age, label(fors, p.For)))
	var t strings.Builder
	for _, a := range p.Answers {
		if a.Text != "" {
			fmt.Fprintf(&t, "-# %s\n**%s**\n", label(asks, a.Prompt), plain(a.Text))
		}
	}
	if t.Len() > 0 {
		s.add(discord.NewSmallSeparator(), discord.NewTextDisplay(strings.TrimSuffix(t.String(), "\n")))
	}
	s.add(discord.NewSmallSeparator())
}

// quote is a note on one line. Escaping at most doubles member text, which
// keeps the longest card inside the 4000 characters Discord takes.
func quote(s string) string { return "> " + plain(strings.Join(strings.Fields(s), " ")) }

// told is the eggs with the cuckoo's shown.
func (s *screen) told(p *profile) {
	var t strings.Builder
	t.WriteString("-# their eggs\n")
	for i, e := range p.Eggs {
		mark := "✓ "
		if i == p.Cuckoo {
			mark = "✗ the cuckoo's: "
		}
		t.WriteString(mark + plain(e) + "\n")
	}
	s.text(strings.TrimSuffix(t.String(), "\n"))
}

// home is where /lovebird lands.
func (m *Module) home(ctx context.Context, v visitor, p *profile) error {
	if p == nil || p.Agreed != noticeVersion() {
		return v.show(m.welcome(p))
	}
	if p.state == draft {
		return m.nest(ctx, v, p, "")
	}
	found, err := m.found(ctx, p)
	if err != nil {
		return err
	}
	fresh := 0
	for _, f := range found {
		if !f.card.Seen {
			fresh++
		}
	}
	text := "## hello again, " + plain(p.Name)
	switch {
	case p.state == held:
		text += "\n! a moderator is looking at your profile, so nobody is dealt it until they're done"
	case p.state == paused:
		text += "\nyour nest is closed: nobody new is dealt you, and your matches are still here"
	case fresh > 0:
		text += "\nsomething hatched while you were away"
	default:
		text += "\nthere might be someone in today's deck"
	}
	if p.Refusal != "" {
		text += "\n! " + refused(p)
	}
	s := page("", text)
	switch {
	case p.state != open:
		s.scene(asleep, p)
	case fresh > 0:
		s.scene(together, p)
	default:
		s.scene(apart, p)
	}
	var row []discord.ActionRowSubComponent
	if p.state == open {
		row = append(row, icon(discord.NewPrimaryButton("today's deck", custom("deck")), "deck"))
	}
	matches := "matches"
	if fresh > 0 {
		matches = fmt.Sprintf("matches · %d new", fresh)
	}
	row = append(row, icon(discord.NewSecondaryButton(matches, custom("matches")), "pair"), icon(discord.NewSecondaryButton("my nest", custom("nest")), "nest"), discord.NewSecondaryButton("privacy", within("show")))
	s.add(discord.NewActionRow(row...))
	return v.show(s)
}

// welcome is what somebody reads before they tell skua anything.
func (m *Module) welcome(p *profile) screen {
	text, join := "## find your bird\nthree eggs, a couple of answers and photos that have to be earned", "join"
	if p != nil {
		text, join = "## the privacy notice changed\nread it before you go on. nobody is dealt your profile until you agree to it again, and you can still erase yourself under privacy", "agree again"
	}
	s := page("", text, discord.NewSmallSeparator(), discord.NewTextDisplay(strings.Join([]string{
		"**how it goes**",
		"▸ one of your three eggs is a cuckoo's, planted and false",
		"▸ whoever calls it sees your photos; until then they're pixel art",
		"▸ a moderator checks every photo before anyone else can see it",
		"▸ a like is secret unless it's returned",
	}, "\n")), discord.NewSmallSeparator(), discord.NewTextDisplay(strings.Join([]string{
		"**before you join**",
		"▸ it's for people 18 and over",
		"▸ people with an open nest in this server can be dealt yours, and some may know you",
		"▸ what you tell it is encrypted where it's stored. skua can read it, since she has to show it, and discord carries it like any message",
		"▸ /privacy gives you a copy or erases it all, whenever you like",
	}, "\n")))
	s.scene(apart, p)
	row := []discord.ActionRowSubComponent{icon(discord.NewPrimaryButton(join, custom("join", strconv.Itoa(noticeVersion()))), "like"), discord.NewSecondaryButton("the whole notice", within("notice"))}
	if p != nil {
		row = append(row, discord.NewSecondaryButton("privacy", within("show")))
	}
	s.add(discord.NewActionRow(row...))
	return s
}

// nest is where a profile is built: what's done, what's left, and one
// select that opens the form for each part.
func (m *Module) nest(ctx context.Context, v visitor, p *profile, lead string) error {
	n, waiting, err := m.book.photoCount(ctx, p.id)
	if err != nil {
		return err
	}
	return v.show(nestScreen(p, n, waiting, lead))
}

// refused is why a member's last photos were turned down.
func refused(p *profile) string {
	return "a moderator took your photos down: " + label(refusals, p.Refusal)
}

// icon puts one of lovebird's icons on a button, once Discord has them.
func icon(b discord.ButtonComponent, name string) discord.ButtonComponent {
	b.Emoji = brand.ComponentEmoji("lb_" + name)
	return b
}

func nestScreen(p *profile, photos, waiting int, lead string) screen {
	line := func(done bool, what, detail string) string {
		mark := "▸ "
		if done {
			mark = "✓ "
		}
		return mark + "**" + what + "** " + detail
	}
	basics := "your name, your age and what you're here for"
	if p.basics() {
		basics = fmt.Sprintf("%s, %d, here for %s", plain(p.Name), p.Age, label(fors, p.For))
	}
	laid := "two true things about you and a lie"
	if p.laid() {
		laid = "laid, with the cuckoo's among them"
	}
	pics := "up to four, if you like"
	if photos > 0 {
		pics = fmt.Sprintf("%d of %d, hidden until they're earned", photos, maxPhotos)
	}
	if waiting > 0 {
		pics = fmt.Sprintf("%d of %d, and nobody sees them until a moderator has checked them", photos, maxPhotos)
	} else if photos == 0 && p.Refusal != "" {
		pics = refused(p)
	}
	what := map[string]string{draft: "your nest", open: "your nest, open", paused: "your nest, closed", held: "your nest, on hold"}[p.state]
	s := page(what, lead)
	b := build{named: p.basics(), answers: p.answered(), laid: p.laid(), photos: photos, waiting: waiting > 0, open: p.state == open}
	s.pic = &picture{alt: "your nest as far as it's built", key: b.key(), still: p.Still, draw: b.draw}
	s.text(strings.Join([]string{
		line(p.basics(), "basics", basics),
		line(p.answered() >= needed, "answers", fmt.Sprintf("%d of %d, and it takes %d", p.answered(), prompts, needed)),
		line(p.laid(), "eggs", laid),
		line(photos > 0 && waiting == 0, "photos", pics),
	}, "\n"))
	option := func(label, value, detail string) discord.StringSelectMenuOption {
		return discord.NewStringSelectMenuOption(label, value).WithDescription(detail)
	}
	opts := []discord.StringSelectMenuOption{option("basics", "basics", "name, age, who you'd like to meet")}
	for i, a := range p.Answers {
		detail := "pick a line and finish it"
		if a.Text != "" {
			detail = label(asks, a.Prompt)
		}
		opts = append(opts, option("answer "+strconv.Itoa(i+1), "answer"+strconv.Itoa(i), detail))
	}
	opts = append(opts, option("eggs", "eggs", "two true, one planted"), option("photos", "photos", "jpeg, png or webp, 12 MB each"))
	s.add(discord.NewActionRow(discord.NewStringSelectMenu(custom("edit"), "build or change something", opts...)))
	var row []discord.ActionRowSubComponent
	if p.state != draft {
		row = append(row, back("back", "home"))
	}
	switch p.state {
	case open:
		row = append(row, discord.NewSecondaryButton("close it", custom("pause")))
	case draft, paused:
		row = append(row, discord.NewPrimaryButton("open it", custom("open")).WithDisabled(!p.ready()))
	}
	if p.basics() {
		row = append(row, discord.NewSecondaryButton("see it as they do", custom("preview")))
	}
	if p.state == draft {
		row = append(row, discord.NewSecondaryButton("privacy", within("show")))
	}
	nudge, flip := "she won't dm you about a match", "dm me"
	if p.Nudge {
		nudge, flip = "she dms you when you match, and the dm doesn't say what it's about", "don't dm me"
	}
	moves, stop := "the pictures move", "keep them still"
	if p.Still {
		moves, stop = "the pictures keep still", "let them move"
	}
	s.add(discord.NewActionRow(row...), discord.NewSmallSeparator(),
		discord.NewSection(discord.NewTextDisplay("-# "+nudge)).WithAccessory(discord.NewSecondaryButton(flip, custom("nudge"))),
		discord.NewSection(discord.NewTextDisplay("-# "+moves)).WithAccessory(discord.NewSecondaryButton(stop, custom("still"))))
	return s
}

func (m *Module) preview(ctx context.Context, v visitor, p *profile) error {
	photos, err := m.book.album(ctx, p, false)
	if err != nil {
		return err
	}
	s := page("how you look", "")
	s.pic = &picture{alt: "your card as someone who's dealt it sees it", still: p.Still, draw: func(still bool) (drawing, error) {
		me, err := sit(p, nil, photos)
		if err != nil {
			return drawing{}, err
		}
		return deal(me, nil, fromDeck, perDay-1, still)
	}}
	s.who(p)
	if p.laid() {
		t := "-# one of these is a cuckoo's"
		for _, e := range p.Eggs {
			t += "\n▸ " + plain(e)
		}
		s.text(t)
	}
	s.text("-# your gender, who you'd like to meet and your discord name aren't on it")
	s.add(discord.NewActionRow(back("my nest", "nest")))
	return v.show(s)
}

// privacy is what a member can do about their data. link makes its buttons,
// and in is whether lovebird is where they came from.
func (m *Module) privacy(p *profile, link func(string) string, in bool) screen {
	if p == nil {
		return page("privacy", "lovebird has no profile of yours in this server\n-# questions go to "+m.cfg.Contact,
			discord.NewActionRow(discord.NewSecondaryButton("the whole notice", link("notice"))))
	}
	var row []discord.ActionRowSubComponent
	if in {
		row = append(row, back("back", "home"))
	}
	return page("privacy", "", discord.NewTextDisplay(strings.Join([]string{
		"**agreed** to the notice <t:" + strconv.FormatInt(p.On.Unix(), 10) + ":D>",
		"**kept** until you erase it, leave the server or stay away " + strconv.Itoa(eraseAfter) + " days",
		"**likes, passes and matches** kept " + strconv.Itoa(cardLife) + " days from the last thing either of you did with them",
		"**questions** " + m.cfg.Contact,
	}, "\n")), discord.NewActionRow(append(row,
		discord.NewSecondaryButton("the whole notice", link("notice")),
		discord.NewSecondaryButton("a copy of it all", link("export")), discord.NewDangerButton("erase me", link("erase")),
	)...))
}

func eraseScreen(link func(string) string) screen {
	s := page("erase", "## erase everything?\nyour answers, eggs, photos, likes and matches go now and can't be brought back. your matches lose you from their list. it's at least a week before you can join again",
		discord.NewActionRow(discord.NewDangerButton("erase it all", link("erased")), discord.NewSecondaryButton("keep it", link("show"))))
	s.color = brand.ColorError
	return s
}

// notice is the privacy notice, whole: GDPR article 13's list in skua's
// words. A change to what it promises raises notices.
func (m *Module) notice(p *profile, link func(string) string, in bool) screen {
	s := page("the privacy notice", "")
	machine := ""
	if watched.Load() {
		machine = "each photo is first sent, without your name or id, through openrouter in the us to an ai model that may run outside the eu, only ones that promise not to keep it or train on it. it turns away what's plainly sexual or gross, and you can write if it gets yours wrong. "
	}
	for _, part := range []string{
		"**who** " + m.cfg.Keeper + " runs lovebird and answers for what it keeps. write to " + m.cfg.Contact,
		"**what** your discord id, the name, age, answers, eggs and photos you give, and your gender and who you'd like to meet if you say. also what you made of the people you were dealt, any reports and the last day you came by. photos are redrawn when they arrive, so where and when they were taken is gone",
		"**why** to introduce you to people here and to keep them safe. nothing else: no ads, no selling, no training",
		"**on what basis** your consent, and your explicit consent for what your gender, who you'd like to meet and who you like may say about your sex life or orientation. checking photos, reports, blocks and bars rest on the legitimate interest in keeping members safe. take your consent back by erasing yourself; what was done before that stays lawful",
		"**who sees it** members here with an open nest can be dealt your card, which never has your gender, preferences or discord name. " + machine + "this server's admins look at your photos, with the name and age on your card, before anyone else can. whoever calls your cuckoo's egg sees them clearly, and a match sees those and your discord name. if you're reported, this server's admins can open your card. discord carries what it shows and keeps its own copies under its own policy, outside the eu too",
		"**how it decides** by preference both ways, then at random. nobody is scored",
		fmt.Sprintf("**how long** until you erase it, leave the server or stay away %d days. likes, passes and matches go %d days after the last thing either of you did with them. a block lasts %d days and a bar its term, each kept as a scrambled code rather than a name, so leaving doesn't undo them. erasing yourself or leaving means a week's wait to join again, or 90 days if a moderator holds your profile or has turned your photos down three times. giving an age under 18 erases you in every server and bars you from them all until you'd be 18", eraseAfter, cardLife, blockLife),
		"**how it's kept** encrypted with a key of its own for each profile, and those keys with one held outside the database. whoever runs skua's server could still open it",
		"**your rights** see it, copy it, correct it, erase it, limit it or object, with /privacy, in my nest or by writing. you can complain to your country's data protection authority. you never have to join, and nothing else skua does depends on it",
	} {
		s.text(part)
	}
	if !in {
		s.add(discord.NewActionRow(discord.NewSecondaryButton("◂ back", link("show"))))
		return s
	}
	row := []discord.ActionRowSubComponent{back("back", "home")}
	if p == nil || p.Agreed != noticeVersion() {
		row = append(row, discord.NewPrimaryButton("join", custom("join", strconv.Itoa(noticeVersion()))))
	}
	s.add(discord.NewActionRow(row...))
	return s
}
