package log

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/dixieflatline76/Spice/v2/config"
)

const maxCrashLogBytes = 1 << 20 // 1 MiB

// initCrashOutput routes unhandled Go panics and runtime fatal errors to
// <AppDir>/Spice-crash.log via runtime/debug.SetCrashOutput so GUI builds
// (-H=windowsgui / MSIX / macOS .app) never lose fatal stack traces when stderr is closed.
func initCrashOutput(logDir string) {
	if logDir == "" {
		return
	}
	crashPath := filepath.Join(logDir, config.AppName+"-crash"+config.LogExt)

	if info, err := os.Stat(crashPath); err == nil && info.Size() > maxCrashLogBytes {
		prevPath := filepath.Join(logDir, config.AppName+"-crash.prev"+config.LogExt)
		_ = os.Remove(prevPath)
		_ = os.Rename(crashPath, prevPath)
	}

	f, err := os.OpenFile(crashPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	defer f.Close()

	_, _ = fmt.Fprintf(f, "\n=== %s session started %s ===\n", config.AppName, time.Now().Format(time.RFC3339))
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
}
