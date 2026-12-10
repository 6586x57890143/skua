package lovebird

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/core"
)

const (
	maxName   = 24
	maxAnswer = 180
	maxEgg    = 90
	maxNote   = 200
)

func labelled(name, detail string, c discord.LabelSubComponent) discord.LabelComponent {
	l := discord.NewLabel(name, c)
	l.Description = detail
	return l
}

func input(key, value, hint string, max int, style discord.TextInputStyle, required bool) discord.TextInputComponent {
	return discord.TextInputComponent{CustomID: key, Style: style, Required: required, MaxLength: max, Placeholder: hint, Value: value}
}

func modal(title, what string, parts ...discord.LayoutComponent) discord.ModalCreate {
	return discord.ModalCreate{CustomID: form + ":" + what, Title: title, Components: parts}
}

func radios(key string, list []choice, now string, required bool) discord.RadioGroupComponent {
	r := discord.RadioGroupComponent{CustomID: key, Required: required}
	for _, c := range list {
		r.Options = append(r.Options, discord.NewRadioGroupOption(c.key, c.label).WithDefault(c.key == now))
	}
	return r
}

// ticked and chosen read a form's box and radio, and only an option that
// was offered counts.
func ticked(d discord.ModalSubmitInteractionData, key string) bool {
	c, _ := d.Component(key)
	b, ok := c.(discord.CheckboxComponent)
	return ok && b.Value
}

func chosen(d discord.ModalSubmitInteractionData, key string, list []choice) string {
	c, _ := d.Component(key)
	if r, ok := c.(discord.RadioGroupComponent); ok && r.Value != nil && label(list, *r.Value) != "" {
		return *r.Value
	}
	return ""
}

func joinForm() discord.ModalCreate {
	return modal("join lovebird", "join:"+strconv.Itoa(noticeVersion()),
		labelled("i'm 18 or over", "lovebird is only for adults", discord.CheckboxComponent{CustomID: "adult"}),
		labelled("keep and show my profile", "as the privacy notice says, until i erase it", discord.CheckboxComponent{CustomID: "profile"}),
		labelled("use my gender and who i'd like to meet", "they can say something about my orientation", discord.CheckboxComponent{CustomID: "sensitive"}),
	)
}

// join takes consent. Each box is its own yes, none is ticked for anyone,
// and all three are needed: without the last, matching can't work at all,
// since who somebody likes says as much as an answer would.
func (m *Module) join(ctx context.Context, v visitor, p *profile, d discord.ModalSubmitInteractionData) error {
	if !ticked(d, "adult") {
		return core.Tell("lovebird is only for people 18 and over")
	}
	if !ticked(d, "profile") || !ticked(d, "sensitive") {
		return core.Tell("it can't introduce you to anyone without both of those, so nothing was kept")
	}
	var err error
	if p == nil {
		until, rerr := m.book.resting(ctx, *v.GuildID(), v.User().ID, m.now())
		if rerr != nil {
			return rerr
		}
		if !until.IsZero() {
			return core.Tell("you erased yourself or left a little while ago; you can join again <t:" + strconv.FormatInt(until.Unix(), 10) + ":R>")
		}
		p, err = m.book.create(ctx, *v.GuildID(), v.User().ID, m.now())
	} else {
		p.Agreed, p.On = noticeVersion(), m.now().UTC().Truncate(time.Second)
		err = m.book.save(ctx, p)
	}
	if err != nil {
		return err
	}
	lead := "✓ you're in. nobody is dealt this until you open it"
	switch p.state {
	case open:
		lead = "✓ agreed. your nest is open, so people can be dealt it; close it below if you'd rather not"
	case held:
		lead = "✓ agreed. a moderator is still looking at your profile"
	}
	return m.nest(ctx, v, p, lead)
}

// editForm is the form for one part of a profile, filled in as it stands.
func editForm(p *profile, part string) discord.ModalCreate {
	switch part {
	case "eggs":
		truths, lie := []string{"", ""}, ""
		if p.laid() {
			lie = p.Eggs[p.Cuckoo]
			truths = slices.Delete(slices.Clone(p.Eggs[:]), p.Cuckoo, p.Cuckoo+1)
		}
		return modal("three eggs", "eggs",
			labelled("something true", "the stranger the better", input("a", truths[0], "i once outran a goose", maxEgg, discord.TextInputStyleShort, true)),
			labelled("something else true", "", input("b", truths[1], "i can't whistle", maxEgg, discord.TextInputStyleShort, true)),
			labelled("the cuckoo's egg: a lie", "skua shuffles them, so make it sound like you", input("lie", lie, "i have a twin", maxEgg, discord.TextInputStyleShort, true)),
		)
	case "photos":
		return modal("photos", "photos",
			labelled("photos of you", "a moderator checks each one first. they replace what you have; none takes them down", discord.FileUploadComponent{
				CustomID: "photos", MinValues: new(0), MaxValues: maxPhotos,
				FileTypes: []discord.FileType{discord.MustNewFileType(".jpg"), discord.MustNewFileType(".jpeg"), discord.MustNewFileType(".png"), discord.MustNewFileType(".webp")},
			}),
			labelled("they're of me, clothed, with no minors", "nothing sexual, violent or gross. that gets you removed", discord.CheckboxComponent{CustomID: "mine"}),
		)
	}
	if n, ok := slot(strings.TrimPrefix(part, "answer")); ok {
		a := p.Answers[n]
		menu := discord.NewStringSelectMenu("prompt", "pick a line")
		for _, c := range asks {
			menu.Options = append(menu.Options, discord.NewStringSelectMenuOption(c.label, c.key).WithDefault(c.key == a.Prompt))
		}
		return modal("an answer", "answer:"+strconv.Itoa(n),
			labelled("the line", "", menu),
			labelled("how it ends", "leave it empty to take this answer down", input("text", a.Text, "", maxAnswer, discord.TextInputStyleParagraph, false)),
		)
	}
	age := ""
	if p.Age > 0 {
		age = strconv.Itoa(p.Age)
	}
	into := discord.CheckboxGroupComponent{CustomID: "into", MinValues: new(0), MaxValues: len(intos)}
	for _, c := range intos {
		into.Options = append(into.Options, discord.NewCheckboxGroupOption(c.key, c.label).WithDefault(slices.Contains(p.Into, c.key)))
	}
	return modal("the basics", "basics",
		labelled("what should they call you?", "it doesn't have to be your discord name", input("name", p.Name, "", maxName, discord.TextInputStyleShort, true)),
		labelled("your age", "", input("age", age, "", 2, discord.TextInputStyleShort, true)),
		labelled("you're", "never shown; skip it and you meet people open to anyone", radios("gender", append(slices.Clone(genders), choice{"unsaid", "rather not say"}), p.Gender, false)),
		labelled("you'd like to meet", "never shown; none ticked means anyone", into),
		labelled("you're here for", "this one is on your card", radios("for", fors, p.For, true)),
	)
}

func slot(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0 && n < prompts
}

func (m *Module) keep(ctx context.Context, v visitor, p *profile, lead string) error {
	was := p.state
	if err := m.book.save(ctx, p); err != nil {
		return err
	}
	switch {
	case p.state == paused && was == open:
		lead += ". it closed, since there isn't enough in it now"
	case p.state == draft && p.ready():
		lead += ". that's everything it takes, so open it when you're ready"
	}
	return m.nest(ctx, v, p, lead)
}

func (m *Module) basics(ctx context.Context, v visitor, p *profile, d discord.ModalSubmitInteractionData) error {
	age, err := strconv.Atoi(strings.TrimSpace(d.Text("age")))
	if err != nil || age < 1 {
		return core.Tell("your age has to be a number")
	}
	if age < adult {
		// Believed, whatever the box said and in every server: nothing of
		// theirs is kept but the bar, which ends around when they turn 18.
		if err := m.book.bar(ctx, everywhere, p.User, m.now().AddDate(adult-age, 0, 0)); err != nil {
			return err
		}
		if err := m.book.eraseAll(ctx, p.User); err != nil {
			return err
		}
		return v.show(page("", "lovebird is only for people 18 and over, so what you told it has been erased in every server. if that was a typo, write to "+m.cfg.Contact))
	}
	name, err := tidy(m.filter, "your name", d.Text("name"), maxName, false)
	if err != nil {
		return err
	}
	why := chosen(d, "for", fors)
	if why == "" {
		return core.Tell("say what you're here for")
	}
	var into []string
	c, _ := d.Component("into")
	if g, ok := c.(discord.CheckboxGroupComponent); ok {
		for _, o := range intos {
			if slices.Contains(g.Values, o.key) {
				into = append(into, o.key)
			}
		}
	}
	p.Name, p.Age, p.Gender, p.Into, p.For = name, age, chosen(d, "gender", genders), into, why
	return m.keep(ctx, v, p, "✓ basics kept")
}

func (m *Module) answer(ctx context.Context, v visitor, p *profile, d discord.ModalSubmitInteractionData, arg string) error {
	n, ok := slot(arg)
	if !ok {
		return errOld
	}
	if strings.TrimSpace(d.Text("text")) == "" {
		p.Answers[n] = answer{}
		return m.keep(ctx, v, p, "✓ answer taken down")
	}
	text, err := tidy(m.filter, "your answer", d.Text("text"), maxAnswer, true)
	if err != nil {
		return err
	}
	picked := d.StringValues("prompt")
	if len(picked) != 1 || label(asks, picked[0]) == "" {
		return core.Tell("pick a line to finish")
	}
	for i, a := range p.Answers {
		if i != n && a.Prompt == picked[0] {
			return core.Tell("you've already finished that line; pick another")
		}
	}
	p.Answers[n] = answer{picked[0], text}
	return m.keep(ctx, v, p, "✓ answer kept")
}

// lay shuffles the eggs once, as they're laid: an order that changed from
// one viewer to the next would let two of them compare.
func (m *Module) lay(ctx context.Context, v visitor, p *profile, d discord.ModalSubmitInteractionData) error {
	var got [eggs]string
	for i, key := range []string{"a", "b", "lie"} {
		t, err := tidy(m.filter, "an egg", d.Text(key), maxEgg, false)
		if err != nil {
			return err
		}
		if slices.Contains(got[:i], t) {
			return core.Tell("two of those are the same egg")
		}
		got[i] = t
	}
	last := eggs - 1
	p.Cuckoo = m.pick(eggs)
	got[p.Cuckoo], got[last] = got[last], got[p.Cuckoo]
	p.Eggs = got
	p.Clutch++
	return m.keep(ctx, v, p, "✓ three eggs laid")
}

// photos takes an upload. Fetching and developing it is slow, and the
// router runs on the gateway's goroutine, so that happens off it and the
// card is edited when it's done.
func (m *Module) photos(ctx context.Context, e *events.ModalSubmitInteractionCreate, p *profile) error {
	files := e.Data.Attachments("photos")
	if len(files) > 0 && !ticked(e.Data, "mine") {
		return core.Tell("tick the box to say they're of you; nothing was kept")
	}
	if len(files) > maxPhotos {
		return core.Tell("four photos is the most")
	}
	if len(files) > 0 && p.Refused >= maxRefused {
		return core.Tell("moderators have turned your photos down too often, so you can't add more; lovebird works without them")
	}
	for _, f := range files {
		if f.Size > maxUpload {
			return errPhoto
		}
	}
	done, err := m.sending(p.User, len(files) > 0)
	if err != nil {
		return err
	}
	if err := e.DeferUpdateMessage(rest.WithCtx(ctx)); err != nil {
		done()
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	stay := context.AfterFunc(m.up, cancel) // a shutdown ends it, and it says so
	m.work.Go(func() {
		defer cancel()
		defer stay()
		defer done()
		err := m.hang(ctx, e, p, files)
		if err == nil {
			return
		}
		tell, ok := errors.AsType[core.Tell](err)
		if !ok {
			m.log.Warn("lovebird: keeping photos", "err", err)
			tell = "something went wrong with those photos; preview your nest to see which ones are up, then try again"
		}
		m.followUp(ctx, e, "✗ "+string(tell))
	})
	return nil
}

// maxSends is how many uploads one member gets a day, refused ones too:
// each can cost staff a look and the keeper's key a few calls.
const maxSends = 6

// sends is who has sent photos on day, how often, and who still has some
// on the way.
//
// ponytail: in memory, so a restart starts the day over.
type sends struct {
	day  time.Time
	n    map[snowflake.ID]int
	busy map[snowflake.ID]bool
}

// sending lets user's upload in, one at a time. done is for when it's over.
func (m *Module) sending(user snowflake.ID, counts bool) (done func(), err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if today := day(m.now()); m.sent.n == nil || !m.sent.day.Equal(today) {
		m.sent.day, m.sent.n = today, map[snowflake.ID]int{}
	}
	if m.sent.busy[user] {
		return nil, core.Tell("your last photos are still developing; give them a moment")
	}
	if counts {
		if m.sent.n[user] >= maxSends {
			return nil, core.Tell("that's enough photos for one day; send others tomorrow")
		}
		m.sent.n[user]++
	}
	if m.sent.busy == nil {
		m.sent.busy = map[snowflake.ID]bool{}
	}
	m.sent.busy[user] = true
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.sent.busy, user)
	}, nil
}

// Shut gives what's under way d to finish, then cuts uploads short and
// gives them as long again to say so. It's for after the gateway closes.
func (m *Module) Shut(d time.Duration) bool {
	over := make(chan struct{})
	go func() { m.work.Wait(); close(over) }()
	select {
	case <-over:
		return true
	case <-time.After(d):
	}
	m.down()
	select {
	case <-over:
		return true
	case <-time.After(d):
		return false
	}
}

// followUp tells someone how something went once the reply can't. It has
// its own time: ctx running out may be what it's there to say.
func (m *Module) followUp(ctx context.Context, e interface {
	discord.Interaction
	Client() *bot.Client
}, text string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := e.Client().Rest.CreateFollowupMessage(e.ApplicationID(), e.Token(), discord.MessageCreate{
		Content: text, Flags: discord.MessageFlagEphemeral, AllowedMentions: core.NoPings(),
	}, rest.WithCtx(ctx)); err != nil {
		m.log.Warn("lovebird: saying how something went", "err", err)
	}
}

// hang fetches, develops and keeps files in place of p's photos.
func (m *Module) hang(ctx context.Context, e *events.ModalSubmitInteractionCreate, p *profile, files []discord.Attachment) (err error) {
	defer func() {
		if recover() != nil { // a decoder's, whose text could hold the picture
			err = errors.New("lovebird: a photo panicked its decoder")
		}
	}()
	// Held for the whole upload, so however many people send four at once
	// skua holds one person's.
	select {
	case m.darkroom <- struct{}{}:
		defer func() { <-m.darkroom }()
	case <-ctx.Done():
		return core.Tell("skua is busy with other people's photos; try again in a few minutes")
	}
	done := make([]photo, 0, len(files))
	for _, f := range files {
		raw, err := fetch(ctx, f.URL)
		if err != nil {
			return err
		}
		ph, err := develop(raw)
		if err != nil {
			return err
		}
		done = append(done, ph)
	}
	if bad := m.glance(ctx, p, done); bad >= 0 {
		return core.Tell("none of those were kept. an automatic check says of photo " + strconv.Itoa(bad+1) + ": " + label(refusals, done[bad].doubt) + ". if it's wrong, write to " + m.cfg.Contact)
	}
	_, waiting, err := m.book.photoCount(ctx, p.id)
	if err != nil {
		return err
	}
	if err := m.book.setPhotos(ctx, p, done, m.now()); err != nil {
		return err
	}
	// They're kept now, so nothing from here on may say they weren't.
	lead := "✓ photos taken down"
	if len(done) > 0 {
		lead = "✓ photos kept, without the place and time in them. a moderator looks at them before anyone else can"
		// One card in the staff channel is enough for one nest.
		if waiting == 0 {
			if err := m.develops(ctx, e.Client().Rest, p); err != nil {
				m.log.Error("lovebird: photos to check didn't reach the staff channel; they're listed on its /help page", "guild", p.guild, "err", err)
			}
		}
	}
	// Read again: it may have changed while they developed.
	p, err = m.book.byID(ctx, p.guild, p.id)
	if err == nil {
		if p.Refusal != "" { // answered
			p.Refusal = ""
			if err := m.book.save(ctx, p); err != nil {
				m.log.Warn("lovebird: clearing why photos were refused", "err", err)
			}
		}
		s := nestScreen(p, len(done), len(done), lead)
		m.paint(ctx, &s)
		_, err = e.Client().Rest.UpdateInteractionResponse(e.ApplicationID(), e.Token(), s.update(), rest.WithCtx(ctx))
	}
	if err != nil {
		m.log.Warn("lovebird: showing a nest after its photos changed", "err", err)
		m.followUp(ctx, e, lead)
	}
	return nil
}

func (m *Module) flip(ctx context.Context, v visitor, p *profile, up bool) error {
	lead := "✓ closed; nobody new is dealt you"
	switch {
	case p.state == held:
		return core.Tell("a moderator is looking at your profile; it can open again when they're done")
	case up && !p.ready():
		return core.Tell("there's a bit more to build first")
	case up:
		p.state, lead = open, "✓ your nest is open, and today's deck is one step back"
	case p.state == open:
		p.state = paused
	}
	return m.keep(ctx, v, p, lead)
}

// export is a member's own data as a zip: everything they gave and what
// they made of others, with nobody else's words or name in it.
func (m *Module) export(ctx context.Context, e *events.ComponentInteractionCreate, p *profile) error {
	cards, err := m.book.cards(ctx, p)
	if err != nil {
		return err
	}
	type made struct {
		On string `json:"dealt_on"`
		view
	}
	out := struct {
		Profile body   `json:"profile"`
		State   string `json:"state"`
		Cards   []made `json:"cards"`
		// Doubts are what the automatic check made of photos still waiting.
		Doubts []string `json:"photo_check"`
		Seen   string   `json:"last_came_by"`
	}{Profile: p.body, State: p.state, Cards: []made{}}
	if out.Seen, err = m.book.seen(ctx, p.id); err != nil {
		return err
	}
	if out.Doubts, err = m.book.doubts(ctx, p); err != nil {
		return err
	}
	for _, c := range cards {
		out.Cards = append(out.Cards, made{c.on.Format(time.DateOnly), c.view})
	}
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return errors.New("lovebird: an export wouldn't encode")
	}
	photos, err := m.book.album(ctx, p, true)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	put := func(name string, data []byte) {
		if w, err := z.Create(name); err == nil {
			_, _ = w.Write(data) // to memory
		}
	}
	put("lovebird.json", raw)
	for i, ph := range photos {
		put("photo"+strconv.Itoa(i+1)+".jpg", ph)
	}
	if err := z.Close(); err != nil {
		return err
	}
	return e.CreateMessage(discord.MessageCreate{
		Content: "what lovebird keeps about you here. reports are never in it, whether or not there are any, to protect whoever makes them. save it somewhere safe and dismiss this",
		Files:   []*discord.File{discord.NewFile("lovebird.zip", "", &buf)},
		Flags:   discord.MessageFlagEphemeral, AllowedMentions: core.NoPings(),
	}, rest.WithCtx(ctx))
}
