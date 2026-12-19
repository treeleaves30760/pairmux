//go:build !linux && !darwin && !windows

package detect

import "time"

func descendantsSince(int, time.Time) ([]Proc, bool) { return nil, false }
