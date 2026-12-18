-- fair: the games between the stalls. The snow's orders, secret till the
-- night closes, and the answers to the bells.
create table fair_order (
	id       bigserial   primary key,
	guild_id bigint      not null,
	night    smallint    not null,
	stall    smallint    not null,
	user_id  bigint      not null,
	kind     text        not null, -- throw, wall or gift
	target   smallint    not null default -1,
	at       timestamptz not null default now()
);
create index fair_order_night on fair_order (guild_id, night, stall);

-- A member's answer to a round of the bells; a second replaces the first.
create table fair_bell (
	guild_id bigint      not null,
	night    smallint    not null,
	round    smallint    not null,
	user_id  bigint      not null,
	stall    smallint    not null,
	answer   integer     not null,
	at       timestamptz not null default now(),
	primary key (guild_id, night, round, user_id)
);
