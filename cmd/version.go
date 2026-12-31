package cmd

import (
	"fmt"
	"runtime"
)

var Version = "v0.9.0-rc1"

func init() {
	rootCmd.Version = Version
	rootCmd.SetVersionTemplate(fmt.Sprintf("berserk %s %s/%s\n", Version, runtime.GOOS, runtime.GOARCH))
}
