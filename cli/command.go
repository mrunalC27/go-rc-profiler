package cli

import "os"

// commandName is how the user ran this profiler: the prefix rc gives us, or our own name.
func commandName() string {
	if prefix := os.Getenv("RC_COMMAND_PREFIX"); prefix != "" {
		return prefix
	}
	return "go-rc-profiler"
}