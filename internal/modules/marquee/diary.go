package marquee

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
)

const (
	// feedEvery is how often each linked diary is read.
	feedEvery = 20 * time.Minute
	// feedGap is the least time between two reads of letterboxd, whoever's:
	// skua reads it like a person would, one page at a time.
	feedGap = 2 * time.Second
	// feedMost caps one feed read.
	feedMost = 2 << 20
)

// lbName is a letterboxd username: letters, digits and underscores.
var lbName = regexp.MustCompile(`^[a-z0-9_]{2,15}$`)

// entry is one diary entry from a member's feed.
type entry struct {
	guid    string
	film    int64
	watched time.Time
	rating  float64 // 0 when none
	liked   bool
	rewatch bool
}

// rss is the slice of a letterboxd feed marquee reads. Lists come in the
// same feed without a film; TV comes with a tvId and no movieId: both are
// skipped.
type rss struct {
	Items []struct {
		GUID    string `xml:"guid"`
		Watched string `xml:"https://letterboxd.com watchedDate"`
		Rewatch string `xml:"https://letterboxd.com rewatch"`
		Rating  string `xml:"https://letterboxd.com memberRating"`
		Like    string `xml:"https://letterboxd.com memberLike"`
		Movie   string `xml:"https://themoviedb.org movieId"`
	} `xml:"channel>item"`
}

// parseFeed is a feed's diary entries.
func parseFeed(r io.Reader) ([]entry, error) {
	var f rss
	if err := xml.NewDecoder(r).Decode(&f); err != nil {
		return nil, err
	}
	var out []entry
	for _, it := range f.Items {
		film, err := strconv.ParseInt(strings.TrimSpace(it.Movie), 10, 64)
		if err != nil || film <= 0 || it.GUID == "" {
			continue
		}
		watched, err := time.Parse("2006-01-02", strings.TrimSpace(it.Watched))
		if err != nil {
			continue
		}
		e := entry{guid: it.GUID, film: film, watched: watched, liked: it.Like == "Yes", rewatch: it.Rewatch == "Yes"}
		if r, err := strconv.ParseFloat(strings.TrimSpace(it.Rating), 64); err == nil && r > 0 && r <= 5 {
			e.rating = r
		}
		out = append(out, e)
	}
	return out, nil
}

// errNoMember is a letterboxd name with no feed: no such member.
var errNoMember = errors.New("letterboxd: no such member")

// feed reads a member's diary, conditionally: an unchanged feed is a 304
// and nothing to read. It's the entries, and the validators for next time.
func (t *tmdb) feed(ctx context.Context, name, etag, modified string) (entries []entry, newTag, newModified string, changed bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, lbBase+"/"+name+"/rss/", nil)
	if err != nil {
		return nil, "", "", false, err
	}
	req.Header.Set("User-Agent", "skua (https://skua.lol)")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if modified != "" {
		req.Header.Set("If-Modified-Since", modified)
	}
	res, err := t.http.Do(req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return nil, "", "", false, fmt.Errorf("letterboxd: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusNotModified:
		return nil, etag, modified, false, nil
	case res.StatusCode == http.StatusNotFound:
		return nil, "", "", false, errNoMember
	case res.StatusCode != http.StatusOK:
		return nil, "", "", false, fmt.Errorf("letterboxd: a feed answered %d", res.StatusCode)
	}
	entries, err = parseFeed(io.LimitReader(res.Body, feedMost))
	if err != nil {
		return nil, "", "", false, err
	}
	return entries, res.Header.Get("ETag"), res.Header.Get("Last-Modified"), true, nil
}

// readFeeds reads the diary that's waited longest, if one is due; the feed
// loop calls it every feedGap, so feeds are read one at a time.
func (m *Module) readFeeds(ctx context.Context) {
	now := m.now()
	f, ok, err := dueFeed(ctx, m.db, now.Add(-feedEvery))
	if err != nil {
		m.log.Warn("marquee: picking a diary to read", "err", err)
		return
	}
	if !ok {
		return
	}
	entries, tag, modified, changed, err := m.tmdb.feed(ctx, f.name, f.etag, f.modified)
	switch {
	case errors.Is(err, errNoMember):
		if err := markFeed(ctx, m.db, f.name, "", "", now, true); err != nil {
			m.log.Warn("marquee: marking a diary gone", "err", err)
		}
		return
	case err != nil:
		m.mu.Lock()
		m.lbTrouble = err.Error()
		m.mu.Unlock()
		// Tried: the next read waits its turn, not every tick.
		_ = markFeed(ctx, m.db, f.name, f.etag, f.modified, now, false)
		return
	}
	m.mu.Lock()
	m.lbTrouble = ""
	m.mu.Unlock()
	if changed {
		fresh, err := keepDiary(ctx, m.db, f.name, entries)
		if err != nil {
			m.log.Warn("marquee: keeping a diary", "err", err)
			// Tried: read again in its turn, from scratch.
			_ = markFeed(ctx, m.db, f.name, "", "", now, false)
			return
		}
		m.diaryArrived(ctx, f.name, fresh)
	}
	if err := markFeed(ctx, m.db, f.name, tag, modified, now, false); err != nil {
		m.log.Warn("marquee: marking a diary read", "err", err)
	}
}

// diaryArrived redraws the wrap cards a fresh diary entry belongs to: a
// night of the same film, the entry logged within a day of it, in a server
// where the name is linked.
func (m *Module) diaryArrived(ctx context.Context, name string, fresh []entry) {
	for _, e := range fresh {
		ns, err := nightsLogged(ctx, m.db, name, e.film, e.watched)
		if err != nil {
			m.log.Warn("marquee: finding a diary entry's night", "err", err)
			continue
		}
		for _, n := range ns {
			f, err := m.film(ctx, n.film)
			if err != nil {
				f = Film{ID: n.film, Title: "the film"}
			}
			m.rewrap(ctx, n, f)
		}
	}
}

// logged is what the server's linked members logged of a night's film on
// letterboxd, within a day of it, as the wrap card says it: "@a ★★★★ ♥".
func logged(ds []diaryLine) string {
	if len(ds) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ds))
	for _, d := range ds {
		p := "<@" + d.user.String() + ">"
		if d.rating > 0 {
			p += " " + stars(d.rating)
		}
		if d.liked {
			p += " ♥"
		}
		parts = append(parts, p)
	}
	icon := brand.Mention("mq_diary")
	if icon != "" {
		icon += " "
	}
	return icon + "**on letterboxd** " + strings.Join(parts, " · ")
}

// linkCommand is /movie letterboxd: link a member's letterboxd account, by
// its name, or unlink it with off.
func (m *Module) linkCommand(ctx context.Context, e *events.ApplicationCommandInteractionCreate) error {
	guild, user := *e.GuildID(), e.User().ID
	name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(e.SlashCommandInteractionData().String("name")), "@")))
	name = strings.TrimPrefix(strings.TrimPrefix(name, "https://letterboxd.com/"), "letterboxd.com/")
	name = strings.Trim(name, "/")
	if name == "off" {
		if err := m.unlinked(ctx, guild, user); err != nil {
			return err
		}
		return reply(e, brand.ColorOK, "✓ your letterboxd isn't linked here any more")
	}
	if !lbName.MatchString(name) {
		return core.Tell("that isn't a letterboxd username: it's the name in your profile's address, letterboxd.com/name")
	}
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	entries, tag, modified, _, err := m.tmdb.feed(ctx, name, "", "")
	switch {
	case errors.Is(err, errNoMember):
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorWarn, "marquee", "", "letterboxd has no member called "+name))
	case err != nil:
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorWarn, "marquee", "", "letterboxd isn't answering skua right now; try again in a bit"))
	}
	taken, err := link(ctx, m.db, guild, user, name, m.now())
	if err != nil {
		return err
	}
	if taken != 0 && taken != user {
		return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorWarn, "marquee", "",
			"<@"+taken.String()+"> linked "+name+" here already; an admin can unlink it with /movie letterboxd off for them"))
	}
	if _, err := keepDiary(ctx, m.db, name, entries); err != nil {
		return err
	}
	m.mu.Lock()
	if taken == 0 {
		m.linked[guild]++
	}
	m.mu.Unlock()
	// What they logged before linking belongs on the cards of the nights
	// they watched, here as anywhere: all of it, not only what's new.
	m.diaryArrived(ctx, name, entries)
	if err := markFeed(ctx, m.db, name, tag, modified, m.now(), false); err != nil {
		return err
	}
	text := fmt.Sprintf("✓ linked **%s**: %d %s from your diary so far. new ones come in every 20 minutes, and show on the cards of nights you logged",
		name, len(entries), plural(len(entries), "film", "films"))
	return m.answer(ctx, e.ApplicationID(), e.Token(), brand.Card(brand.ColorOK, "marquee", "", text,
		discord.NewActionRow(discord.NewLinkButton("your diary", "https://letterboxd.com/"+name+"/films/diary/").WithEmoji(emojiOf("mq_diary")))))
}

// unlinkFor is /movie letterboxd off for someone else, by an admin.
func (m *Module) unlinkFor(ctx context.Context, e *events.ApplicationCommandInteractionCreate, who snowflake.ID) error {
	if m.Admin == nil || !m.Admin(e) {
		return core.Tell("only admins unlink someone else's letterboxd")
	}
	if err := m.unlinked(ctx, *e.GuildID(), who); err != nil {
		return err
	}
	return reply(e, brand.ColorOK, "✓ <@"+who.String()+">'s letterboxd isn't linked here any more")
}

// unlinked unlinks a member's letterboxd in a server.
func (m *Module) unlinked(ctx context.Context, guild, user snowflake.ID) error {
	was, err := unlink(ctx, m.db, guild, user)
	if err != nil || !was {
		return err
	}
	m.mu.Lock()
	m.linked[guild]--
	m.mu.Unlock()
	return nil
}
