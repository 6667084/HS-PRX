//go:build !windows

package fileutil

// DesktopActivatePipeName is a non-Windows fallback for testing/compilation.
func DesktopActivatePipeName(runtimeDir string) string {
	return DesktopActivatePipeNameFor("local", 0, runtimeDir)
}
