package fair

import (
	"strings"
	"testing"

	"github.com/6586x57890143/skua/internal/core/coretest"
	"github.com/disgoorg/disgo/discord"
)

// The prize codes form shipped with a description Discord refused, so it
// never opened. coretest.Button fails on one that's too long.
func TestCodesFormOpens(t *testing.T) {
	e, _ := coretest.Button(t, "fair:codes", nil)
	if err := (&Module{}).askCodes(e); err != nil {
		t.Fatal(err)
	}
	long := discord.ModalCreate{Components: []discord.LayoutComponent{
		discord.NewLabel("x", discord.TextInputComponent{}).WithDescription(strings.Repeat("x", 101)),
	}}
	if got := coretest.TooLong(long); len(got) != 1 {
		t.Errorf("a description of 101 gave %v", got)
	}
	for _, th := range themes {
		if n := len("tonight's theme: " + th); n > 45 {
			t.Errorf("the window's label is %d characters for %q, over 45", n, th)
		}
	}
}
