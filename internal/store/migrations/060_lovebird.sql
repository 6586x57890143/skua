-- lovebird: profiles, sealed. No column here holds a member's id, name,
-- words, pictures or what they answered: those are inside body, image and
-- note, each opened by the profile's own key, and that by a master key the
-- database never sees (internal/vault). Days, never times.
create table lovebird_guild (
	guild_id    bigint primary key,
	channel_id  bigint not null default 0,
	mod_channel bigint not null default 0
);

-- The automatic photo check, one for all of skua: its OpenRouter key and
-- models, sealed. No row is no check.
create table lovebird_eye (
	one  boolean primary key default true check (one),
	key  bytea not null,
	body bytea not null
);

create table lovebird_profile (
	id       bytea primary key, -- random, so it says nothing
	guild_id bigint not null,
	tag      bytea not null unique, -- keyed hash of the server and member
	key      bytea not null,
	body     bytea not null,
	state    text not null default 'draft' check (state in ('draft', 'open', 'paused', 'held')),
	seen_on  date not null
);
create index lovebird_profile_guild on lovebird_profile (guild_id, state);
create index lovebird_profile_seen on lovebird_profile (seen_on);

create table lovebird_photo (
	profile bytea not null references lovebird_profile on delete cascade,
	slot    smallint not null check (slot between 0 and 3),
	image   bytea not null,
	pixels  bytea not null, -- the same picture as pixel art
	batch   bytea not null, -- random, one an upload, so a moderator's word is only about what they saw
	doubt   bytea not null, -- what the automatic check made of it, sealed
	sent_on date not null,
	checked boolean not null default false, -- nobody else sees it until a moderator has
	primary key (profile, slot)
);
create index lovebird_photo_unchecked on lovebird_photo (profile) where not checked;

-- One profile dealt to another's deck. What the viewer made of it is in
-- body under the viewer's key, so a pass and a like look alike here.
create table lovebird_card (
	viewer   bytea not null references lovebird_profile on delete cascade,
	subject  bytea not null references lovebird_profile on delete cascade,
	dealt_on date not null,
	kept_on  date not null, -- the last day the viewer guessed, liked or passed
	body     bytea not null,
	primary key (viewer, subject)
);
create index lovebird_card_subject on lovebird_card (subject);
create index lovebird_card_kept on lovebird_card (kept_on);

-- Two members who must never meet, as one keyed hash of the pair. It
-- outlives their profiles, so leaving and joining again doesn't undo it.
create table lovebird_block (
	tag      bytea primary key,
	guild_id bigint not null,
	until    date not null
);

-- A member who may not join, as a keyed hash.
create table lovebird_bar (
	tag      bytea primary key,
	guild_id bigint not null,
	until    date not null
);

create table lovebird_report (
	id       bigint generated always as identity primary key,
	guild_id bigint not null,
	subject  bytea not null references lovebird_profile on delete cascade,
	reporter bytea not null, -- keyed hash, so one member counts once
	reason   text not null,
	note     bytea not null, -- under the subject's key
	made_on  date not null,
	unique (subject, reporter)
);
