package probe

import "syscall"

// On Windows the net package returns the Winsock error code WSAECONNREFUSED.
const errConnRefused = syscall.Errno(10061)
