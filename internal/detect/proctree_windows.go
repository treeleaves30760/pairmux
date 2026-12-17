//go:build windows

package detect

import (
	"time"
	"unsafe"
)

func descendantsSince(root int, since time.Time) ([]Proc, bool) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return nil, false // the snapshot layouts in console.go are 64-bit
	}
	snap, ok := processSnapshot()
	if !ok {
		return nil, false
	}
	records := make([]procRecord, 0, len(snap))
	for _, p := range snap {
		records = append(records, procRecord{
			pid:     int(p.Pid),
			parent:  int(p.Parent),
			started: filetimeToTime(p.Created),
		})
	}
	return descendantsFromTable(records, root, since), true
}
