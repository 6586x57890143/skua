-- A season's roll: each member's place on the race of the season just
-- gone, for the first ten, 0 for none. Taken afresh at every turn.
alter table pp_member add column season_roll bigint not null default 0;

-- Season 2 turned before the roll shipped, and season_pp has started over
-- for everyone seen since, so season 1's race is summed from the ledger:
-- what each day of it (20759 to 20786) earned before the levy and the
-- heavy purse line, as labour adds to season_pp, less any joinder reversed.
-- It matched season_pp exactly for every member not yet rolled over. Ranked
-- as Places ranks, a tie sharing its place.
update pp_member m set season_roll = r.place
from (
	select guild_id, user_id, rank() over (partition by guild_id order by pp desc) as place
	from (
		select l.guild_id, l.user_id, sum(case l.reason
				when 'labour' then l.delta + l.inputs[10] + l.inputs[11]
				when 'quest' then l.inputs[3]
				when 'joinder' then l.inputs[2]
				when 'correct' then -coalesce(b.inputs[2], 0)
			end) as pp
		from pp_ledger l
		left join pp_ledger b on l.reason = 'correct' and b.guild_id = l.guild_id and b.seq = l.inputs[1] and b.reason = 'joinder'
		where l.day between 20759 and 20786 and l.user_id <> 0 and l.reason in ('labour', 'quest', 'joinder', 'correct')
		group by 1, 2
	) p
	where pp > 0
) r
where m.guild_id = r.guild_id and m.user_id = r.user_id and r.place <= 10;
