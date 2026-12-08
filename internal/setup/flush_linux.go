package setup

import (
	"os"

	"golang.org/x/sys/unix"
)

// flushInput drops what was typed but not read yet (for example Enter pressed during a long build).
func flushInput() { _ = unix.IoctlSetInt(int(os.Stdin.Fd()), unix.TCFLSH, unix.TCIFLUSH) }
