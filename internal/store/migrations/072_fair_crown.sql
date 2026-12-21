-- the prank war's crowns: the two roles the fair makes for the winning
-- team's pranksters, deleted when they run out, and pp's feats, which stay.
create table fair_crown (
	guild_id bigint primary key,
	king_id  bigint not null default 0,
	queen_id bigint not null default 0
);

create table pp_feat (
	guild_id bigint      not null,
	user_id  bigint      not null,
	feat     text        not null,
	at       timestamptz not null default now(),
	primary key (guild_id, user_id, feat)
);
