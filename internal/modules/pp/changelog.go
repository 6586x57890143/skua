package pp

// Entry is one release of the game as members read it in /pp changelog.
// Balance is Default's fingerprint when it shipped: changelog_test fails
// while the newest entry's doesn't match, so no balance change goes out
// unannounced.
type Entry struct {
	Version, Date, Balance string
	Lines                  []string
}

// Changelog is newest first.
var Changelog = []Entry{{
	Version: "0.19.1",
	Date:    "2026-12-01",
	Balance: "e7259f",
	Lines: []string{
		"season rolls: when a season ends the ten highest on its race are entered on its roll, and wear the first roll's ribbon beside their portrait with their place on it through the next season's first two weeks. season 1's ten wear theirs now",
	},
}, {
	Version: "0.19.0",
	Date:    "2026-11-02",
	Balance: "3c9934",
	Lines: []string{
		"the north gate opens: once a day your bird can go out to the mire or the last wood, near or far, leaning into one of the five winds",
		"out there your bird chooses by its lean and its class, and the bones decide how each choice goes. it only walks while the pot isn't paying you, so it's for the hours you're away",
		"the day is told in pieces while your bird is out and whole when it's back, and every place you meet goes into your out pages to read",
		"peat from the mire goes on the hearth and lights it sooner for everyone. three beads of amber from the wood buy a candle at the slack tide on the house's marker",
	},
}, {
	Version: "0.18.2",
	Date:    "2026-11-02",
	Balance: "853b8b",
	Lines: []string{
		"the hearth asks more of the server: its tiers light at 90, 110 and 130% of a usual day, and a usual day is read over the last two weeks as well as the last one, so a quiet week doesn't make any ordinary day after it a fire",
		"the menu's last button shows it as icons only, which a phone keeps in tidy rows, and its last button brings the names back. it remembers which you like",
		"the board's pages turn again, and go as far as its top hundred",
	},
}, {
	Version: "0.18.1",
	Date:    "2026-11-02",
	Balance: "14114d",
	Lines: []string{
		"a message pays for what it says: a laugh, a row of emoji or a held key says too little however long it is",
		"one of your last few lines again, padded, shouted or alternated with another, doesn't pay, and neither does one made mostly of words you've just used",
		"a sticker or a picture with no words pays once; the same one again doesn't",
		"the first roll: the ten highest on the level ladder as the preseason left it are entered on the first roll for good, and wear its ribbon beside their portrait with their place on it through the first week of the season",
	},
}, {
	Version: "0.18.0",
	Date:    "2026-11-02",
	Balance: "00e9ac",
	Lines: []string{
		"voice notices a quiet seat sooner: muted or deafened with no sign of life, it starts to fade after twenty minutes and is gone an hour later. an open mic is taken at its word for two hours",
		"moving channels, or leaving and coming straight back, is no longer a sign of life. a message, a button, a camera or a stream still is",
		"a bird whose voice has faded all the way no longer counts as company, so a channel of sleepers pays nobody",
	},
}, {
	Version: "0.17.0",
	Date:    "2026-11-02",
	Balance: "cd507f",
	Lines: []string{
		"a standing order at the yard: the card of the livery you wear has a switch to renew it each week on its own",
		"on the lease's last day the next one is paid from your purse at that day's price. if the purse can't pay, it fades as usual",
		"the house's marker: once a day a newcomer still on the warm side may sit at a table on the purser's wick, and keeps whatever it wins past the stake. a bird with someone standing surety for them stakes their own",
		"the slack tide's news can have a channel of its own: the bell, all hands and a duel called out are told there with a way to the table, and the tables stay where they are. a bird called out is pinged once, and not again for an hour",
	},
}, {
	Version: "0.16.0",
	Date:    "2026-11-02",
	Balance: "a3b070",
	Lines: []string{
		"the morning sheet: the first /pp you open each day is the broadsheet, with the city's news, a rumour from the coffee rooms and your day beside it, your quests and anything worth knowing",
		"to the pot takes you on to your status screen, and the next sheet comes at the turn",
	},
}, {
	Version: "0.15.0",
	Date:    "2026-11-02",
	Balance: "42c7ce",
	Lines: []string{
		"the slack tide opens in the sump: the wet guild's house in the hull of the gannet, where you throw the bones against the purser's hold",
		"a table seats six and every bird throws against the house, never each other. the stakes are a wick, a candle, a lamp and a lantern, 5 to 500 pp",
		"half the numbers lose. the upper half pays your stake back and half again, the nineties two and a half times and a hundred ten times",
		"the purser takes no more than a hundredth of the hold on one throw, and only so much from one bird a day, more for birds higher on the stair. lanterns wait for the tide to come in",
		"once a day, and some days twice, the drowned bell rings for an hour and a hundred pays fifteen times. the house channel says when the water draws back",
		"what the house holds past its waterline is pumped over the side at the turn of the day, gone for good",
		"the slack tide opens on the sump outside her, by the hour's light: the tide on the shingle shows how full the hold is, and the water draws back before the bell",
		"the highest throw of the day is chalked on the beam over the bar, and wiped at the new tide",
		"luck the house has seen only a few times nails a scrap of your colour to the deckhead for good. seven are known. they pay nothing",
		"duel a bird at the rail: you both stake the same, each throws against the house and the higher throw takes the honour. no pp passes between you",
	},
}, {
	Version: "0.14.0",
	Date:    "2026-11-02",
	Balance: "92296d",
	Lines: []string{
		"/pp is open to everyone: no beta role needed. your first /pp gives you the beta role anyway, so everyone who played from the start carries it",
		"the warm side, a new buff: for your first 14 days after you first earn, everything but quests pays 10% more. the buffs card counts the days",
		"your first day brings a second quest, a good one that only asks you to talk, and the title screen has a button to your quests before you've picked a class",
	},
}, {
	Version: "0.13.0",
	Date:    "2026-11-02",
	Balance: "7e95dc",
	Lines: []string{
		"the hearth lights easier. the keepers read the middle notch on the stick now, not the average, so one roaring day no longer holds the mark above every day after it",
		"its three heights now light at 80%, 100% and 120% of that usual day, so an ordinary day lights it and a good one lights it higher",
		"drum quests ask for 12 in a crowd instead of 20, and envelope quests 18 replies instead of 25",
	},
}, {
	Version: "0.12.0",
	Date:    "2026-10-26",
	Balance: "5cbf9a",
	Lines: []string{
		"surety, a new buff: bring a newcomer into the server on your own invite and the gate book enters them under your name",
		"a guest counts once they've stayed a week and joined in, and keeps counting while they're still about. each one who counts adds a little to your buff, up to a cap. the buffs card has the numbers",
		"every guest who ever counted grows your key, shown on your status screen: iron, then gold, then the freedom of the city",
		"only newcomers count: a bird who was here before, or comes back after leaving, can't be entered twice",
	},
}, {
	Version: "0.11.0",
	Date:    "2026-10-26",
	Balance: "d7723e",
	Lines: []string{
		"correspondences and round letters: chirographs and round robins by post. sign one and the work is letters, replies to the others who signed, instead of time in voice",
		"a correspondence takes two and a round letter three or four. each signer writes 15 letters, and one who wrote under half of that isn't paid",
		"they pay the same joinder as the voice kind and share its limits: one notice held at a time, one joinder a day",
		"post any of the four from the notices with the new pick",
	},
}, {
	Version: "0.10.9",
	Date:    "2026-10-26",
	Balance: "5d1953",
	Lines: []string{
		"a chirograph pays 82 pp each, up from 63. a round robin pays 94 with three, up from 88, and 107 with four, down from 120, so a pair is nearly worth a full ring",
	},
}, {
	Version: "0.10.8",
	Date:    "2026-10-26",
	Balance: "8257eb",
	Lines: []string{
		"a pot day is now what a member takes home on a day they finish a quest, 632 pp, up from 408. everything priced in pot days costs about half again as much: rungs, liveries, class changes",
		"weekly prizes and joinders pay what they did. the biggest contest prize and what anyone can be granted in a season grow with the pot day",
	},
}, {
	Version: "0.10.7",
	Date:    "2026-10-26",
	Balance: "118f76",
	Lines: []string{
		"weekly prizes and joinders are set in pot days, so they grow when the pot day does. today they pay what they did, within two pp",
		"a contest prize is at most nine pot days, about what five golden quests were",
	},
}, {
	Version: "0.10.6",
	Date:    "2026-10-25",
	Balance: "c79e9a",
	Lines: []string{
		"a poster who leaves their notice after its work has started gets their post back too, twice a day as before",
	},
}, {
	Version: "0.10.5",
	Date:    "2026-10-25",
	Balance: "e8eddf",
	Lines: []string{
		"admins grant a flat number of pp, not pot days: a prize says what it pays. the limits stay the same size",
	},
}, {
	Version: "0.10.4",
	Date:    "2026-10-25",
	Balance: "44629a",
	Lines: []string{
		"quests that ask for messages or replies ask for about twice as many, at every tier. voice quests and every quest's pay stay as they were",
	},
}, {
	Version: "0.10.3",
	Date:    "2026-10-25",
	Balance: "8b0d7b",
	Lines: []string{
		"a selfie that's up no longer holds a quest slot: the day's quest still comes while it waits out its day, and it can't be rerolled until it pays",
		"take a selfie down and you can post one more; take that one down too and the quest is gone",
	},
}, {
	Version: "0.10.2",
	Date:    "2026-10-25",
	Balance: "369e4c",
	Lines: []string{
		"a round robin waits for its poster to start it once three have signed, so a fourth can still join; a full ring starts itself",
		"tear up your half of a chirograph or strike your name from a round robin: twice a day it gives the poster their post back",
		"anything that costs pp asks once more before it's bought",
	},
}, {
	Version: "0.10.1",
	Date:    "2026-10-24",
	Balance: "ce9f0d",
	Lines: []string{
		"laurels are back: every place at the monday checkpoint, on either board, wears one for the rest of the season",
	},
}, {
	Version: "0.10.0",
	Date:    "2026-10-24",
	Balance: "1190f8",
	Lines: []string{
		"chirographs: post one from your quests and another bird signs it. spend 30 minutes together in voice and the pot pays you both 60 pp over your day",
		"round robins: three or four birds sign in a ring. 30 minutes with three of you together pays 90 pp each, 120 with all four",
		"one joinder a day, to each signer there for half the time; an unfinished notice lapses after two days",
	},
}, {
	Version: "0.9.1",
	Date:    "2026-10-24",
	Balance: "710847",
	Lines: []string{
		"new notices on the board: sit in a crowd of three or more in voice, reply to other birds, stream in voice, and for a golden one, turn your camera on",
	},
}, {
	Version: "0.9.0",
	Date:    "2026-10-24",
	Balance: "9e3f24",
	Lines: []string{
		"the dyers' yard opens in the shop: lease a sump trade's colours from the tallow perch and a faction's from the shale perch, by the week",
		"from the chitin perch, petition the heralds for a livery of your own; it costs more as the heralds' roll fills, and the fee comes back if they refuse",
		"past the bell, a lease runs a season for the price of three weeks",
	},
}, {
	Version: "0.8.3",
	Date:    "2026-10-24",
	Balance: "7dcfff",
	Lines: []string{
		"a class is yours for the season: change your mind free within two days of picking, then a change costs one pot day and the next waits a week",
	},
}, {
	Version: "0.8.2",
	Date:    "2026-10-24",
	Balance: "ac0d92",
	Lines: []string{
		"great and golden quests come up half as often, and a good quest pays 275",
	},
}, {
	Version: "0.8.1",
	Date:    "2026-10-21",
	Balance: "d68156",
	Lines: []string{
		"if the treasury can't pay every weekly prize, each place gets the same share of its own, so first still pays the most",
		"the day's pool swings about half as much from one day to the next",
	},
}, {
	Version: "0.8.0",
	Date:    "2026-10-19",
	Balance: "c65e95",
	Lines: []string{
		"contest prizes come from a contest fund in the treasury, which grows by 3% of every quest paid and starts with three of the biggest prizes",
		"a contest prize can be up to five golden quests, and anyone can win up to ten pot days of them a season",
		"the levy is now 3.5%, enough to pay every weekly prize",
	},
}, {
	Version: "0.7.7",
	Date:    "2026-10-19",
	Balance: "5931ef",
	Lines: []string{
		"days now turn at 05:30 utc, a sweet spot between europe and the americas",
		"any change to how pp is earned waits for the next day to start",
	},
}, {
	Version: "0.7.6",
	Date:    "2026-10-19",
	Balance: "4fb0db",
	Lines: []string{
		"a day holds more vigor",
	},
}, {
	Version: "0.7.5",
	Date:    "2026-10-19",
	Balance: "e21e90",
	Lines: []string{
		"if the treasury can't pay every weekly prize, it splits what it has evenly between everyone placed instead of paying from the top down",
	},
}, {
	Version: "0.7.4",
	Date:    "2026-10-18",
	Balance: "ffe472",
	Lines: []string{
		"every quest shows each thing it asks on its own line with its own gauge",
		"the screens speak for themselves: the notes over them are gone, the hearth's progress is on the buffs screen and a path's price is on its button",
	},
}, {
	Version: "0.7.3",
	Date:    "2026-10-18",
	Balance: "165648",
	Lines: []string{
		"silver, gilt and diamond frames wear their pieces set into the frame, and the diamond frame is set with cut lozenges under a crown of diamonds",
	},
}, {
	Version: "0.7.2",
	Date:    "2026-10-18",
	Balance: "154a76",
	Lines: []string{
		"the portrait frames are slimmer, wear a crest from bronze up, a crown in gilt, and the last is cut diamond under a great crown",
	},
}, {
	Version: "0.7.1",
	Date:    "2026-10-18",
	Balance: "16abe8",
	Lines: []string{
		"your portrait wears a frame that rises with your title: wood, then iron, bronze, silver, gilt and at the last gilt set with rubies",
		"the lore button works again",
	},
}, {
	Version: "0.7.0",
	Date:    "2026-10-18",
	Balance: "1a7bb6",
	Lines: []string{
		"every class is a character now, with a story set in the rookery: the lore button opens them, any time, and walking a new path starts there",
		"a reroll never gives back the quest it replaces",
	},
}, {
	Version: "0.6.1",
	Date:    "2026-10-18",
	Balance: "570115",
	Lines: []string{
		"the menu stays under every /pp screen, and paging through it keeps to one message until the chat moves on",
		"each quest has its own reroll a day",
		"a perch shows beside your name from the first rung, and climbing opens the rung you bought",
		"the top rung is the perch touched by the great nothingness",
		"the buffs button says how close the server is to lighting the hearth",
	},
}, {
	Version: "0.6.0",
	Date:    "2026-10-17",
	Balance: "69bb55",
	Lines: []string{
		"each rung of the rookery stair now changes how your name looks on every board and on your status: bold, then slate, then chitin red with your perch, then a glass plate, a bronze one and gilt",
		"the shop prices everything in pp, and each rung opens its own card with its story and what it does",
		"the buffs button explains every buff, what it adds and how you come by it",
	},
}, {
	Version: "0.5.1",
	Date:    "2026-10-17",
	Balance: "b9d09e",
	Lines: []string{
		"the preseason runs two weeks longer: the first season starts on monday the 2nd of november, and until then the levels are the board",
	},
}, {
	Version: "0.5.0",
	Date:    "2026-10-17",
	Balance: "510ac3",
	Lines: []string{
		"quests arrive: one is dealt each day you're around, up to three held, and the quests button on /pp shows them with one reroll a day",
		"a good quest asks about a day's talk or time in voice, a great one a little more and a golden one more again, though never as much more as it pays",
		"some golden quests ask for something odd, like a picture in the selfie channel that stays up a day",
		"quests come to accounts at least a week old, and what they pay counts toward your level like any earning",
	},
}, {
	Version: "0.4.0",
	Date:    "2026-10-17",
	Balance: "b926de",
	Lines: []string{
		"the shop opens with the prestige ladder: each rung costs twice the last, starting at two pot days, and everything bought is burned",
		"if the shop burns less than 5% of what everyone earns two seasons running, a purse past 45 pot days keeps a tenth of new earning until it picks up; your level still counts all of it",
	},
}, {
	Version: "0.3.1",
	Date:    "2026-10-17",
	Balance: "0f75f3",
	Lines: []string{
		"the weekly checkpoint prizes come out of the treasury, before any grant, and are posted in the ledger channel",
		"a prize goes into your purse and doesn't count toward your level or the season, the same as a grant",
	},
}, {
	Version: "0.3.0",
	Date:    "2026-10-17",
	Balance: "a51f0f",
	Lines: []string{
		"admins can reward contest winners with pp from the treasury, never pp made from nothing, and every grant is posted in the ledger channel",
		"a grant is at most a quarter of the treasury a week and ten pot days a season to anyone; anything over a pot day needs a second admin, and admins can't grant to admins",
		"grants open four weeks after the treasury first takes its levy",
	},
}, {
	Version: "0.2.0",
	Date:    "2026-10-17",
	Balance: "f580f8",
	Lines: []string{
		"2% of what you earn goes to the server's treasury, which pays the weekly prizes and contest grants, and it stops taking whenever the treasury already holds eight weeks of it",
		"admins can't make pp: a contest prize comes out of the treasury and is posted where everyone can see it",
		"every pp goes into a ledger chained by hash and its head is posted every day; the ledger button on /pp shows your own rows",
		"every roll, from a day's pool to what a message pays, comes from a seed posted before the season starts and revealed when it ends",
		"nothing you hold is ever taken and there's no cap on what you can save",
	},
}, {
	Version: "0.1.0",
	Date:    "2026-10-14",
	Balance: "ad0f8b",
	Lines: []string{
		"pot points arrive: time in voice and chatting both earn pp, and a day of real talk earns as well as a day in voice",
		"everyone starts a wanderer; pick a path in /pp, from shrike fighter to magpie thief, and earn its titles as you level",
		"the first pick of a season is free and every change after it costs pp, more the higher your level and more again each time",
		"spending comes out of your purse: your level counts everything you've earned and never goes down",
		"voice pays most with your mic open; muted or deafened still earns but slowly fades the longer you go quiet, and a message brings it back",
		"every day has a pool of vigor; earning slows as it runs out and what you leave unspent partly carries to tomorrow",
		"wear the server tag or put .gg/melted in your status for a little extra on everything but quests, and boosting the server adds a little more for as long as you boost",
		"a daily quest is dealt every day and you can hold three, so a missed day isn't lost; most pay a good chunk, some great and now and then one is golden, and you get one reroll a day",
		"when the whole server beats its usual day the hearth lights up and everyone earns more for the rest of it and all of the next",
		"seasons last four weeks: the board starts over but your level and pp stay yours",
		"every monday the week's five most active in voice and the five most active in chat each get pp and a laurel; time past the daily cap counts, idling doesn't, and the prize never counts toward the season",
		"days turn at 00:00 utc and weeks on monday",
	},
}}
