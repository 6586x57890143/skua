package lovebird

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"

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

// gallery is a profile's photos, with words for whoever can't see them.
// covered puts each behind a spoiler.
func (s *screen) gallery(photos [][]byte, clear, covered bool) {
	if len(photos) == 0 {
		return
	}
	items := make([]discord.MediaGalleryItem, 0, len(photos))
	for i, p := range photos {
		name, alt := "hidden"+strconv.Itoa(i)+".png", "a photo hidden as pixel art"
		if clear {
			name, alt = "photo"+strconv.Itoa(i)+".jpg", "a photo of them"
		}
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
	if p == nil || p.Agreed != noticeVersion {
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
	s := page("", text)
	var row []discord.InteractiveComponent
	if p.state == open {
		row = append(row, discord.NewPrimaryButton("today's deck", custom("deck")))
	}
	matches := "matches"
	if fresh > 0 {
		matches = fmt.Sprintf("matches · %d new", fresh)
	}
	row = append(row, discord.NewSecondaryButton(matches, custom("matches")), discord.NewSecondaryButton("my nest", custom("nest")), discord.NewSecondaryButton("privacy", within("show")))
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
		"▸ a like is secret unless it's returned",
	}, "\n")), discord.NewSmallSeparator(), discord.NewTextDisplay(strings.Join([]string{
		"**before you join**",
		"▸ it's for people 18 and over",
		"▸ people with an open nest in this server can be dealt yours, and some may know you",
		"▸ what you tell it is encrypted where it's stored. skua can read it, since she has to show it, and discord carries it like any message",
		"▸ /privacy gives you a copy or erases it all, whenever you like",
	}, "\n")))
	row := []discord.InteractiveComponent{discord.NewPrimaryButton(join, custom("join")), discord.NewSecondaryButton("the whole notice", within("notice"))}
	if p != nil {
		row = append(row, discord.NewSecondaryButton("privacy", within("show")))
	}
	s.add(discord.NewActionRow(row...))
	return s
}

// nest is where a profile is built: what's done, what's left, and one
// select that opens the form for each part.
func (m *Module) nest(ctx context.Context, v visitor, p *profile, lead string) error {
	n, err := m.book.photoCount(ctx, p.id)
	if err != nil {
		return err
	}
	return v.show(nestScreen(p, n, lead))
}

func nestScreen(p *profile, photos int, lead string) screen {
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
	what := map[string]string{draft: "your nest", open: "your nest, open", paused: "your nest, closed", held: "your nest, on hold"}[p.state]
	s := page(what, lead)
	s.text(strings.Join([]string{
		line(p.basics(), "basics", basics),
		line(p.answered() >= needed, "answers", fmt.Sprintf("%d of %d, and it takes %d", p.answered(), prompts, needed)),
		line(p.laid(), "eggs", laid),
		line(photos > 0, "photos", pics),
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
	var row []discord.InteractiveComponent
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
	s.add(discord.NewActionRow(row...), discord.NewSmallSeparator(),
		discord.NewSection(discord.NewTextDisplay("-# "+nudge)).WithAccessory(discord.NewSecondaryButton(flip, custom("nudge"))))
	return s
}

func (m *Module) preview(ctx context.Context, v visitor, p *profile) error {
	photos, err := m.book.photos(ctx, p, false)
	if err != nil {
		return err
	}
	s := page("how you look", "")
	s.gallery(photos, false, false)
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
	var row []discord.InteractiveComponent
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
	s := page("erase", "## erase everything?\nyour answers, eggs, photos, likes and matches go now and can't be brought back. your matches lose you from their list",
		discord.NewActionRow(discord.NewDangerButton("erase it all", link("erased")), discord.NewSecondaryButton("keep it", link("show"))))
	s.color = brand.ColorError
	return s
}

// notice is the privacy notice, whole: GDPR article 13's list in skua's
// words. A change to what it promises raises noticeVersion.
func (m *Module) notice(p *profile, link func(string) string, in bool) screen {
	s := page("the privacy notice", "")
	for _, part := range []string{
		"**who** " + m.cfg.Keeper + " runs lovebird and answers for what it keeps. write to " + m.cfg.Contact,
		"**what** your discord id, the name, age, answers, eggs and photos you give, and your gender and who you'd like to meet if you say. also what you made of the people you were dealt, any reports and the last day you came by. photos are redrawn when they arrive, so where and when they were taken is gone",
		"**why** to introduce you to people here and to keep them safe. nothing else: no ads, no selling, no training",
		"**on what basis** your consent, and your explicit consent for what your gender, who you'd like to meet and who you like may say about your sex life or orientation. reports, blocks and bars rest on the legitimate interest in keeping members safe. take your consent back by erasing yourself; what was done before that stays lawful",
		"**who sees it** members here with an open nest can be dealt your card, which never has your gender, preferences or discord name. whoever calls your cuckoo's egg sees your photos clearly, and a match sees those and your discord name. if you're reported, this server's admins can open your card. discord carries what it shows and keeps its own copies under its own policy, outside the eu too",
		"**how it decides** by preference both ways, then at random. nobody is scored",
		fmt.Sprintf("**how long** until you erase it, leave the server or stay away %d days. likes, passes and matches go %d days after the last thing either of you did with them. a block lasts %d days and a bar its term, each kept as a scrambled code rather than a name, so leaving doesn't undo them. erasing yourself while a moderator holds your profile bars you for 90 days, and after being dealt anyone you wait a week to join again", eraseAfter, cardLife, blockLife),
		"**how it's kept** encrypted with a key of its own for each profile, and those keys with one held outside the database. whoever runs skua's server could still open it",
		"**your rights** see it, copy it, correct it, erase it, limit it or object, with /privacy, in my nest or by writing. you can complain to your country's data protection authority. you never have to join, and nothing else skua does depends on it",
	} {
		s.text(part)
	}
	if !in {
		s.add(discord.NewActionRow(discord.NewSecondaryButton("◂ back", link("show"))))
		return s
	}
	row := []discord.InteractiveComponent{back("back", "home")}
	if p == nil || p.Agreed != noticeVersion {
		row = append(row, discord.NewPrimaryButton("join", custom("join")))
	}
	s.add(discord.NewActionRow(row...))
	return s
}
