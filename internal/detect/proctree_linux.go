//go:build linux

package detect

import (
	"os"
	"time"
)

func descendantsSince(root int, since time.Time) ([]Proc, bool) {
	statData, err := os.ReadFile("/proc/stat")
	if err != nil {
		return nil, false
	}
	bootTime, ok := parseProcBootTime(statData)
	if !ok {
		return nil, false
	}
	proc, err := os.Open("/proc")
	if err != nil {
		return nil, false
	}
	defer proc.Close()
	names, err := proc.Readdirnames(-1)
	if err != nil {
		return nil, false
	}
	records := make([]procRecord, 0, len(names))
	for _, name := range names {
		if len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		data, err := os.ReadFile("/proc/" + name + "/stat")
		if err != nil {
			continue // process vanished between readdir and read
		}
		if rec, ok := parseProcRecord(data, bootTime); ok {
			records = append(records, rec)
		}
	}
	return descendantsFromTable(records, root, since), true
}
