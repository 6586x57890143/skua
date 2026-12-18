-- fair: christmas night. Each stall's window, as written and whether a
-- moderator passed it (0 waiting, 1 up, 2 turned down), and each member's
-- one vote, their stall and the stall whose window they chose.
create table fair_window (
	guild_id bigint      not null,
	stall    smallint    not null,
	user_id  bigint      not null,
	body     text        not null,
	state    smallint    not null default 0,
	at       timestamptz not null default now(),
	primary key (guild_id, stall)
);

create table fair_vote (
	guild_id bigint   not null,
	user_id  bigint   not null,
	stall    smallint not null,
	pick     smallint not null,
	primary key (guild_id, user_id)
);
