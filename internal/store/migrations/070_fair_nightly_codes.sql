-- fair: which night a prize code is drawn on, 0 for new year's morning.
-- drawn_on is when it was drawn: a night, or 11 for new year's morning,
-- and 0 until it is. Codes drawn before this were all the morning's.
alter table fair_code add column night smallint not null default 0,
	add column drawn_on smallint not null default 0;
update fair_code set drawn_on = 11 where user_id <> 0;
