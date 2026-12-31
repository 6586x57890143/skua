// Command skua is the bot. Wiring only: everything with a decision in it
// lives in a package with a test.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"net"
	"net/http"
	_ "net/http/pprof" // served only when SKUA_PPROF names a loopback address
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/disgoorg/disgo"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/6586x57890143/cygnet/link"
	"github.com/6586x57890143/cygnet/link/perms"

	"github.com/6586x57890143/skua/internal/brand"
	"github.com/6586x57890143/skua/internal/core"
	"github.com/6586x57890143/skua/internal/filter"
	"github.com/6586x57890143/skua/internal/guard"
	"github.com/6586x57890143/skua/internal/intents"
	"github.com/6586x57890143/skua/internal/modules/armada"
	"github.com/6586x57890143/skua/internal/modules/astro"
	"github.com/6586x57890143/skua/internal/modules/bird"
	"github.com/6586x57890143/skua/internal/modules/check"
	"github.com/6586x57890143/skua/internal/modules/fair"
	"github.com/6586x57890143/skua/internal/modules/fix"
	"github.com/6586x57890143/skua/internal/modules/forever"
	"github.com/6586x57890143/skua/internal/modules/games"
	"github.com/6586x57890143/skua/internal/modules/help"
	"github.com/6586x57890143/skua/internal/modules/lovebird"
	"github.com/6586x57890143/skua/internal/modules/marquee"
	"github.com/6586x57890143/skua/internal/modules/notify"
	"github.com/6586x57890143/skua/internal/modules/pace"
	"github.com/6586x57890143/skua/internal/modules/perf"
	"github.com/6586x57890143/skua/internal/modules/pp"
	"github.com/6586x57890143/skua/internal/modules/preen"
	"github.com/6586x57890143/skua/internal/modules/purge"
	"github.com/6586x57890143/skua/internal/modules/remind"
	"github.com/6586x57890143/skua/internal/modules/shoutout"
	"github.com/6586x57890143/skua/internal/modules/spam"
	"github.com/6586x57890143/skua/internal/modules/status"
	"github.com/6586x57890143/skua/internal/modules/whisper"
	"github.com/6586x57890143/skua/internal/obs"
	"github.com/6586x57890143/skua/internal/pixel"
	"github.com/6586x57890143/skua/internal/ratelimit"
	"github.com/6586x57890143/skua/internal/sanction"
	"github.com/6586x57890143/skua/internal/store"
	"github.com/6586x57890143/skua/internal/webhook"
)

// reprobe is how often skua re-reads the portal's intent toggles. A change
// exits the process cleanly and compose's restart policy brings it back
// identifying with the new set.
//
// ponytail: restart rather than swapping the gateway connection in place;
// a reconnect inside the process is the upgrade if restarts ever hurt.
const reprobe = 10 * time.Minute

// userReset is whether a user-scope 429 is waited out to its bucket's reset
// rather than its retry_after; tools/reactbench -compare policy decided it.
const userReset = true

// drainBy is how long a shutdown waits for preen's owed removals and fills,
// inside docker-compose.prod.yml's 30s stop_grace_period.
const drainBy = 25 * time.Second

var errIntentsChanged = errors.New("privileged intents changed in the Developer Portal; restarting to re-identify")

func main() {
	level := new(slog.LevelVar)
	_ = level.UnmarshalText([]byte(env("SKUA_LOG_LEVEL", "info")))
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	// For a module that logs from deep in a goroutine (preen) without a
	// logger threaded through.
	slog.SetDefault(log)

	err := run(log)
	switch {
	case errors.Is(err, errIntentsChanged):
		log.Info(err.Error())
	case err != nil:
		log.Error("skua stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	token := os.Getenv("DISCORD_BOT_TOKEN")
	if token == "" {
		return errors.New("DISCORD_BOT_TOKEN is not set")
	}
	// The break glass: one ID or several, comma separated.
	var bootstrap core.Admins
	for _, v := range strings.Split(os.Getenv("SKUA_BOOTSTRAP_ADMIN_USER_ID"), ",") {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		id, err := snowflake.Parse(v)
		if err != nil {
			return fmt.Errorf("SKUA_BOOTSTRAP_ADMIN_USER_ID: %w", err)
		}
		if !bootstrap.Has(id) {
			bootstrap = append(bootstrap, id)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := servePprof(os.Getenv("SKUA_PPROF"), log); err != nil {
		return err
	}

	var db status.Pinger
	var purgeDB purge.DB
	// Every sanction's record, for the ladder; without a database there is
	// none, and every sentence is the first.
	var record sanction.History
	// Modules a guild has turned off; without a database a restart turns
	// them all back on.
	toggles := core.NewToggles(nil, nil)
	if dsn := os.Getenv("SKUA_DATABASE_URL"); dsn != "" {
		pool, err := store.Open(ctx, dsn)
		if err != nil {
			return err
		}
		defer pool.Close()
		if err := store.Migrate(ctx, pool); err != nil {
			return err
		}
		db, purgeDB, record = pool, pool, store.Sanctions{Pool: pool}
		flipped, err := store.ModulesFlipped(ctx, pool)
		if err != nil {
			return fmt.Errorf("reading module switches: %w", err)
		}
		toggles = core.NewToggles(flipped, store.SaveModule(pool))
	}
	// pace answers cygnet over the link, so it exists before the link does,
	// and a server opts in to it.
	toggles.OptIn(pace.Name)
	toggles.OptIn(fix.Name)
	toggles.OptIn(forever.Name)
	toggles.OptIn(lovebird.Name)
	toggles.OptIn(fair.Name)
	pacer := pace.New(func(guild snowflake.ID) bool { return toggles.On(guild, pace.Name) })
	// check answers cygnet from purge's index, so purge exists before the
	// link too, and a server opts in to it.
	toggles.OptIn(check.Name)
	// astro is one real game server: off everywhere until its own guild turns it on.
	toggles.OptIn(astro.Name)
	g := guard.New()
	purger := purge.New(g, purgeDB, log, bootstrap)
	probeRest := rest.New(rest.NewClient(token))
	checker := check.New(func(guild snowflake.ID) bool { return toggles.On(guild, check.Name) }, func(ctx context.Context, guild snowflake.ID, since time.Time, users []snowflake.ID) (map[snowflake.ID]int, error) {
		return purger.Active(ctx, probeRest, guild, since, users)
	})

	// The link to cygnet, the fleet's hub, only where it is configured. It
	// runs on ctx, so a shutdown says goaway before the gateway closes.
	var fleet status.Pinger
	var manifest atomic.Pointer[link.Manifest]
	// refused tells cygnet when Discord refuses skua for want of a
	// permission, so she can grant it (perms.Watch under the REST client).
	// Without the link it's only logged.
	refused := func(m perms.Missing) {
		log.Warn("discord refused skua for want of a permission", "op", m.Op, "guild", m.Guild, "channel", m.Channel)
	}
	linked := make(chan struct{})
	var fleetLink *link.Client
	if url, tok := os.Getenv("SKUA_CYGNET_URL"), os.Getenv("SKUA_CYGNET_TOKEN"); url != "" && tok != "" {
		// What CI signed for this build, for cygnet to check at hello. A
		// bad one is dropped, not fatal: skua links unsigned, and a cygnet
		// that pins her key turns that away, which is the point.
		var attest *link.Attestation
		if v := os.Getenv("SKUA_ATTEST"); v != "" {
			if a, err := link.DecodeAttestation(v); err != nil {
				log.Warn("SKUA_ATTEST doesn't decode; linking unsigned", "err", err)
			} else {
				attest = &a
			}
		}
		c := link.New(link.Config{URL: url, Token: tok, Build: core.Revision(), Attest: attest, Log: log})
		fleetLink = c
		c.Handle("ping", func(context.Context, link.Call) (any, error) { return nil, nil })
		c.Handle(pace.Method, pacer.Answer)
		c.Handle(check.Method, checker.Answer)
		// What cygnet installs skua with. Read once the modules are resolved;
		// a call before then is refused busy, as the hub would for a full link.
		c.Handle(link.ManifestMethod, func(context.Context, link.Call) (any, error) {
			m := manifest.Load()
			if m == nil {
				return nil, link.Err(link.Busy, "starting")
			}
			return m, nil
		})
		fleet = hub{c}
		// ponytail: one call per refusal, which cygnet dedupes; a local
		// window if a loop of refusals ever crowds the link.
		refused = func(m perms.Missing) {
			go func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if err := c.Call(ctx, perms.MissingMethod, m, nil); err != nil {
					log.Warn("telling cygnet about a refusal", "op", m.Op, "err", err)
				}
			}()
		}
		go func() { _ = c.Run(ctx); close(linked) }()
	} else {
		close(linked)
	}

	// Ask the portal what is granted before choosing what to identify with.
	app, err := probeRest.GetCurrentApplication()
	if err != nil {
		return fmt.Errorf("reading application flags: %w", err)
	}
	granted := intents.Granted(app.Flags)

	var client *bot.Client
	var probe status.Probe
	// Read by help once the guide is asked for, by which point both are set.
	var router *core.Router
	var running []core.Module
	// One guard for every writer: its breaker is per guild across modules.
	// One poster too: whisper and bird share each channel's webhook.
	hooks := webhook.New(g)
	// preen asks whisper who wrote a whisper, so its writer gets the flock.
	whispers := whisper.New(g, hooks, filter.Default())
	// A whisper in another language is put into English by the bird that
	// translates the server's members, where it does.
	if fleetLink != nil {
		whispers.Translate = func(ctx context.Context, req whisper.TranslateRequest) (whisper.TranslateReply, error) {
			var out whisper.TranslateReply
			err := fleetLink.Call(ctx, whisper.TranslateMethod, req, &out)
			return out, err
		}
	}
	// Shutdown waits on preen, so a self-react's removal is never lost to a
	// deploy.
	preener := preen.New(g, obs.Default, whispers)
	// Every moving screen's draw shows on /perf as screens.
	pixel.Timed = func(d time.Duration) { obs.Default.Add("screens", obs.Run, d) }
	// spam sanctions through bird, so bird exists first.
	birds := bird.New(g, hooks, filter.Default(), os.Getenv("SKUA_XENO_CANTO_KEY"))
	all := []core.Module{
		status.New(func() status.Probe { return probe }, db, fleet, func() time.Duration {
			if client == nil || client.Gateway == nil {
				return 0
			}
			return client.Gateway.Latency()
		}),
		whispers,
		birds,
		purger,
		preener,
		perf.New(obs.Default),
		pacer,
		checker,
		help.New(func() []core.Module { return running }, func(i discord.Interaction) bool { return router.Admin(i) }, toggles),
	}
	// Embed metadata settings are optional; a bad endpoint only stops fix.
	var fixAPI *fix.API
	if api, err := fix.NewAPI(fix.FromEnv()); err != nil {
		log.Error("fix is off: its metadata endpoints are invalid", "err", err)
	} else {
		fixAPI = api
		fixer := fix.New(ctx, g, api, log)
		// Kept-preview counts outlive restarts with a database; a read error
		// only costs the old counts.
		if err := fixer.Keep(ctx, purgeDB); err != nil {
			log.Error("fix: kept previews not loaded", "err", err)
		}
		all = append(all, fixer)
	}
	// The Armada bridge runs only where it is configured. Its mappings share
	// the purge pool: nil without a database, and then they live in memory.
	if cfg := armada.FromEnv(); cfg.Configured() {
		bridge, err := armada.New(log, g, hooks, filter.Default(), purgeDB, cfg)
		if err != nil {
			return err
		}
		bridge.Admin = func(i discord.Interaction) bool { return router.Admin(i) }
		all = append(all, bridge)
	}

	// spam watches the channels each server picks and turns whoever floods
	// one into a bird. Its scope shares the purge pool; if it can't be read,
	// skua runs without spam rather than without a scope.
	if spammer, err := spam.New(ctx, log, g, purgeDB, record, func(id snowflake.ID) (snowflake.ID, bool) {
		guild, ok := client.Caches.Guild(id)
		return guild.OwnerID, ok
	}, bootstrap, birds.Sanction()); err != nil {
		log.Error("spam is off: it couldn't start", "err", err)
	} else {
		spammer.Admin = func(i discord.Interaction) bool { return router.Admin(i) }
		all = append(all, spammer)
	}

	// notify keeps its follows in the purge pool too, or in memory without
	// one. It is optional: if it can't start, skua runs without it.
	notifier, err := notify.New(ctx, log, g, purgeDB, notify.FromEnv(), func(i discord.Interaction) bool { return router.Admin(i) })
	if err != nil {
		log.Error("notify is off: it couldn't start", "err", err)
	} else {
		all = append(all, notifier)
	}
	// forever reads Blizzard's armory with skua's battle.net app, so it runs
	// only with one; its ladder lives in the purge pool, or in memory.
	var ladder *forever.Module
	if cfg := forever.FromEnv(); cfg.Configured() {
		if fv, err := forever.New(ctx, log, g, purgeDB, cfg, func(i discord.Interaction) bool { return router.Admin(i) }); err != nil {
			log.Error("forever is off: it couldn't start", "err", err)
		} else {
			ladder = fv
			all = append(all, fv)
		}
	}
	// games keeps what was played in the purge pool, or in memory without
	// one; it writes behind on its own loop, drained at shutdown.
	var player *games.Module
	if gm, err := games.New(ctx, log, g, purgeDB); err != nil {
		log.Error("games is off: it couldn't load", "err", err)
	} else {
		gm.Admin = func(i discord.Interaction) bool { return router.Admin(i) }
		player = gm
		all = append(all, gm)
	}
	// Its last write waits for the gateway to close, so no count lands
	// after it.
	playCtx, stopPlaying := context.WithCancel(context.WithoutCancel(ctx))
	playing := make(chan struct{})
	// Any way out writes what was played first; the database closes after.
	defer func() { stopPlaying(); <-playing }()
	go func() {
		defer close(playing)
		if player != nil {
			player.Run(playCtx)
		}
	}()
	// shoutout reads x through fix's client and keeps its turns in the
	// database, so it runs only with both.
	if purgeDB != nil && fixAPI != nil {
		if so, err := shoutout.New(ctx, log, g, purgeDB, fixAPI); err != nil {
			log.Error("shoutout is off: it couldn't load", "err", err)
		} else {
			so.Admin = func(i discord.Interaction) bool { return router.Admin(i) }
			all = append(all, so)
		}
	}
	// remind keeps every reminder in the database, so it runs only with one.
	if purgeDB != nil {
		all = append(all, remind.New(log, g, purgeDB, func(i discord.Interaction) bool { return router.Admin(i) }))
	}
	// astro watches one astroneer server through its console and answers in
	// the one guild it belongs to; without a console it isn't offered.
	if cfg := astro.FromEnv(); cfg.Configured() {
		all = append(all, astro.New(cfg, astro.Console{Addr: cfg.Console, Password: cfg.Password}, g, log))
	}
	// lovebird keeps people's profiles sealed in the database, so it runs
	// only with one, its own keys and somebody named to answer for it.
	var love *lovebird.Module
	if cfg := lovebird.FromEnv(); purgeDB != nil && cfg.Configured() {
		if lb, err := lovebird.New(ctx, log, g, purgeDB, cfg); err != nil {
			log.Error("lovebird is off: it couldn't start", "err", err)
		} else {
			lb.Admin = func(i discord.Interaction) bool { return router.Admin(i) }
			lb.Keeper = bootstrap.Has
			love = lb
			all = append(all, lb, lb.Privacy())
		}
	}
	// marquee keeps its nights in the database and its films come from
	// TMDB, so it runs only with both; without a key it isn't offered.
	if purgeDB != nil {
		if key := os.Getenv("SKUA_TMDB_KEY"); key == "" {
			log.Warn("marquee is off: SKUA_TMDB_KEY is unset")
		} else if mq, err := marquee.New(ctx, log, g, purgeDB, key); err != nil {
			log.Error("marquee is off: it couldn't load", "err", err)
		} else {
			mq.Admin = func(i discord.Interaction) bool { return router.Admin(i) }
			all = append(all, mq)
		}
	}
	// fair deals its teams from who /pp's ledger has been about, so it
	// needs the database too, and pays out of /pp's contest fund.
	var fairs *fair.Module
	if purgeDB != nil {
		if fr, err := fair.New(ctx, log, g, purgeDB, func(ctx context.Context, guild snowflake.ID) (map[snowflake.ID]int, error) {
			return pp.Regulars(ctx, purgeDB, guild, time.Now())
		}); err != nil {
			log.Error("fair is off: it couldn't load", "err", err)
		} else {
			fr.Admin = func(i discord.Interaction) bool { return router.Admin(i) }
			fr.Portraits = func(bird string) image.Image {
				for _, c := range pp.Classes {
					if c.Bird == bird {
						return pp.Portrait(c)
					}
				}
				return nil
			}
			fr.Operators = bootstrap.Has
			fairs = fr
			all = append(all, fr)
		}
	}
	// /pp keeps every member's standing in the database, so it runs only
	// with one. Its daily pools are seeded from the token, a secret skua
	// already holds, so a member can't work out their cap from the source.
	var pot *pp.Module
	if purgeDB != nil {
		sum := sha256.Sum256([]byte("pp:" + token))
		pot, err = pp.New(ctx, log, purgeDB, binary.BigEndian.Uint64(sum[:8]), func(g snowflake.ID) (snowflake.ID, string) {
			guild, ok := client.Caches.Guild(g)
			if !ok {
				return 0, ""
			}
			var afk snowflake.ID
			if guild.AfkChannelID != nil {
				afk = *guild.AfkChannelID
			}
			var vanity string
			if guild.VanityURLCode != nil {
				vanity = *guild.VanityURLCode
			}
			return afk, vanity
		})
		if err != nil {
			log.Error("pp is off: it couldn't load", "err", err)
		} else {
			pot.Admin = func(i discord.Interaction) bool { return router.Admin(i) }
			pot.Guard = g
			// The fair pays out of the contest fund only while pp runs.
			if fairs != nil {
				fairs.Pay = func(ctx context.Context, guild snowflake.ID, edition int64, night, left int, shares []fair.Share) ([]fair.Paid, bool, error) {
					in := make([]pp.FairShare, len(shares))
					for i, sh := range shares {
						in[i] = pp.FairShare{User: sh.User, Weight: sh.Weight}
					}
					got, done, err := pot.PayFair(ctx, guild, edition, night, left, in)
					out := make([]fair.Paid, len(got))
					for i, p := range got {
						out[i] = fair.Paid{User: p.User, PP: p.PP}
					}
					return out, done, err
				}
				fairs.Feat = func(ctx context.Context, guild, user snowflake.ID, crown fair.Crown, role snowflake.ID, until time.Time) error {
					key := map[fair.Crown]string{
						fair.MischiefKing: pp.FeatMischiefKing, fair.MischiefQueen: pp.FeatMischiefQueen,
						fair.WinterGod: pp.FeatWinterGod, fair.WinterGoddess: pp.FeatWinterGoddess,
					}[crown]
					return pot.Feat(ctx, guild, user, key, role, until)
				}
				fairs.Match = func(ctx context.Context, guild snowflake.ID, edition int64, shares []fair.Share) ([]fair.Paid, bool, error) {
					in := make([]pp.FairShare, len(shares))
					for i, sh := range shares {
						in[i] = pp.FairShare{User: sh.User, Weight: sh.Weight}
					}
					got, done, err := pot.MatchFair(ctx, guild, edition, in)
					out := make([]fair.Paid, len(got))
					for i, p := range got {
						out[i] = fair.Paid{User: p.User, PP: p.PP}
					}
					return out, done, err
				}
			}
			// A redeemed beta key asks merlin for the beta role over the link;
			// merlin decides whether skua may ask for it.
			if fleetLink != nil {
				pot.Grant = func(ctx context.Context, guild, user, role snowflake.ID) error {
					return fleetLink.Call(ctx, pp.GrantMethod, pp.GrantRequest{Guild: guild.String(), User: user.String(), Role: role.String()}, nil)
				}
			}
			all = append(all, pot)
		}
	}
	// Pushes from twitch, kick and youtube, which reach skua through the
	// tunnel, plus signed fix media on the same configured listener.
	if (notifier != nil && notifier.Pushing()) || (fixAPI != nil && fixAPI.ServesMedia()) || (ladder != nil && ladder.Linking()) {
		mux := http.NewServeMux()
		if ladder != nil && ladder.Linking() {
			mux.Handle("/forever/", ladder.Hooks())
		}
		if fixAPI != nil && fixAPI.ServesMedia() {
			mux.Handle("/fix/media/", fixAPI.MediaHandler())
		}
		if notifier != nil && notifier.Pushing() {
			mux.Handle("/", notifier.Hooks())
		}
		hooks := &http.Server{Addr: env("SKUA_HOOKS_ADDR", ":8080"), Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second}
		go func() {
			log.Info("hooks listening", "addr", hooks.Addr)
			if err := hooks.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				log.Error("hooks stopped", "err", err)
			}
		}()
		defer func() { _ = hooks.Shutdown(context.Background()) }()
	}

	wants := make(map[string]intents.Want, len(all))
	for _, m := range all {
		wants[m.Name()] = m.Want()
	}
	identify, skipped := intents.Resolve(wants, granted)
	probe = status.Probe{Granted: granted, Identified: identify, Skipped: skipped}
	for _, name := range skipped {
		log.Warn("module skipped: a required intent is not granted", "module", name)
	}

	router = core.NewRouter(bootstrap, func(g snowflake.ID) (snowflake.ID, bool) {
		guild, ok := client.Caches.Guild(g)
		return guild.OwnerID, ok
	}, log)
	router.Gate(toggles)
	// Gateway events reach the running modules that listen for them.
	var listeners []bot.EventListener
	for _, m := range all {
		if slices.Contains(skipped, m.Name()) {
			continue
		}
		if err := router.Add(m); err != nil {
			return err
		}
		running = append(running, m)
		if gm, ok := m.(core.Gated); ok {
			name := m.Name()
			gm.Gate(func(guild snowflake.ID) bool { return toggles.On(guild, name) })
		}
		if l, ok := m.(bot.EventListener); ok {
			listeners = append(listeners, toggles.Listen(m.Name(), obs.Listen(obs.Default, m.Name(), l)))
		}
	}
	// Icons go up once as application emoji, so no reply re-uploads one.
	// Off the boot path: until it finishes, or if it fails, they go as
	// attachments, as before.
	go func() {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := brand.Sync(ctx, probeRest, app.ID, g); err != nil {
			log.Warn("syncing emoji; the icons missing go as attachments", "err", err)
		}
	}()
	// The install link asks for what the running modules declare, so it
	// follows every module added, removed or skipped. A failure only leaves
	// the link stale, which is no reason not to boot.
	install := core.Install(running)
	man := core.Manifest(running, identify)
	// What every module asks for, granted or not: the difference is what
	// cygnet's fleet card says waits on the portal.
	var want gateway.Intents
	for _, w := range wants {
		want |= w.Required | w.Optional
	}
	man.Wants = uint64(want)
	// Which app skua is, so cygnet can build her install link and find her
	// in a server.
	man.App = app.ID.String()
	// The verbs skua answers on the link besides manifest, as registered above.
	man.Serves = []string{"ping", pace.Method, check.Method}
	manifest.Store(&man)
	if wrote, err := core.SyncInstall(probeRest, app, install); err != nil {
		log.Warn("updating the install settings", "err", err)
	} else if wrote {
		log.Info("install settings updated", "permissions", install.Permissions)
	}

	register := func(c *bot.Client, guild snowflake.ID) {
		if _, err := c.Rest.SetGuildCommands(c.ApplicationID, guild, router.CreatesFor(guild)); err != nil {
			log.Warn("registering commands", "guild", guild, "err", err)
		}
	}
	// A module turned off or on leaves or joins the guild's command list,
	// within the guild's command budget. Over budget, it tries again once
	// the budget has room: dispatch refuses an off module meanwhile, but a
	// module turned back on would otherwise stay missing from the menu.
	var resync func(snowflake.ID)
	resync = core.Coalesce(func(guild snowflake.ID) {
		if err := g.Allow(guild, guard.CommandSync); err != nil {
			time.AfterFunc(guard.Step(guard.CommandSync), func() { resync(guild) })
			return
		}
		_, err := client.Rest.SetGuildCommands(client.ApplicationID, guild, router.CreatesFor(guild))
		g.Report(guild, err != nil)
		if err != nil {
			log.Warn("re-registering commands after a switch", "guild", guild, "err", err)
		}
	})
	toggles.OnChange = resync

	client, err = disgo.New(token,
		bot.WithLogger(log),
		bot.WithRestConfigOpts(core.Quiet()),
		// Every REST call's rate limit wait and round trip, for /perf, and a
		// route's 429 waited out to the millisecond rather than the second.
		bot.WithRestClientConfigOpts(
			rest.WithRateLimiter(obs.Limiter(ratelimit.Precise(rest.NewRateLimiter(rest.WithRateLimiterLogger(log)), userReset), obs.Default)),
			rest.WithHTTPClient(&http.Client{Timeout: 20 * time.Second, Transport: guard.Brake(perms.Watch(nil, refused), func(n int) {
				log.Error("discord: braked, too many refused requests; holding off so the ip isn't banned", "count", n)
			})}),
		),
		bot.WithGatewayConfigOpts(
			gateway.WithIntents(identify),
			// pp reads GUILD_CREATE's members, voice states and presences raw.
			gateway.WithEnableRawEvents(true),
			gateway.WithPresenceOpts(gateway.WithCustomActivity(brand.StatusAt(0))),
		),
		// Only the guild cache is read (owner lookup); everything else off.
		bot.WithCacheConfigOpts(cache.WithCaches(cache.FlagGuilds)),
		bot.WithEventListenerFunc(router.OnCommand),
		bot.WithEventListenerFunc(router.OnModal),
		bot.WithEventListenerFunc(router.OnComponent),
		bot.WithEventListeners(listeners...),
		bot.WithEventListenerFunc(func(e *events.GuildReady) { register(e.Client(), e.GuildID) }),
		bot.WithEventListenerFunc(func(e *events.GuildJoin) { register(e.Client(), e.GuildID) }),
	)
	if err != nil {
		return err
	}
	defer client.Close(context.Background())

	if err := client.OpenGateway(ctx); err != nil {
		return fmt.Errorf("opening gateway: %w", err)
	}
	log.Info("skua is up", "modules", len(all)-len(skipped), "intents", identify)

	line := 0
	tick := time.NewTicker(reprobe)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			// No new events, then the self-reacts already taken are answered
			// before the REST client closes (docker-compose.prod.yml gives 30s).
			<-linked
			client.Gateway.Close(context.Background())
			// Beside the rest, so it adds nothing to the wait.
			loved := make(chan struct{})
			go func() {
				defer close(loved)
				if love != nil && !love.Shut(5*time.Second) {
					log.Warn("shutting down with lovebird work unfinished")
				}
			}()
			if !preener.Drain(drainBy) {
				log.Warn("shutting down with preen work still owed")
			}
			if player != nil && !player.Wait(5*time.Second) {
				log.Warn("shutting down with game reactions still owed")
			}
			stopPlaying()
			<-playing
			if pot != nil {
				shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				pot.Shut(shut)
				cancel()
				pot.Save()
			}
			<-loved
			return nil
		case <-tick.C:
			// The status line rides the re-probe tick: no loop of its own.
			line++
			if err := client.SetPresence(ctx, gateway.WithCustomActivity(brand.StatusAt(line))); err != nil {
				log.Warn("setting the status line", "err", err)
			}
			app, err := probeRest.GetCurrentApplication()
			if err != nil {
				log.Warn("re-probing intents", "err", err)
				continue
			}
			if intents.Granted(app.Flags) != granted {
				return errIntentsChanged
			}
		}
	}
}

// servePprof refuses anything but a loopback address: a profiler on a
// public port is a heap dump for whoever asks.
func servePprof(addr string, log *slog.Logger) error {
	if addr == "" {
		return nil
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("SKUA_PPROF: %w", err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("SKUA_PPROF must be a loopback address, got %q", addr)
	}
	// The flight recorder rides the same loopback port: the last seconds of
	// execution trace, for go tool trace, with a region per module.
	flight, err := obs.Flight()
	if err != nil {
		return fmt.Errorf("SKUA_PPROF: flight recorder: %w", err)
	}
	http.Handle("/debug/skua/flight", flight)
	go func() {
		log.Info("pprof listening", "addr", addr, "flight", "/debug/skua/flight")
		log.Warn("pprof stopped", "err", http.ListenAndServe(addr, nil)) //nolint:gosec // loopback only, checked above
	}()
	return nil
}

// hub is cygnet as /status pings it: a round trip through the hub.
type hub struct{ *link.Client }

func (h hub) Ping(ctx context.Context) error { return h.Call(ctx, "cygnet.ping", nil, nil) }

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
