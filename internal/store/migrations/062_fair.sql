-- fair: the midwinter fair. A server's nine stalls, each a team with a role
-- and a channel of its own, and where the ladder and the calls go.
create table fair_guild (
	guild_id    bigint      primary key,
	category_id bigint      not null default 0, -- where the stalls' channels are
	channel_id  bigint      not null default 0, -- the fair channel, with the ladder
	calls_id    bigint      not null default 0, -- where the server is told of it
	ladder_id   bigint      not null default 0, -- the ladder's message
	opens_at    timestamptz not null,
	dealt       boolean     not null default false, -- an admin dealt the teams
	greeted     integer     not null default 0, -- who was told: a bit a stall, then the server
	picked      bigint[]    not null default '{}', -- the roles an admin picked, matched or not
	secret      bytea       -- what every draw of the fair comes from
);

create table fair_team (
	guild_id   bigint   not null,
	stall      smallint not null, -- 0 to 8, as the module lists them
	role_id    bigint   not null,
	channel_id bigint   not null default 0,
	primary key (guild_id, stall)
);

-- Who is at which stall. A row is written before its role is given, so a
-- restart halfway through a deal carries on where it was.
create table fair_member (
	guild_id  bigint      not null,
	user_id   bigint      not null,
	stall     smallint    not null,
	by_hand   boolean     not null default false, -- placed by an admin, not dealt
	worn      boolean     not null default false, -- the role is on them, and no other stall's
	out       boolean     not null default false, -- their role was taken off by hand
	gone      boolean     not null default false, -- they left the server
	placed_at timestamptz not null default now(),
	primary key (guild_id, user_id)
);

-- Every light a stall ever won or lost. key is what it was for, so a step
-- taken twice counts once.
create table fair_light (
	id       bigserial   primary key,
	guild_id bigint      not null,
	night    smallint    not null,
	stall    smallint    not null,
	user_id  bigint      not null default 0,
	kind     text        not null,
	lights   integer     not null,
	note     text        not null default '',
	key      text        not null,
	at       timestamptz not null default now(),
	unique (guild_id, key)
);
