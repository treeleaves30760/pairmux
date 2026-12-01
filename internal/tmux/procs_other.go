//go:build !darwin && !linux

package tmux

// osProcs signals nothing where pairmux does not run tmux panes itself.
type osProcs struct{}

func (osProcs) groups([]int) []int       { return nil }
func (osProcs) hangUp([]int)             {}
func (osProcs) removeSocket(string, int) {}
