-- fair: the small games. A carol's answers, one a member and changeable
-- until it closes; the crackers, each pulled by one member and the other
-- end by a stall-mate (0 waiting, 1 pulled, 2 cracked, 3 wrong, 4 left
-- over from a closed night); the tag of the parcel each member read, and a
-- stall's tries at the parcel. fair_post keeps a message the fair edits
-- later, by a key of the fair's own.
create table fair_carol (
	guild_id bigint      not null,
	night    smallint    not null,
	k        smallint    not null,
	user_id  bigint      not null,
	stall    smallint    not null,
	pick     smallint    not null,
	at       timestamptz not null default now(),
	primary key (guild_id, night, k, user_id)
);

create table fair_post (
	guild_id   bigint not null,
	key        text   not null,
	channel_id bigint not null,
	message_id bigint not null,
	primary key (guild_id, key)
);

create table fair_cracker (
	id         bigserial   primary key,
	guild_id   bigint      not null,
	night      smallint    not null,
	stall      smallint    not null,
	puller     bigint      not null,
	other      bigint      not null default 0,
	puzzle     smallint    not null,
	state      smallint    not null default 0,
	pick       smallint    not null default -1,
	channel_id bigint      not null default 0,
	message_id bigint      not null default 0,
	at         timestamptz not null default now()
);
create unique index fair_cracker_waiting on fair_cracker (guild_id, puller) where state = 0;
create index fair_cracker_stall on fair_cracker (guild_id, stall, night);

create table fair_tag (
	guild_id bigint      not null,
	night    smallint    not null,
	user_id  bigint      not null,
	stall    smallint    not null,
	tag      smallint    not null,
	at       timestamptz not null default now(),
	primary key (guild_id, night, user_id)
);

create table fair_parcel (
	guild_id bigint      not null,
	night    smallint    not null,
	stall    smallint    not null,
	try      smallint    not null,
	user_id  bigint      not null,
	pick     smallint    not null,
	at       timestamptz not null default now(),
	primary key (guild_id, night, stall, try)
);
