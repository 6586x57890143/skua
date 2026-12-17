-- fair: the nightly case. Each night's case is drawn again from the fair's
-- secret whenever it's needed, so only what people did with it is kept.

-- What someone did at the fair on a night: took a clue (n is which), filed
-- an answer, countersigned one. A step taken twice counts once.
create table fair_deed (
	guild_id bigint      not null,
	night    smallint    not null,
	user_id  bigint      not null,
	kind     text        not null,
	n        smallint    not null default 0,
	stall    smallint    not null,
	at       timestamptz not null default now(),
	primary key (guild_id, night, user_id, kind, n)
);

-- An answer a member filed for their stall's case, and once another
-- countersigned it, which try it was and how many of its parts were right.
create table fair_filing (
	id        bigserial   primary key,
	guild_id  bigint      not null,
	night     smallint    not null,
	stall     smallint    not null,
	user_id   bigint      not null,
	answer    smallint[]  not null,
	signer    bigint      not null default 0,
	try       smallint    not null default 0,
	right_n   smallint    not null default 0,
	at        timestamptz not null default now()
);
create index fair_filing_night on fair_filing (guild_id, night, stall);
-- A stall's tries are one each, whichever skua countersigns.
create unique index fair_filing_try on fair_filing (guild_id, night, stall, try) where signer <> 0;

-- The clock's steps, each claimed once: a night opened, a night closed.
create table fair_step (
	guild_id bigint not null,
	step     text   not null,
	primary key (guild_id, step)
);
