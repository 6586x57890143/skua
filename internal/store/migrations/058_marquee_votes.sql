-- marquee: the films members want to see, one row per member a film.
create table marquee_watch (
	guild_id bigint      not null,
	tmdb_id  bigint      not null,
	user_id  bigint      not null,
	at       timestamptz not null,
	primary key (guild_id, tmdb_id, user_id)
);

-- A vote on what comes next: its card, who opened it, when it closes and,
-- once closed, the film that won.
create table marquee_vote (
	id         bigserial   primary key,
	guild_id   bigint      not null,
	channel_id bigint      not null,
	card_id    bigint      not null default 0,
	opener_id  bigint      not null,
	closes_at  timestamptz not null,
	state      text        not null default 'open', -- open, closed, scheduled
	winner     bigint      not null default 0
);
create index marquee_vote_open on marquee_vote (closes_at) where state = 'open';

-- The films a vote is between, in the order the card shows them.
create table marquee_vote_film (
	vote_id bigint   not null references marquee_vote (id) on delete cascade,
	tmdb_id bigint   not null,
	pos     smallint not null,
	primary key (vote_id, tmdb_id)
);

-- Each member's one vote, changed as often as they like until it closes.
create table marquee_ballot (
	vote_id bigint not null references marquee_vote (id) on delete cascade,
	user_id bigint not null,
	tmdb_id bigint not null,
	primary key (vote_id, user_id)
);
