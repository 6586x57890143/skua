-- the fair's own winners' crowns, beside the prank war's: winter god and
-- winter goddess.
alter table fair_crown
	add column god_id     bigint not null default 0,
	add column goddess_id bigint not null default 0;
