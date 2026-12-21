# CLAUDE.md

## What this is

`skua` is a minimal, fast Discord bot in Go (disgo, pgx v5) and a test bed for
Discord experiments. Read [`SPEC.md`](./SPEC.md) first. It is
one page and lists the principles and the experiments. Anything a person sees (replies,
embeds, command descriptions, the setup CLI, the art) follows [`UX.md`](./UX.md) and the shared
[`DESIGN.md`](./DESIGN.md) it defers to: all lowercase, errors as `core.Tell`, facts as
a code block grid (`core.Readout`), art on an exact pixel grid.

- `cmd/skua/main.go`: wiring only.
- `internal/core`: `Module` interface and the command `Router`. A tier is mandatory, and
  an unset one fails boot.
- `internal/intents`: portal flags → granted intents → what to identify with.
- `internal/flood`: tells a member flooding a channel from one talking fast, one decaying
  score each, no Discord payload in it, so merlin can carry it too.
- `internal/sanction`: what happens to who a module catches: a doubling `Ladder`, the
  `History` it reads, and `Judge`, which records first and tries each `Sanction` in turn.
  A new punishment (timeout, jail, ban) is a `Sanction`, never a change to a detector.
- `internal/guard`: per-guild per-op GCRA caps plus a breaker. Route new Discord writes
  through `Allow`/`Report`.
- `internal/brand`: palette, mood icons and skua's application emoji. The mood comes from
  the embed colour. `brand.Sync` uploads any missing emoji in the background at boot;
  once it has, icons are served from Discord's CDN and nothing is attached. Always send
  the files `brand.Embed` returns with its embed: empty once synced, the icon until then.
  `voice.go`
  is her status line, rotated on the re-probe tick; `voice_test` holds every line to the
  shared bird voice (lowercase, no oxford commas or generated-text punctuation).
- `internal/vault`: encryption at rest for what members trust skua with: a key per record
  under a master key the database never holds. `lovebird` is the one module that keeps
  personal data. Before touching it read `docs/lovebird.md`: nothing a member told it is
  logged, cached or put in a custom ID, no photo reaches another member unchecked
  (`book.photos`, never `book.album`), and a change to what it keeps or why raises
  `noticeVersion`, which asks everyone for consent again.
- `internal/modules/*`: features. `status` is the reference module.
- `internal/roles`: whether a self-pick role is safe to hand out (no permissions, below
  skua, no channel overwrites). notify's ping me and forever's role both ask it.
- `game/`: the bird game library, its own Go module
  (`github.com/6586x57890143/skua/game`, tagged `game/vX.Y.Z`) so every bird imports it.
  Stdlib only, no Discord and no store in it: per-key state (`Table`), a write-behind
  (`Dirty`), a sha256 chain (`Link`), ranks, seasons, levels and combos. The engines are
  packages in it: `count` (counting), `scramble` (words, or any `Puzzle`) and `wheel` (from peregrine),
  `mental` (arithmetic problems), `quickdraw` (a reaction duel) and
  `party` (fuse, dive, flash and closest behind one `Host`: a round gives a `Frame` at a
  time and its clock starts when the caller says it was shown). skua builds against the tree through a `replace`; other
  birds require a tag, so tag `game/vX.Y.Z` after a change they need merges. CI tests it
  in its own job, since `./...` from the root does not reach a nested module. Skua's
  games live in `internal/modules/games` on it; a new game is a package beside `count`,
  never a new module.
- `internal/concord`: the slice of Armada's Concord protocol the `armada` bridge needs,
  ported from armada-discord-bridge's concord-core. `testdata/upstream.json` is made by
  upstream's own TypeScript; regenerate it rather than edit it. Changing what the fold
  admits makes skua disagree with Armada about who is banned, so don't.
- `tools/sprites`: all the art. The avatar is drawn: `art/source/skua_avatar_source.png`
  is the original, and the generator lifts the bird out, recolours it into the palette
  (feathers to the umber ramp, neutral greys to slate) and resamples it by majority
  onto a 128-cell grid. The profile picture is that bird over a flat field and a halo
  disc centred on the grid (8px cells, 1024); every mood icon is the bird centred at
  2px cells (256) with its badge. It also writes 128px application emoji into
  `internal/brand/emoji`: the moods (the bird at 1px cells with its badge), the avatar
  and a tile per module whose glyph comes from pixelarticons (MIT,
  `art/LICENSE-pixelarticons`), kept as text grids in `tools/sprites/icons.go`, and
  `/pp`'s item icons (`pp_<name>`, 8px a cell) from the 16 cell multi-ink grids in
  `internal/pixel/icons.go` that `/pp`'s screens draw, so a button and a screen match. An
  emoji's name carries its PNG's hash, so only a redrawn one is uploaded again. The
  banner is computed from shapes, banded light and a fixed hash. Style: high resolution pixel art, flat fields, cool grey frame, the bird
  the only warmth. Every PNG is written indexed at best compression, and
  `internal/brand` fails if an embedded icon reaches 10 KB or leaves its 2px grid. Edit
  the source or the generator and rerun it; don't edit the output PNGs.
- `LORE.md`: `/pp`'s world, the bible every story in it (class lore, shop items, quests,
  places) draws from. New lore is written there first, and the owner reads it before it
  ships.
- `internal/modules/pp/title.png`: `/pp`'s title art, "melting pot" in a blackletter (UnifrakturMaguntia, OFL; only the picture ships) over a rust cauldron. Finished art, like the portraits.
- `internal/modules/pp/figures`: full-art figures, twice a portrait (64x96), so a face gets
  about the pixels a portrait gives it, for the characters who stand on a screen whole,
  the purser first. Finished art like the
  portraits: replace a file whole.
- `internal/modules/pp/portraits`: `/pp`'s class portraits, embedded and shown on the status screen, one per bird, 32x48, indexed at 16 colours on black in
  the style of Tactics Ogre. They are finished art, not generated: the head is
  rotoscoped from a photo and the owner paints the rest, so replace a file whole rather
  than editing its pixels.

Adding a module: implement `core.Module`, declare its intents honestly in `Want`
(Required vs Optional) and its channel permissions in `Perms` (only what skua does as
itself; interaction replies need none), give it a `/help` page with `Help()` (field-notes
voice: lowercase, third person "she", dry), give it an icon (a glyph in
`tools/sprites/icons.go`, then rerun the generator; `internal/brand` fails without one),
and append it to `all` in `main.go`. A module
with live state (connections, counts, failures) implements `core.Reporter`: its report
shows on its `/help` page to that server's admins, so keep it to that server, build it
from what the module already holds, and use `core.Readout`/`core.Duration`. skua writes
the union of the running modules' `Perms` into the app's install settings at boot, which
is what https://skua.lol asks a server for. It ships with handler
tests: `internal/core/coretest` builds the interaction and records replies, and a test
that needs REST sets `e.Client().Rest` to a fake embedding `rest.Rest`. CI fails any
`internal/` package under 85% coverage. If it needs a table, add
the migration runner in `internal/store` along with the first migration.

## Commands

```sh
go build ./... && go vet ./...
golangci-lint run
scripts/coverage.sh                    # tests + 85% floor per internal/ package (CI runs -race as its own job)
scripts/prose.sh                       # CI's punctuation check
govulncheck ./...
go run ./tools/sprites                 # regenerate internal/brand/assets and emoji
go test ./internal/guard -bench . -run x
go test ./internal/obs -bench . -run x       # what a /perf sample costs
go run ./tools/reactbench                    # live: see "Live benchmarks"
curl -o skua.trace localhost:6060/debug/skua/flight && go tool trace skua.trace   # with SKUA_PPROF=localhost:6060

cp .env.example .env && docker compose up --build   # local bot + Postgres
go run ./cmd/skua                                   # native, DB optional
go run ./tools/setup                                # go live / rotate the token: .env, profile, deploy
(cd web && wrangler deploy)                         # skua.lol invite redirect; only when web/ changes
scripts/deploy.sh                                   # manual path: commit first; deploys HEAD via foundry-deploy
```

## Live benchmarks

A performance claim about Discord is measured live, never assumed. There is a test bot
for it, `flightless.skua`, separate from skua so a run never shares skua's rate limit
buckets, in a test channel. Its token and the channel are in
`C:\files\sdb\active\skua.worktrees\bench.env`, outside every checkout so no commit or
worktree removal takes them. Never print the token, and never put it in `.env.example`.

```sh
set -a; . ../bench.env; set +a       # from inside a worktree
go run ./tools/reactbench -trials 5  # every preen.Strategies entry, interleaved
go run ./tools/reactbench -compare policy -trials 6   # serial under each 429 wait policy
go run ./tools/countbench -channels 111,222 -for 10m  # watch-only: each bot's reaction to a person's count
```

The 429 wait policy is `userReset` in `cmd/skua/main.go` (see `internal/ratelimit`): a
user-scope 429 waits its bucket's reset rather than the body's `retry_after`. It was
measured faster with no more 429s; re-measure with `-compare policy` before changing it.
Let the channel rest a minute or two between runs: a sustained run brings in a shared
limit that slows every method alike and hides the difference.

The loop: add an idea as an entry in `preen.Strategies` (or a new tool beside
`tools/reactbench` for another route), run it, and only move it first, the one preen
uses, if it beats the current first by more than run-to-run noise over at least five
trials. Record the numbers in SPEC.md's experiments. `/perf` shows the same split in
production (wait is the rate limit, http the round trip).

Stay inside Discord's invalid request limit: 10,000 401, 403 and 429 answers per 10
minutes per IP, past which Cloudflare bans the IP and every bot on it. Honour every
wait Discord gives, never retry a 401 or 403, stop on any global or shared 429, and cap
429s per run (`reactbench` stops at 300). A path that sends ahead of Discord's headers
was tried and drew 20 429s in one fill, so it is not worth trying again.

Screens are stubbed in `pp`'s tests (`pixel.Draft`, set in `TestMain`): a
real one costs seconds under `-race`. A test that looks at its picture calls
`realScreens(t)`, which also runs it in parallel with the others that do.

## GitHub and deploy

Public repo `6586x57890143/skua`. `main` takes changes only through PRs, squash merged,
and the PR title becomes the commit, so it should read like one (`feat(guard): ...`).
One change per PR. Branches are deleted on merge.

CI (`.github/workflows/ci.yml`) runs on every PR and every push to `main`: vet, lint,
a per-package coverage floor, race tests split over four jobs beside it (`scripts/race.sh`, on PRs only), govulncheck, gitleaks, the prose check
(`scripts/prose.sh`: no em dashes, ellipsis characters or curly quotes anywhere), and
a Docker build for the deploy host's platform (`VPS_PLATFORM`, written by
`tools/setup`; arm64 by default). Those are the required checks, and they are strict:
a PR must be up to date with `main` to merge. On `main` it then pushes
`ghcr.io/6586x57890143/skua:<sha>` and deploys to the host as `VPS_USER` into `VPS_DIR`
(repository variables, defaulting to foundry's `deploy` and `/home/deploy/skua`; `tools/setup`
writes them), using the `VPS_HOST`/`VPS_SSH_KEY` repository secrets. The deploy only runs while the repository variable `DEPLOY_ENABLED` is
`true`; otherwise it skips green with a notice.

The deploy job signs each build for cygnet with the `BIRD_RELEASE_KEY` secret
(cygnet's `link/cmd/attest`: the bird, commit and image digest). skua shows the
signature as `SKUA_ATTEST` when she links, so a cygnet that pins skua's public key in
`CYGNET_BIRD_KEYS` lets in only builds from this repository's `main`. The signature is
kept beside its tag in `deployed-tag.env`, so a rollback carries its own.

Rollback, and the manual path, are in `docker-compose.prod.yml` and `scripts/deploy.sh`.

## Working in parallel

Several agents work on skua at once. The rules that keep them out of each other's way:

- **Never work in the main checkout** (`C:\files\sdb\active\skua`). It stays on a clean
  `main` for reading and reviewing. `.claude/settings.json` denies file edits there.
  Each branch gets its own worktree in `C:\files\sdb\active\skua.worktrees\<name>`:
  `git worktree add -b <branch> ../skua.worktrees/<name> origin/main`. Not a session
  scratchpad, which other sessions can't see and which gets wiped. Not `EnterWorktree`,
  which nests worktrees inside the main checkout. After the merge, run
  `git worktree remove` and delete the local branch.
- **Claim work with a draft PR** as soon as the branch has a commit. `gh pr list` is the
  record of who is doing what. Check it before you start, and don't take on a change
  another open PR already touches.
- **`main` moves under you.** Rebase on `origin/main` before asking for review, and again
  whenever the PR falls behind (`gh pr update-branch`, or rebase and force-push your
  own branch). Before changing a shared contract (`core`, `guard`, `brand`), grep its
  callers on current `main`, not on your branch's base.
- **Shared files:** in `all` (`main.go`), `SPEC.md` and `HANDOFF.md`, edit only your own
  line or row. On a conflict in generated PNGs, don't pick a side: rerun
  `go run ./tools/sprites` on the rebased branch.
- **One bot per token.** Two processes on the same `DISCORD_BOT_TOKEN` both receive every
  interaction and race to answer it. Tests need no token. Run a live bot only when you
  have checked that no other session is running one. Give each local Postgres its own
  port with `SKUA_PG_PORT` in that worktree's `.env`.
- Stage paths explicitly, never `git add -A`. Auto-merge only after review.
