-- shoutout: the x accounts a server has skua post about, and how often.
-- message_id is the card that's up, which the next one replaces.
create table if not exists shoutout (
	guild_id    bigint      not null,
	account     text        not null,
	channel_id  bigint      not null,
	every_hours smallint    not null,
	next_at     timestamptz not null,
	message_id  bigint      not null default 0,
	primary key (guild_id, account)
);
create index if not exists shoutout_next on shoutout (next_at);
