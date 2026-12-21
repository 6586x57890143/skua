-- a feat's role while it can be worn: the role, the day it's worn to and
-- whether it's on now. The prank war's crowns are free until three months
-- after the fair, then a week at a time.
alter table pp_feat
	add column role_id   bigint  not null default 0,
	add column until_day bigint  not null default 0,
	add column worn      boolean not null default false;
