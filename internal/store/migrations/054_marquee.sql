-- marquee: movie nights. A film as TMDB had it, kept a week so a card
-- never waits on TMDB for one it has shown.
create table marquee_film (
	tmdb_id    bigint primary key,
	meta       jsonb       not null,
	fetched_at timestamptz not null
);

-- A server's movie channel and its roles: the movie role everyone may take,
-- and the enjoyer role skua keeps for whoever comes most.
create table marquee_guild (
	guild_id     bigint primary key,
	channel_id   bigint   not null default 0,
	movie_role   bigint   not null default 0,
	enjoyer_role bigint   not null default 0,
	need         smallint not null default 3,
	of_last      smallint not null default 5
);

-- Who streams films in a server, and the role their nights ping.
create table marquee_host (
	guild_id bigint not null,
	user_id  bigint not null,
	role_id  bigint not null default 0,
	primary key (guild_id, user_id)
);

-- One movie night, from the card that announced it to its end.
create table marquee_night (
	id           bigserial   primary key,
	guild_id     bigint      not null,
	host_id      bigint      not null,
	tmdb_id      bigint      not null,
	start_at     timestamptz not null,
	end_at       timestamptz not null,
	voice_id     bigint      not null default 0,
	channel_id   bigint      not null,
	card_id      bigint      not null default 0,
	event_id     bigint      not null default 0,
	thread_id    bigint      not null default 0,
	state        text        not null default 'scheduled', -- scheduled, live, done, cancelled, missed
	started_at   timestamptz,
	ended_at     timestamptz
);
create index marquee_night_open on marquee_night (start_at) where state in ('scheduled', 'live');
create index marquee_night_guild on marquee_night (guild_id, start_at);
