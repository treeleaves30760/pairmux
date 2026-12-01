package tmux

import "syscall"

func getsid(pid int) (int, error) { return syscall.Getsid(pid) }
