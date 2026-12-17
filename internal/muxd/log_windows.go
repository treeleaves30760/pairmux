package muxd

import (
	"fmt"
	"os"
)

// spawnServer opens the inherited log without FILE_SHARE_DELETE, so a clean
// exit cannot unlink it. Report an unexpected mismatch without rotating it.
func reconnectLog(path string, _, _ *os.File) error {
	return fmt.Errorf("stderr does not point to %s", path)
}
