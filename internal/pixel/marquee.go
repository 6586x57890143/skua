package pixel

// Marquee is /movie's art, drawn like Icons (16 cells, the same inks,
// outlined and lit from the top left) and, like Reactions, never drawn on a
// screen. tools/sprites writes each as an application emoji, mq_<name>, at
// eight pixels a cell; icons_test holds them to the grid.
var Marquee = map[string][]string{
	// the ping me button: a gold bell
	"bell": {
		"................",
		"................",
		".......kk.......",
		"......kDDk......",
		".....kDCCBk.....",
		"....kDCCCBBk....",
		"....kDCCBBBk....",
		"....kDCCBBAk....",
		"...kDCCBBBBAk...",
		"...kDCBBBBBAk...",
		"..kDCCBBBBBAAk..",
		"..kkkkkkkkkkkk..",
		"......kCBk......",
		".......kk.......",
		"................",
		"................",
	},
	// a night starting: a clapperboard, its stripes in white
	"clap": {
		"................",
		"................",
		".kkkkkkkkkkkkkk.",
		".kwwkkwwkkwwkkk.",
		".kkwwkkwwkkwwkk.",
		".kkkkkkkkkkkkkk.",
		".kHHHHHHHHHHHHk.",
		".kHGGGGGGGGGGFk.",
		".kHGwwwwGGwwGFk.",
		".kHGGGGGGGGGGFk.",
		".kHGwwwGGwwwwFk.",
		".kHGGGGGGGGGGFk.",
		".kFFFFFFFFFFFFk.",
		".kkkkkkkkkkkkkk.",
		"................",
		"................",
	},
	// a film logged: a green diary with its pages and a ribbon
	"diary": {
		"................",
		"................",
		"...kkkkkkkkkk...",
		"...kSSSSSSRQk...",
		"...kSRRRRRRQk...",
		"...kSRwwwwRQk...",
		"...kSRRRRRRQk...",
		"...kSRRRRRRQk...",
		"...kSRRRRRRQk...",
		"...kSRRRRRRQk...",
		"...kSRRRRRRQk...",
		"...kQQQQQQQQk...",
		"...krrrrrZrrk...",
		"...kkkkkkkkkk...",
		"................",
		"................",
	},
}
