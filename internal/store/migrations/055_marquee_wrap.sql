-- marquee: who came to each night, for how long, and whether it counted.
create table marquee_seen (
	night_id bigint  not null references marquee_night (id) on delete cascade,
	user_id  bigint  not null,
	seconds  integer not null,
	attended boolean not null default false,
	primary key (night_id, user_id)
);

-- What each member thought of a film in a server, in half stars (1 to 10).
create table marquee_rating (
	guild_id   bigint      not null,
	user_id    bigint      not null,
	tmdb_id    bigint      not null,
	half_stars smallint    not null check (half_stars between 1 and 10),
	at         timestamptz not null,
	primary key (guild_id, user_id, tmdb_id)
);
create index marquee_rating_film on marquee_rating (guild_id, tmdb_id);

-- Every film a member watched, from a night or logged themselves.
create table marquee_log (
	id         bigserial   primary key,
	guild_id   bigint      not null,
	user_id    bigint      not null,
	tmdb_id    bigint      not null,
	watched_on date        not null,
	night_id   bigint      references marquee_night (id) on delete set null,
	at         timestamptz not null
);
create unique index marquee_log_night on marquee_log (night_id, user_id) where night_id is not null;
create index marquee_log_member on marquee_log (guild_id, user_id, watched_on desc);

-- Who skua gave the enjoyer role and which role it was, so she only ever
-- takes back her own, and the right one after an admin picks another.
create table marquee_enjoyer (
	guild_id bigint      not null,
	user_id  bigint      not null,
	role_id  bigint      not null,
	since    timestamptz not null,
	primary key (guild_id, user_id)
);

-- The card posted when a night ends, which its ratings update, and who
-- became an enjoyer or let it lapse that night, which the card keeps saying.
alter table marquee_night
	add column wrap_id bigint   not null default 0,
	add column gained  bigint[] not null default '{}',
	add column lost    bigint[] not null default '{}';
