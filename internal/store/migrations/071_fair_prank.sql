-- fair: pranks between teams before the fair opens. Who pulled each and
-- on whom, and who cleaned it up (0 while nobody has).
create table fair_prank (
	id         bigserial   primary key,
	guild_id   bigint      not null,
	from_stall smallint    not null,
	user_id    bigint      not null,
	to_stall   smallint    not null,
	kind       smallint    not null,
	note       text        not null default '',
	channel_id bigint      not null default 0,
	message_id bigint      not null default 0,
	cleaned_by bigint      not null default 0,
	cleaned_at timestamptz,
	at         timestamptz not null default now()
);
create index fair_prank_recent on fair_prank (guild_id, at);
