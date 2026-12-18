-- fair: which night a prize code is drawn on, 0 for new year's morning.
alter table fair_code add column night smallint not null default 0;
