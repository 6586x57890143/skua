-- fair: the later nights. The notes the envoys carry between stalls (who
-- wrote each, never what it said), the clues slipped into a rival's case,
-- one a stall sends and one a stall takes a night, and each stall's one
-- guess at which of its clues was forged.
create table fair_note (
	id       bigserial   primary key,
	guild_id bigint      not null,
	night    smallint    not null,
	stall    smallint    not null,
	user_id  bigint      not null,
	to_stall smallint    not null,
	signed   boolean     not null,
	at       timestamptz not null default now()
);
create index fair_note_night on fair_note (guild_id, night, stall);

create table fair_forgery (
	guild_id bigint      not null,
	night    smallint    not null,
	target   smallint    not null,
	stall    smallint    not null,
	user_id  bigint      not null,
	at       timestamptz not null default now(),
	primary key (guild_id, night, target),
	unique (guild_id, night, stall)
);

create table fair_naming (
	guild_id bigint      not null,
	night    smallint    not null,
	stall    smallint    not null,
	user_id  bigint      not null,
	n        smallint    not null,
	at       timestamptz not null default now(),
	primary key (guild_id, night, stall)
);
