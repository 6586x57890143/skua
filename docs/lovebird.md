# lovebird: what it keeps and how to run it

lovebird is the one module that holds people's personal data: photos, an age, and
answers that can say something about somebody's orientation, which GDPR article 9
protects more than the rest. This page is for whoever runs skua. Members read the
notice inside `/lovebird` (`notice` in `screens.go`).

None of this is legal advice, and code alone doesn't make a service compliant. The list
at the end is what only a person can do.

## What is kept

| What | Where | Until |
|---|---|---|
| discord id, name, age, gender, who they'd like to meet, answers, eggs, the consent given and when | `lovebird_profile.body`, sealed | they erase it, leave, or stay away 90 days |
| photos, clear and as pixel art | `lovebird_photo`, sealed | the same |
| what they made of each card: guess, like, pass, note | `lovebird_card.body`, sealed, every one the same size | 60 days after the last thing either of the two did with the other's card |
| that two members must not meet | `lovebird_block`, one keyed hash of the pair | 2 years |
| that a member may not join | `lovebird_bar`, a keyed hash | its term: until about 18 for someone who gives a younger age, 2 years when a moderator removes them, 90 days for erasing while held, a week before joining again for anyone who had been dealt people |
| a report's reason, and its note sealed | `lovebird_report` | it's dealt with, or the profile goes |

In the clear the tables hold the server's id, random profile ids, which random id was
dealt which, a profile's state, a report's reason and days (never times). Discord ids are
only ever sealed or hashed.

The logs never hold a member's words, photos or photo links. They do hold a moderator's
id when they open, clear or act on a report, and random profile ids. disgo logs whole
request bodies at debug level, so lovebird refuses to start with `SKUA_LOG_LEVEL=debug`.

## How it is sealed

`internal/vault`. Each profile has a random 256 bit key that seals everything in it with
AES-256-GCM, bound to the profile and the slot, so a value moved to another row or
column doesn't open. That key is sealed by a key derived (HKDF-SHA256) from the master
key in `SKUA_LOVEBIRD_KEYS`, which the database never sees. Lookups use HMAC-SHA256 under
another derived key.

| Someone has | They can read |
|---|---|
| a copy of the database | nobody's data; only counts, days and the shape of who was dealt whom, between random ids |
| the master key alone | nothing |
| both, or control of the running bot or its host | everything |
| a member's discord account | what that member can see |

It is not end to end encrypted and can't be: skua has to open a profile to show it, and
Discord receives whatever is uploaded to or shown in Discord. Erasing here doesn't
reach Discord's own copies, or a screenshot.

## Turning it on

1. `openssl rand -base64 32` into `SKUA_LOVEBIRD_KEYS` in the host's `.env`, mode 600.
   Keep one copy offline. Without it every profile is unreadable for good.
2. `SKUA_LOVEBIRD_KEEPER` and `SKUA_LOVEBIRD_CONTACT`: who answers for the data and the
   address people write to. The notice shows both.
   `docker-compose.prod.yml` gives Postgres only its own variables. Keep it that way: a
   database that can read the master key makes the sealing pointless.
3. Switch it on from lovebird's `/help` page in the server, and pick an age-restricted
   channel and a staff channel that everyone can't see. It stays shut until it has both.

A database backup and the master key must never be kept together. A backup also outlives
an erasure, so expire backups within 30 days, and after restoring one run the bot at once:
its first sweep removes whoever is out of date or has left, but not somebody who erased
themselves since the backup was made.

### Changing the master key

Put the new key first and keep the old one after a comma. The next boot moves every
profile to the new key and logs how many. Blocks and bars are hashes and can't be moved,
so the old key stays listed until every one made with it has run out. Ask on the day you
change it, and write the answer beside the old key:

```sql
select max(until) from (select until from lovebird_block union all select until from lovebird_bar) t;
```

Blocks end within two years, but the bar on someone who gave an age under 18 lasts until
they'd be 18. Dropping the old key early lets them back in. If a key may have leaked,
change it anyway, and treat any copy of the database from before as readable.

## Members and their data

`/privacy` shows, copies and erases what is kept. It is a module of its own that no server
can switch off, so it works while lovebird is off, half set up or outside its channel.
Either side of a match can report the other with "report someone", even after an unmatch
or a block. The answer is the same whether the other blocked them, left or was never there.
Once two are blocked, one report no longer hides a profile by itself, so staff have to look.
A profile can't be edited while a moderator holds it, only copied or erased.

Reports that never reached the staff channel are under "reports waiting" on lovebird's
`/help` page.

## If something goes wrong

1. Stop it: clear the three `SKUA_LOVEBIRD_` variables and restart. The rest of skua runs on.
2. Work out what was reachable from the table above, and write down when you found out.
3. GDPR article 33 gives 72 hours from then to tell the supervisory authority, unless a
   risk to people is unlikely. With this data, a readable leak also means telling the
   people in it (article 34). Discord's developer terms ask to be told promptly too.
4. A report of somebody under 18, or of sexual images of a minor, goes to Discord and the
   police. Don't save or pass on the images.

## What code can't do

Before anyone outside a test server uses it:

- [ ] Decide whether an alias and a mailbox meet article 13's "identity and contact
      details of the controller". An alias alone may not. Ask somebody qualified.
- [ ] Write the data protection impact assessment (article 35). This data very likely
      needs one; the tables above are its starting point.
- [ ] Check Discord's current developer policy. It has barred apps from sending Discord
      "sensitive information under applicable law", and gender and preferences are asked
      in a Discord form. That was a deliberate choice, and the risk is to the whole app.
- [ ] Link a privacy policy in the developer portal that covers lovebird.
- [ ] Encrypt the host's disk, and find out who else has root on it.
- [ ] Read the mailbox. A request about somebody's data has to be answered within a month.
- [ ] Agree with each server's admins who handles reports, and how fast.

18 and over rests on Discord's own gate (an age-restricted command in an age-restricted
channel), a box each member ticks and the age they give. None of those proves an age.
