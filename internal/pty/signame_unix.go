//go:build darwin || linux

package pty

import "syscall"

// signalNames maps this platform's signal numbers (which differ between
// darwin and Linux) to their conventional names.
var signalNames = map[int]string{
	int(syscall.SIGHUP):    "HUP",
	int(syscall.SIGINT):    "INT",
	int(syscall.SIGQUIT):   "QUIT",
	int(syscall.SIGILL):    "ILL",
	int(syscall.SIGTRAP):   "TRAP",
	int(syscall.SIGABRT):   "ABRT",
	int(syscall.SIGBUS):    "BUS",
	int(syscall.SIGFPE):    "FPE",
	int(syscall.SIGKILL):   "KILL",
	int(syscall.SIGUSR1):   "USR1",
	int(syscall.SIGSEGV):   "SEGV",
	int(syscall.SIGUSR2):   "USR2",
	int(syscall.SIGPIPE):   "PIPE",
	int(syscall.SIGALRM):   "ALRM",
	int(syscall.SIGTERM):   "TERM",
	int(syscall.SIGCHLD):   "CHLD",
	int(syscall.SIGCONT):   "CONT",
	int(syscall.SIGSTOP):   "STOP",
	int(syscall.SIGTSTP):   "TSTP",
	int(syscall.SIGTTIN):   "TTIN",
	int(syscall.SIGTTOU):   "TTOU",
	int(syscall.SIGURG):    "URG",
	int(syscall.SIGXCPU):   "XCPU",
	int(syscall.SIGXFSZ):   "XFSZ",
	int(syscall.SIGVTALRM): "VTALRM",
	int(syscall.SIGPROF):   "PROF",
	int(syscall.SIGWINCH):  "WINCH",
	int(syscall.SIGIO):     "IO",
	int(syscall.SIGSYS):    "SYS",
}
