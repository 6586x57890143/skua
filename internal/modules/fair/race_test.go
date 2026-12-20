//go:build race

package fair

// raced is whether the race detector is on. It slows the brute force
// checks of the cases twentyfold and has nothing to find in one
// goroutine's arithmetic, so they draw one case each under it.
const raced = true
