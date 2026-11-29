-- marquee: how long before a night skua reminds whoever is interested in
-- its event (minutes, 0 for never), and when she did, so it's once.
alter table marquee_guild add column remind_minutes smallint not null default 60;
alter table marquee_night add column reminded_at timestamptz;
