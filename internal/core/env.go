package core

import "strings"

// CutEnv splits an environment entry into its name and value, the way Go's
// own Windows environment handling does: a name may start with '=' (Windows
// keeps hidden per-drive variables such as "=C:=C:\Users\x", and
// "=ExitCode=..."), so the name runs to the first '=' after its first byte.
// ok is false for an entry that has no name by that rule: one with no '=', an
// empty name ("=v"), or nothing but '=' before the value ("==v"). The rule is
// the same on every OS; elsewhere such entries are merely unusual.
func CutEnv(kv string) (name, value string, ok bool) {
	if strings.HasPrefix(kv, "=") {
		i := strings.IndexByte(kv[1:], '=')
		if i <= 0 {
			return "", "", false
		}
		return kv[:i+1], kv[i+2:], true
	}
	name, value, ok = strings.Cut(kv, "=")
	if !ok || name == "" {
		return "", "", false
	}
	return name, value, true
}
