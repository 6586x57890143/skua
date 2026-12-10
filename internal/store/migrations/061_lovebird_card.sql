-- lovebird: the card in its channel that says what it is, and the channel
-- it was posted in. Zero is none.
alter table lovebird_guild
	add column card_id      bigint not null default 0,
	add column card_channel bigint not null default 0;
