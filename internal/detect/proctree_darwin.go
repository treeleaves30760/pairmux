//go:build darwin

package detect

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"time"
)

const (
	kernProcAll = 0 // KERN_PROC_ALL

	// Offsets into struct kinfo_proc on 64-bit Darwin (sys/sysctl.h, identical
	// on amd64 and arm64). Each is verified against our own startup record
	// (kinfoSelf) before use.
	kinfoStartOff = 0   // kp_proc.p_un.p_starttime (struct timeval: int64 sec, int32 usec)
	kinfoStatOff  = 36  // kp_proc.p_stat (uint8)
	kinfoCommOff  = 243 // kp_proc.p_comm (char[MAXCOMLEN+1], 17 bytes NUL-terminated)
	kinfoPPIDOff  = 560 // kp_eproc.e_ppid (pid_t, int32)
	kinfoCommLen  = 17
	kinfoSZomb    = 5
)

var kinfoTreeOK, kinfoCommOK = verifyKinfoTree(kinfoSelf)

func verifyKinfoTree(rec []byte) (treeOK, commOK bool) {
	if !kinfoOK || len(rec) < kinfoPPIDOff+4 {
		return false, false
	}
	if int(int32(binary.LittleEndian.Uint32(rec[kinfoPPIDOff:]))) != os.Getppid() {
		return false, false
	}
	started, ok := kinfoStartTime(rec)
	if !ok {
		return false, false
	}
	now := time.Now()
	if started.After(now.Add(time.Second)) || now.Sub(started) > 24*time.Hour {
		return false, false
	}
	want := filepath.Base(os.Args[0])
	if exe, err := os.Executable(); err == nil && exe != "" {
		want = filepath.Base(exe)
	}
	if len(want) > kinfoCommLen-1 {
		want = want[:kinfoCommLen-1]
	}
	got := kinfoComm(rec)
	return true, got == want && got != ""
}

func kinfoStartTime(rec []byte) (time.Time, bool) {
	sec := int64(binary.LittleEndian.Uint64(rec[kinfoStartOff:]))
	usec := int64(int32(binary.LittleEndian.Uint32(rec[kinfoStartOff+8:])))
	if sec <= 0 || usec < 0 || usec >= 1_000_000 {
		return time.Time{}, false
	}
	return time.Unix(sec, usec*1000).UTC(), true
}

func kinfoComm(rec []byte) string {
	b := rec[kinfoCommOff : kinfoCommOff+kinfoCommLen]
	if nul := bytes.IndexByte(b, 0); nul >= 0 {
		b = b[:nul]
	}
	return string(b)
}

func descendantsSince(root int, since time.Time) ([]Proc, bool) {
	if !kinfoTreeOK {
		return nil, false
	}
	buf, err := sysctlProc(kernProcAll, 0)
	if err != nil || len(buf) < kinfoStride {
		return nil, false
	}
	records := make([]procRecord, 0, len(buf)/kinfoStride)
	for off := 0; off+kinfoStride <= len(buf); off += kinfoStride {
		rec := buf[off : off+kinfoStride]
		pid := int(int32(binary.LittleEndian.Uint32(rec[kinfoPIDOff:])))
		if pid <= 0 {
			continue
		}
		ppid := int(int32(binary.LittleEndian.Uint32(rec[kinfoPPIDOff:])))
		started, _ := kinfoStartTime(rec)
		name := ""
		if kinfoCommOK {
			name = kinfoComm(rec)
		}
		records = append(records, procRecord{
			pid:     pid,
			parent:  ppid,
			started: started,
			name:    name,
			zombie:  rec[kinfoStatOff] == kinfoSZomb,
		})
	}
	return descendantsFromTable(records, root, since), true
}
