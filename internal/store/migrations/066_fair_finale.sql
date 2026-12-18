-- fair: new year's. Who opened the tenth stall's lock and in what place,
-- the prize codes an admin loads and who each was drawn for, and how the
-- fair ended: the stalls that won and their livery.
create table fair_lock (
	guild_id bigint      not null,
	stall    smallint    not null,
	user_id  bigint      not null,
	place    smallint    not null,
	at       timestamptz not null default now(),
	primary key (guild_id, stall),
	unique (guild_id, place)
);

create table fair_code (
	id       bigserial primary key,
	guild_id bigint    not null,
	code     text      not null,
	user_id  bigint    not null default 0,
	unique (guild_id, code)
);

alter table fair_guild add column won smallint[] not null default '{}', add column livery_id bigint not null default 0;
