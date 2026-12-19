-- fair: the frosted word. Each guess a team makes at its word, in order.
create table fair_word (
	guild_id bigint      not null,
	night    smallint    not null,
	stall    smallint    not null,
	n        smallint    not null,
	user_id  bigint      not null,
	guess    text        not null,
	at       timestamptz not null default now(),
	primary key (guild_id, night, stall, n)
);

-- fair: predictions. Each member's pick for each question on a night,
-- changeable until they close.
create table fair_predict (
	guild_id bigint      not null,
	night    smallint    not null,
	q        smallint    not null,
	user_id  bigint      not null,
	stall    smallint    not null,
	pick     smallint    not null,
	at       timestamptz not null default now(),
	primary key (guild_id, night, q, user_id)
);

-- fair: who came to each pop-up, once each.
create table fair_popup (
	guild_id bigint      not null,
	night    smallint    not null,
	k        smallint    not null,
	user_id  bigint      not null,
	stall    smallint    not null,
	at       timestamptz not null default now(),
	primary key (guild_id, night, k, user_id)
);
