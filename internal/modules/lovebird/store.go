package lovebird

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/vault"
)

// DB is the slice of a pool lovebird uses.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

// How long things are kept, in days.
const (
	hideAfter  = 30  // away this long, a profile isn't dealt
	eraseAfter = 90  // and this long, it's erased
	cardLife   = 60  // two people's cards, from the last thing either did
	blockLife  = 730 // a block, past both profiles
)

// book is the store: sealed on the way in, opened on the way out. Nothing
// opened is kept in memory past the call that asked.
type book struct {
	db    DB
	vault *vault.Vault
}

type profileID []byte

func (id profileID) String() string { return base64.RawURLEncoding.EncodeToString(id) }

func parseID(s string) (profileID, bool) {
	id, err := base64.RawURLEncoding.DecodeString(s)
	return id, err == nil && len(id) == 16
}

// profile is one opened. sealed is its body as read, which a save must
// still find.
type profile struct {
	body
	id     profileID
	guild  snowflake.ID
	state  string
	key    *vault.Key
	sealed []byte
	stale  bool // kept under an older master key
}

// errNone is nobody found.
var errNone = errors.New("lovebird: no such profile")

var errMoved = core.Tell("your profile changed while you were doing that; run /lovebird again")

const profileCols = `id, guild_id, tag, key, body, state`

func (b *book) tags(guild, user snowflake.ID) [][]byte {
	return b.vault.Tags("member", uint64(guild), uint64(user))
}

// scan opens one row. A row whose sealed member doesn't match its tag was
// tampered with, and is refused.
func (b *book) scan(row pgx.Row) (p *profile, stale bool, err error) {
	p = &profile{}
	var g int64
	var tag, key []byte
	if err := row.Scan(&p.id, &g, &tag, &key, &p.sealed, &p.state); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			err = errNone
		}
		return nil, false, err
	}
	p.guild = snowflake.ID(g)
	if p.key, stale, err = b.vault.Unwrap(p.id, key); err != nil {
		return nil, false, err
	}
	raw, err := p.key.Open("body", p.sealed)
	if err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(raw, &p.body); err != nil {
		return nil, false, errors.New("lovebird: a body isn't json") // never the json itself
	}
	tags := b.tags(p.guild, p.User)
	for _, t := range tags {
		if bytes.Equal(t, tag) {
			return p, stale || !bytes.Equal(t, tags[0]), nil
		}
	}
	return nil, false, vault.ErrSealed
}

// mine is a member's own profile in a server, or errNone.
func (b *book) mine(ctx context.Context, guild, user snowflake.ID) (*profile, error) {
	p, _, err := b.scan(b.db.QueryRow(ctx, `select `+profileCols+` from lovebird_profile where guild_id = $1 and tag = any($2)`, int64(guild), b.tags(guild, user)))
	return p, err
}

// byID is a profile in guild by its random id.
func (b *book) byID(ctx context.Context, guild snowflake.ID, id profileID) (*profile, error) {
	p, _, err := b.scan(b.db.QueryRow(ctx, `select `+profileCols+` from lovebird_profile where guild_id = $1 and id = $2`, int64(guild), []byte(id)))
	return p, err
}

// create starts a member's profile with the notice they agreed to.
func (b *book) create(ctx context.Context, guild, user snowflake.ID, now time.Time) (*profile, error) {
	p := &profile{id: make([]byte, 16), guild: guild, state: draft, body: body{User: user, Agreed: noticeVersion(), On: now.UTC().Truncate(time.Second)}}
	rand.Read(p.id)
	var key []byte
	var err error
	if p.key, key, err = b.vault.NewKey(p.id); err != nil {
		return nil, err
	}
	if p.sealed, err = seal(p.key, "body", p.body); err != nil {
		return nil, err
	}
	tag, err := b.db.Exec(ctx, `insert into lovebird_profile (id, guild_id, tag, key, body, seen_on) values ($1, $2, $3, $4, $5, $6) on conflict do nothing`,
		[]byte(p.id), int64(guild), b.tags(guild, user)[0], key, p.sealed, day(now))
	if err == nil && tag.RowsAffected() == 0 {
		return b.mine(ctx, guild, user) // two presses at once
	}
	return p, err
}

// locked runs do in a transaction holding the profile's row, so what it
// reads of the profile and its reports is still so when it writes.
func (b *book) locked(ctx context.Context, id profileID, do func(b *book, state string) error) error {
	return pgx.BeginFunc(ctx, b.db, func(tx pgx.Tx) error {
		var state string
		err := tx.QueryRow(ctx, `select state from lovebird_profile where id = $1 for update`, []byte(id)).Scan(&state)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNone
		}
		if err != nil {
			return err
		}
		return do(&book{db: tx, vault: b.vault}, state)
	})
}

// save keeps p's body, and its state unless a moderator holds it. It's
// refused if the body isn't the one p was read with, or if the profile was
// held since: what was reported has to still be there for a moderator.
func (b *book) save(ctx context.Context, p *profile) error {
	// One waiting to agree to a new notice is dealt to nobody as it is, and
	// is open again once they do.
	if p.state == open && p.Agreed == noticeVersion() && !p.ready() {
		p.state = paused // not draft, which has no matches to get back to
	}
	next, err := seal(p.key, "body", p.body)
	if err != nil {
		return err
	}
	err = b.db.QueryRow(ctx, `update lovebird_profile set body = $3, state = case when $5 then state else $4 end where id = $1 and body = $2 and ($5 or state <> 'held') returning state`,
		[]byte(p.id), p.sealed, next, p.state, p.state == held).Scan(&p.state)
	if errors.Is(err, pgx.ErrNoRows) {
		return errMoved
	}
	if err == nil {
		p.sealed = next
	}
	return err
}

func (b *book) setState(ctx context.Context, id profileID, state string) error {
	_, err := b.db.Exec(ctx, `update lovebird_profile set state = $2 where id = $1`, []byte(id), state)
	return err
}

func (b *book) touch(ctx context.Context, id profileID, now time.Time) error {
	_, err := b.db.Exec(ctx, `update lovebird_profile set seen_on = $2 where id = $1 and seen_on < $2`, []byte(id), day(now))
	return err
}

// erase is gone for good: the profile and its key, and by cascade its
// photos, its cards both ways and the reports on it.
func (b *book) erase(ctx context.Context, id profileID) error {
	_, err := b.db.Exec(ctx, `delete from lovebird_profile where id = $1`, []byte(id))
	return err
}

// eraseAll erases user in every server.
func (b *book) eraseAll(ctx context.Context, user snowflake.ID) error {
	guilds, err := b.guilds(ctx)
	if err != nil {
		return err
	}
	var tags [][]byte
	for _, g := range guilds {
		tags = append(tags, b.tags(g, user)...)
	}
	_, err = b.db.Exec(ctx, `delete from lovebird_profile where tag = any($1)`, tags)
	return err
}

// seen is the last day a profile's owner came by.
func (b *book) seen(ctx context.Context, id profileID) (string, error) {
	var on time.Time
	err := b.db.QueryRow(ctx, `select seen_on from lovebird_profile where id = $1`, []byte(id)).Scan(&on)
	return on.Format(time.DateOnly), err
}

// pool is every profile in guild that could be dealt today.
//
// ponytail: opens every open profile in the server per deal, about 2 us
// each; keep a sealed index by preference if a server passes 10,000.
func (b *book) pool(ctx context.Context, guild snowflake.ID, now time.Time) ([]*profile, error) {
	rows, err := b.db.Query(ctx, `select `+profileCols+` from lovebird_profile where guild_id = $1 and state = 'open' and seen_on > $2`, int64(guild), day(now).AddDate(0, 0, -hideAfter))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*profile
	for rows.Next() {
		p, _, err := b.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// photo is one picture, clear and as pixel art, both JPEG or PNG bytes, and
// a key of doubts.
type photo struct {
	image, pixels []byte
	doubt         string
}

func photoSlot(kind string, i int) string { return fmt.Sprintf("%s:%d", kind, i) }

// setPhotos replaces every photo in one statement, so a failure leaves the
// old ones. A profile held or erased while they developed takes none: what
// was reported has to still be there for a moderator. New ones are
// unchecked, whatever was there before.
func (b *book) setPhotos(ctx context.Context, p *profile, photos []photo, now time.Time) error {
	slots, images, pixels, doubts := []int16{}, [][]byte{}, [][]byte{}, [][]byte{}
	for i, ph := range photos {
		slots = append(slots, int16(i))
		images = append(images, p.key.Seal(photoSlot("image", i), ph.image))
		pixels = append(pixels, p.key.Seal(photoSlot("pixels", i), ph.pixels))
		doubt, err := seal(p.key, photoSlot("doubt", i), ph.doubt)
		if err != nil {
			return err
		}
		doubts = append(doubts, doubt)
	}
	batch := make([]byte, 8)
	rand.Read(batch)
	var ok bool
	err := b.db.QueryRow(ctx, `with mine as (select id from lovebird_profile where id = $1 and state <> 'held' for update),
		gone as (delete from lovebird_photo where profile in (select id from mine) and slot >= cardinality($2::smallint[])),
		hung as (insert into lovebird_photo (profile, slot, image, pixels, doubt, batch, sent_on) select mine.id, u.*, $6, $7 from mine, unnest($2::smallint[], $3::bytea[], $4::bytea[], $5::bytea[]) u
			on conflict (profile, slot) do update set image = excluded.image, pixels = excluded.pixels, doubt = excluded.doubt, batch = excluded.batch, sent_on = excluded.sent_on, checked = false)
		select exists (select from mine)`, []byte(p.id), slots, images, pixels, doubts, batch, day(now)).Scan(&ok)
	if err == nil && !ok {
		return errMoved
	}
	return err
}

// photos is p's pictures as anyone else may see them, clear or as pixel
// art: only ones a moderator has checked. Only the kind asked for is read,
// so a clear photo is never in memory for a card that hides it.
func (b *book) photos(ctx context.Context, p *profile, clear bool) ([][]byte, error) {
	return b.hung(ctx, p, clear, `checked`)
}

// album is every picture of p's, checked or not: for p and for staff.
func (b *book) album(ctx context.Context, p *profile, clear bool) ([][]byte, error) {
	return b.hung(ctx, p, clear, `true`)
}

// hung is the pictures that are which, a condition from this file.
func (b *book) hung(ctx context.Context, p *profile, clear bool, which string) ([][]byte, error) {
	kind := "pixels"
	if clear {
		kind = "image"
	}
	rows, err := b.db.Query(ctx, `select slot, `+kind+` from lovebird_photo where profile = $1 and `+which+` order by slot`, []byte(p.id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]byte
	for rows.Next() {
		var slot int16
		var sealed []byte
		if err := rows.Scan(&slot, &sealed); err != nil {
			return nil, err
		}
		img, err := p.key.Open(photoSlot(kind, int(slot)), sealed)
		if err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

// photoCount is how many pictures a profile has, and how many of them
// nobody has checked.
func (b *book) photoCount(ctx context.Context, id profileID) (n, unchecked int, err error) {
	err = b.db.QueryRow(ctx, `select count(*), count(*) filter (where not checked) from lovebird_photo where profile = $1`, []byte(id)).Scan(&n, &unchecked)
	return n, unchecked, err
}

// unseen is a profile's pictures that nobody has checked and the batch
// they're in.
func (b *book) unseen(ctx context.Context, p *profile) (photos [][]byte, batch string, err error) {
	var raw []byte
	err = b.db.QueryRow(ctx, `select batch from lovebird_photo where profile = $1 and not checked limit 1`, []byte(p.id)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	// Swapped between the two reads, they're shown with the old batch, and
	// a decision on that is refused.
	photos, err = b.hung(ctx, p, true, `not checked`)
	return photos, hex.EncodeToString(raw), err
}

// doubts is what the automatic check made of p's unchecked pictures, in
// their order.
func (b *book) doubts(ctx context.Context, p *profile) ([]string, error) {
	rows, err := b.db.Query(ctx, `select slot, doubt from lovebird_photo where profile = $1 and not checked order by slot`, []byte(p.id))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (doubt string, err error) {
		var slot int16
		var sealed []byte
		if err := row.Scan(&slot, &sealed); err != nil {
			return "", err
		}
		err = unseal(p.key, photoSlot("doubt", int(slot)), sealed, &doubt)
		return doubt, err
	})
}

// errSwapped is a decision about pictures that aren't there any more.
var errSwapped = core.Tell("those photos changed or were dealt with while you were looking; open it again")

// approve lets everyone see the pictures in batch, and only those.
func (b *book) approve(ctx context.Context, id profileID, batch string) error {
	raw, err := hex.DecodeString(batch)
	if err != nil {
		return errOld
	}
	tag, err := b.db.Exec(ctx, `update lovebird_photo set checked = true, doubt = '' where profile = $1 and batch = $2 and not checked`, []byte(id), raw)
	if err == nil && tag.RowsAffected() == 0 {
		return errSwapped
	}
	return err
}

// refuse deletes the pictures in batch and leaves their owner why.
func (b *book) refuse(ctx context.Context, p *profile, batch, why string) error {
	raw, err := hex.DecodeString(batch)
	if err != nil {
		return errOld
	}
	return b.locked(ctx, p.id, func(b *book, _ string) error {
		tag, err := b.db.Exec(ctx, `delete from lovebird_photo where profile = $1 and batch = $2 and not checked`, []byte(p.id), raw)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errSwapped
		}
		p, err := b.byID(ctx, p.guild, p.id) // as it is now, under the lock
		if err != nil {
			return err
		}
		p.Refused++
		p.Refusal = why
		return b.save(ctx, p)
	})
}

// unchecked is the profiles in guild with pictures waiting for a
// moderator, the longest waiting first and as many as a select holds.
func (b *book) unchecked(ctx context.Context, guild snowflake.ID) ([]profileID, error) {
	rows, err := b.db.Query(ctx, `select p.id from lovebird_profile p join lovebird_photo f on f.profile = p.id and not f.checked where p.guild_id = $1 group by p.id order by min(f.sent_on), p.id limit 25`, int64(guild))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (id profileID, err error) {
		err = row.Scan(&id)
		return id, err
	})
}

func cardSlot(subject profileID) string { return "card:" + subject.String() }

// deal puts subject in viewer's deck, or leaves a card already there.
func (b *book) deal(ctx context.Context, viewer *profile, subject profileID, now time.Time) error {
	sealed, err := seal(viewer.key, cardSlot(subject), view{Guess: -1})
	if err != nil {
		return err
	}
	_, err = b.db.Exec(ctx, `insert into lovebird_card (viewer, subject, dealt_on, kept_on, body) values ($1, $2, $3, $3, $4) on conflict do nothing`, []byte(viewer.id), []byte(subject), day(now), sealed)
	return err
}

// card is a view, who it's of, the day it was dealt and the last day the
// viewer did something with it.
type card struct {
	view
	subject profileID
	on      time.Time
	kept    time.Time
	sealed  []byte
}

// cards is everything dealt to viewer, by subject.
func (b *book) cards(ctx context.Context, viewer *profile) (map[string]*card, error) {
	rows, err := b.db.Query(ctx, `select subject, dealt_on, kept_on, body from lovebird_card where viewer = $1`, []byte(viewer.id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*card{}
	for rows.Next() {
		c := &card{}
		if err := rows.Scan(&c.subject, &c.on, &c.kept, &c.sealed); err != nil {
			return nil, err
		}
		if err := unseal(viewer.key, cardSlot(c.subject), c.sealed, &c.view); err != nil {
			return nil, err
		}
		out[string(c.subject)] = c
	}
	return out, rows.Err()
}

// card is what viewer was dealt of subject, or errNone if they never were:
// the check every button on a card starts with.
func (b *book) card(ctx context.Context, viewer *profile, subject profileID) (*card, error) {
	c := &card{subject: subject}
	err := b.db.QueryRow(ctx, `select dealt_on, kept_on, body from lovebird_card where viewer = $1 and subject = $2`, []byte(viewer.id), []byte(subject)).Scan(&c.on, &c.kept, &c.sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNone
	}
	if err != nil {
		return nil, err
	}
	return c, unseal(viewer.key, cardSlot(subject), c.sealed, &c.view)
}

// judge keeps what viewer made of a card, refused if it changed meanwhile:
// a second press can't guess twice. Any verdict moves the day it's kept
// from, so a like looks no different from a pass.
func (b *book) judge(ctx context.Context, viewer *profile, c *card, now time.Time) error {
	next, err := seal(viewer.key, cardSlot(c.subject), c.view)
	if err != nil {
		return err
	}
	tag, err := b.db.Exec(ctx, `update lovebird_card set body = $4, kept_on = $5 where viewer = $1 and subject = $2 and body = $3`, []byte(viewer.id), []byte(c.subject), c.sealed, next, day(now))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errMoved
	}
	c.sealed, c.kept = next, day(now)
	return nil
}

// redeal puts a passed card back on top of viewer's deck today.
func (b *book) redeal(ctx context.Context, viewer *profile, c *card, now time.Time) error {
	c.Verdict = dealt
	if err := b.judge(ctx, viewer, c, now); err != nil {
		return err
	}
	_, err := b.db.Exec(ctx, `update lovebird_card set dealt_on = $3 where viewer = $1 and subject = $2`, []byte(viewer.id), []byte(c.subject), day(now))
	return err
}

// pair is a block's tags: the same whoever of the two asks.
func (b *book) pair(guild, a, z snowflake.ID) [][]byte {
	return b.vault.Tags("block", uint64(guild), uint64(min(a, z)), uint64(max(a, z)))
}

func (b *book) block(ctx context.Context, guild, a, z snowflake.ID, now time.Time) error {
	_, err := b.db.Exec(ctx, `insert into lovebird_block (tag, guild_id, until) values ($1, $2, $3) on conflict (tag) do update set until = excluded.until`, b.pair(guild, a, z)[0], int64(guild), day(now).AddDate(0, 0, blockLife))
	return err
}

// blocks is every block in guild, as tags to look a pair up in.
func (b *book) blocks(ctx context.Context, guild snowflake.ID) (map[string]bool, error) {
	rows, err := b.db.Query(ctx, `select tag from lovebird_block where guild_id = $1`, int64(guild))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var t []byte
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out[string(t)] = true
	}
	return out, rows.Err()
}

func (b *book) blocked(set map[string]bool, guild, a, z snowflake.ID) bool {
	if len(set) == 0 {
		return false
	}
	for _, t := range b.pair(guild, a, z) {
		if set[string(t)] {
			return true
		}
	}
	return false
}

// everywhere is the server a bar from all of them is kept under.
const everywhere snowflake.ID = 0

func (b *book) bar(ctx context.Context, guild, user snowflake.ID, until time.Time) error {
	_, err := b.db.Exec(ctx, `insert into lovebird_bar (tag, guild_id, until) values ($1, $2, $3) on conflict (tag) do update set until = greatest(lovebird_bar.until, excluded.until)`,
		b.vault.Tag("bar", uint64(guild), uint64(user)), int64(guild), day(until))
	return err
}

func (b *book) unbar(ctx context.Context, guild, user snowflake.ID) (bool, error) {
	tag, err := b.db.Exec(ctx, `delete from lovebird_bar where tag = any($1)`, append(b.vault.Tags("bar", uint64(guild), uint64(user)), b.vault.Tags("rest", uint64(guild), uint64(user))...))
	return tag.RowsAffected() > 0, err
}

func (b *book) barred(ctx context.Context, guild, user snowflake.ID, now time.Time) (bool, error) {
	var yes bool
	err := b.db.QueryRow(ctx, `select exists (select from lovebird_bar where tag = any($1) and until > $2)`,
		append(b.vault.Tags("bar", uint64(guild), uint64(user)), b.vault.Tags("bar", uint64(everywhere), uint64(user))...), day(now)).Scan(&yes)
	return yes, err
}

// rest keeps a member who erased themselves out until a day, and resting is
// that day, or zero.
func (b *book) rest(ctx context.Context, guild, user snowflake.ID, until time.Time) error {
	_, err := b.db.Exec(ctx, `insert into lovebird_bar (tag, guild_id, until) values ($1, $2, $3) on conflict (tag) do update set until = excluded.until`,
		b.vault.Tag("rest", uint64(guild), uint64(user)), int64(guild), day(until))
	return err
}

func (b *book) resting(ctx context.Context, guild, user snowflake.ID, now time.Time) (time.Time, error) {
	var until *time.Time
	err := b.db.QueryRow(ctx, `select max(until) from lovebird_bar where tag = any($1) and until > $2`, b.vault.Tags("rest", uint64(guild), uint64(user)), day(now)).Scan(&until)
	if err != nil || until == nil {
		return time.Time{}, err
	}
	return *until, nil
}

// sweep erases what has been kept long enough.
func (b *book) sweep(ctx context.Context, now time.Time) error {
	today := day(now)
	for _, q := range []struct {
		sql string
		day time.Time
	}{
		// A held profile waits for its moderator, whose own clock is the same.
		{`delete from lovebird_profile where seen_on <= $1`, today.AddDate(0, 0, -eraseAfter)},
		// Both cards of two people go together, so a match lasts its whole
		// time from the day it was made, however old the first like was.
		{`delete from lovebird_card c where kept_on <= $1 and not exists (select from lovebird_card o where o.viewer = c.subject and o.subject = c.viewer and o.kept_on > $1)`, today.AddDate(0, 0, -cardLife)},
		{`delete from lovebird_block where until <= $1`, today},
		{`delete from lovebird_bar where until <= $1`, today},
	} {
		if _, err := b.db.Exec(ctx, q.sql, q.day); err != nil {
			return err
		}
	}
	// A deleted row stays on disk until its space is given back, its sealed
	// key with it, so it's given back now rather than when Postgres likes.
	for _, t := range []string{"lovebird_profile", "lovebird_photo", "lovebird_card"} {
		if _, err := b.db.Exec(ctx, `vacuum `+t); err != nil {
			return err
		}
	}
	return nil
}

// rotate keeps every profile sealed by an older master key under the
// current one, so the old one can be thrown away.
func (b *book) rotate(ctx context.Context) (int, error) {
	all, err := b.everyone(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range all {
		if !p.stale {
			continue
		}
		if _, err := b.db.Exec(ctx, `update lovebird_profile set key = $2, tag = $3 where id = $1`, []byte(p.id), b.vault.Wrap(p.key), b.tags(p.guild, p.User)[0]); err != nil {
			return 0, err
		}
		n++
	}
	return n, nil
}

// everyone is every profile, for the sweep to check is still a member.
func (b *book) everyone(ctx context.Context) ([]*profile, error) {
	rows, err := b.db.Query(ctx, `select `+profileCols+` from lovebird_profile`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*profile
	for rows.Next() {
		p, stale, err := b.scan(rows)
		if err != nil {
			return nil, err
		}
		p.stale = stale
		out = append(out, p)
	}
	return out, rows.Err()
}

// eyeRecord is the one record the automatic check's settings are sealed as.
var eyeRecord = []byte("eye")

// eye is the automatic check as it was set, or nothing, kept again if an
// older master key sealed it.
func (b *book) eye(ctx context.Context) (s eyeSet, err error) {
	var key, sealed []byte
	err = b.db.QueryRow(ctx, `select key, body from lovebird_eye`).Scan(&key, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	k, stale, err := b.vault.Unwrap(eyeRecord, key)
	if err != nil {
		return s, err
	}
	if err := unseal(k, "body", sealed, &s); err != nil {
		return s, err
	}
	if stale {
		return s, b.saveEye(ctx, s)
	}
	return s, nil
}

// saveEye keeps s, or with no key in it forgets what was there.
func (b *book) saveEye(ctx context.Context, s eyeSet) error {
	if s.Key == "" {
		_, err := b.db.Exec(ctx, `delete from lovebird_eye`)
		return err
	}
	k, key, err := b.vault.NewKey(eyeRecord)
	if err != nil {
		return err
	}
	sealed, err := seal(k, "body", s)
	if err != nil {
		return err
	}
	_, err = b.db.Exec(ctx, `insert into lovebird_eye (key, body) values ($1, $2) on conflict (one) do update set key = excluded.key, body = excluded.body`, key, sealed)
	return err
}

func (b *book) settings(ctx context.Context) (map[snowflake.ID]settings, error) {
	rows, err := b.db.Query(ctx, `select guild_id, channel_id, mod_channel, card_id, card_channel from lovebird_guild`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[snowflake.ID]settings{}
	for rows.Next() {
		var g, c, mod, card, at int64
		if err := rows.Scan(&g, &c, &mod, &card, &at); err != nil {
			return nil, err
		}
		out[snowflake.ID(g)] = settings{channel: snowflake.ID(c), mods: snowflake.ID(mod), card: snowflake.ID(card), cardAt: snowflake.ID(at)}
	}
	return out, rows.Err()
}

func (b *book) saveSettings(ctx context.Context, guild snowflake.ID, s settings) error {
	_, err := b.db.Exec(ctx, `insert into lovebird_guild (guild_id, channel_id, mod_channel, card_id, card_channel) values ($1, $2, $3, $4, $5)
		on conflict (guild_id) do update set channel_id = $2, mod_channel = $3, card_id = $4, card_channel = $5`, int64(guild), int64(s.channel), int64(s.mods), int64(s.card), int64(s.cardAt))
	return err
}

// file keeps a report on subject, one per reporter, and holds the profile
// in the same transaction when stop is set or enough members have complained,
// so a report is never kept without what it should do. It gives how many
// have reported, the state the profile is left in and whether that's news:
// a member's first report of it, or one that hid it.
func (b *book) file(ctx context.Context, subject *profile, reporter snowflake.ID, reason, note string, stop bool, now time.Time) (n int, state string, news bool, err error) {
	sealed, err := seal(subject.key, "report", note)
	if err != nil {
		return 0, "", false, err
	}
	// Every key's tag, so someone who reported before a new master key is
	// still the same one person after it.
	tags := b.vault.Tags("reporter", uint64(subject.guild), uint64(reporter))
	err = b.locked(ctx, subject.id, func(b *book, _ string) error {
		return b.db.QueryRow(ctx, `with others as (select count(*) + 1 as n from lovebird_report where subject = $2 and reporter <> all($3::bytea[])),
		older as (delete from lovebird_report where subject = $2 and reporter = any($3::bytea[]) and reporter <> $4),
		filed as (insert into lovebird_report (guild_id, subject, reporter, reason, note, made_on) values ($1, $2, $4, $5, $6, $7)
			on conflict (subject, reporter) do update set reason = excluded.reason, note = excluded.note, made_on = excluded.made_on),
		stopped as (update lovebird_profile set state = 'held' where id = $2 and ($8 or (select n from others) >= $9) returning state)
		select n, coalesce((select state from stopped), (select state from lovebird_profile where id = $2)),
			not exists (select from lovebird_report where subject = $2 and reporter = any($3::bytea[])) or exists (select from stopped, lovebird_profile p where p.id = $2 and p.state <> 'held')
		from others`,
			int64(subject.guild), []byte(subject.id), tags, tags[0], reason, sealed, day(now), stop, holdAt).Scan(&n, &state, &news)
	})
	return n, state, news, err
}

var (
	errSettled = core.Tell("that report has been dealt with")
	errUnread  = core.Tell("another report came in since you opened this; press review again to read it first")
)

// complaint is one report, without who made it.
type complaint struct{ reason, note string }

// reports is every report on subject, newest first, and a mark that changes
// with any of them.
func (b *book) reports(ctx context.Context, subject *profile) ([]complaint, string, error) {
	rows, err := b.db.Query(ctx, `select reason, note from lovebird_report where subject = $1 order by made_on desc, id desc`, []byte(subject.id))
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []complaint
	h := sha256.New()
	for rows.Next() {
		var r complaint
		var sealed []byte
		if err := rows.Scan(&r.reason, &sealed); err != nil {
			return nil, "", err
		}
		if err := unseal(subject.key, "report", sealed, &r.note); err != nil {
			return nil, "", err
		}
		h.Write(sealed) // sealed afresh each time, so never twice the same
		out = append(out, r)
	}
	return out, base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:9]), rows.Err()
}

// wait is a profile somebody should look at.
type wait struct {
	id            profileID
	state, reason string // the reason first given
	n             int
}

func (b *book) waiting(ctx context.Context, guild snowflake.ID) ([]wait, error) {
	rows, err := b.db.Query(ctx, `select p.id, p.state, (array_agg(r.reason order by r.id))[1], count(*) from lovebird_report r join lovebird_profile p on p.id = r.subject
		where r.guild_id = $1 group by p.id, p.state order by min(r.id) limit 25`, int64(guild))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []wait
	for rows.Next() {
		var w wait
		if err := rows.Scan(&w.id, &w.state, &w.reason, &w.n); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// settle clears the reports on subject and lifts a hold, unless they aren't
// the ones seen marks any more.
func (b *book) settle(ctx context.Context, subject *profile, seen string) error {
	return b.locked(ctx, subject.id, func(b *book, state string) error {
		list, mark, err := b.reports(ctx, subject)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return errSettled
		}
		if mark != seen {
			return errUnread
		}
		if state == held {
			// They open it again themselves.
			if err := b.setState(ctx, subject.id, paused); err != nil {
				return err
			}
		}
		_, err = b.db.Exec(ctx, `delete from lovebird_report where subject = $1`, []byte(subject.id))
		return err
	})
}

// guilds is every server anything is kept about.
func (b *book) guilds(ctx context.Context) ([]snowflake.ID, error) {
	rows, err := b.db.Query(ctx, `select guild_id from (select guild_id from lovebird_profile union select guild_id from lovebird_block union select guild_id from lovebird_bar union select guild_id from lovebird_guild) g where guild_id <> $1`, int64(everywhere))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (snowflake.ID, error) {
		var g int64
		err := row.Scan(&g)
		return snowflake.ID(g), err
	})
}

func (b *book) dropGuild(ctx context.Context, guild snowflake.ID) error {
	for _, t := range []string{"profile", "block", "bar", "guild"} {
		if _, err := b.db.Exec(ctx, `delete from lovebird_`+t+` where guild_id = $1`, int64(guild)); err != nil {
			return err
		}
	}
	return nil
}

func seal(k *vault.Key, slot string, v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	// Padded with spaces, which json ignores, so a sealed value's length
	// doesn't tell a like with a note from a pass.
	const block = 2048
	raw = append(raw, bytes.Repeat([]byte{' '}, (block-len(raw)%block)%block)...)
	return k.Seal(slot, raw), nil
}

func unseal(k *vault.Key, slot string, sealed []byte, v any) error {
	raw, err := k.Open(slot, sealed)
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, v) != nil {
		return errors.New("lovebird: a sealed value isn't json")
	}
	return nil
}

// day is now's date in utc, the only precision anything is dated in.
func day(now time.Time) time.Time { return now.UTC().Truncate(24 * time.Hour) }
