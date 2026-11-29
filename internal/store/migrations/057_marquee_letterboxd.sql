-- marquee: members' letterboxd accounts, per server, one member a name.
create table marquee_lb (
	guild_id bigint      not null,
	user_id  bigint      not null,
	name     text        not null,
	linked   timestamptz not null,
	primary key (guild_id, user_id),
	unique (guild_id, name)
);
create index marquee_lb_name on marquee_lb (name);

-- Each linked name's diary feed: when it was read, what it answered last,
-- so the next read is a conditional get, and whether it's gone.
create table marquee_lb_feed (
	name          text        primary key,
	etag          text        not null default '',
	last_modified text        not null default '',
	polled_at     timestamptz,
	broken        boolean     not null default false
);

-- A diary entry: a film a member logged on letterboxd, from their feed.
create table marquee_diary (
	name       text        not null,
	guid       text        not null,
	tmdb_id    bigint      not null,
	watched_on date        not null,
	rating     real,        -- out of 5, null when they gave none
	liked      boolean     not null default false,
	rewatch    boolean     not null default false,
	primary key (name, guid)
);
create index marquee_diary_film on marquee_diary (tmdb_id, watched_on);
