//go:build windows

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	// PortableMarkerName enables explicit portable storage next to the executable when present.
	PortableMarkerName = "hs-prx.portable"
)

var (
	modShell32              = syscall.NewLazyDLL("shell32.dll")
	modOle32                = syscall.NewLazyDLL("ole32.dll")
	procSHGetKnownFolder    = modShell32.NewProc("SHGetKnownFolderPath")
	procCoTaskMemFree       = modOle32.NewProc("CoTaskMemFree")
)

type winGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	// FOLDERID_LocalAppData: {F1B32785-6FBA-4FCF-9D55-7B8E7F157091}
	folderIDLocalAppData = winGUID{
		Data1: 0xF1B32785, Data2: 0x6FBA, Data3: 0x4FCF,
		Data4: [8]byte{0x9D, 0x55, 0x7B, 0x8E, 0x7F, 0x15, 0x70, 0x91},
	}
	// FOLDERID_ProgramData: {62AB5D82-FDC1-4DC3-A9DD-070D1D495D97}
	folderIDProgramData = winGUID{
		Data1: 0x62AB5D82, Data2: 0xFDC1, Data3: 0x4DC3,
		Data4: [8]byte{0xA9, 0xDD, 0x07, 0x0D, 0x1D, 0x49, 0x5D, 0x97},
	}
	// FOLDERID_ProgramFiles: {905E63B6-C1BF-494E-B29C-65B732D3D21A}
	folderIDProgramFiles = winGUID{
		Data1: 0x905E63B6, Data2: 0xC1BF, Data3: 0x494E,
		Data4: [8]byte{0xB2, 0x9C, 0x65, 0xB7, 0x32, 0xD3, 0xD2, 0x1A},
	}
)

func init() {
	base := knownFolderOrEnv(folderIDProgramData, "ProgramData", `C:\ProgramData`)
	SystemConfigDir = filepath.Join(base, "HS-PRX", "config")
	SystemDataDir = filepath.Join(base, "HS-PRX", "data")
}

func knownFolderPath(id winGUID) (string, error) {
	var p *uint16
	r1, _, _ := procSHGetKnownFolder.Call(
		uintptr(unsafe.Pointer(&id)),
		0,
		0,
		uintptr(unsafe.Pointer(&p)),
	)
	if r1 != 0 || p == nil {
		return "", errors.New("SHGetKnownFolderPath failed")
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return syscall.UTF16ToString((*[32768]uint16)(unsafe.Pointer(p))[:]), nil
}

func knownFolderOrEnv(id winGUID, envName, fallback string) string {
	if p, err := knownFolderPath(id); err == nil && strings.TrimSpace(p) != "" {
		return filepath.Clean(p)
	}
	if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
		return filepath.Clean(v)
	}
	return fallback
}

// ProgramFilesDir returns the trusted machine-wide installation root (e.g. C:\Program Files\HS-PRX).
func ProgramFilesDir() string {
	return filepath.Join(knownFolderOrEnv(folderIDProgramFiles, "ProgramFiles", `C:\Program Files`), "HS-PRX")
}

// LocalAppDataDir returns the current user's local app data directory for HS-PRX.
func LocalAppDataDir() string {
	return filepath.Join(knownFolderOrEnv(folderIDLocalAppData, "LOCALAPPDATA", ""), "HS-PRX")
}

// IsPortableMode reports whether an explicit portable marker file sits beside the running executable.
func IsPortableMode() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	dir := filepath.Dir(exe)
	info, err := os.Stat(filepath.Join(dir, PortableMarkerName))
	return err == nil && !info.IsDir()
}

func resolvePlatformUserPaths() (Paths, bool, error) {
	if IsPortableMode() {
		if exe, err := os.Executable(); err == nil {
			base := filepath.Join(filepath.Dir(exe), "portable")
			return PathsFromDirs(filepath.Join(base, "config"), filepath.Join(base, "data")), true, nil
		}
	}
	localRoot := knownFolderOrEnv(folderIDLocalAppData, "LOCALAPPDATA", "")
	if localRoot == "" {
		return Paths{}, false, errors.New("无法确定当前用户的 LocalAppData 目录：请设置 HS_PRX_CONFIG_DIR 与 HS_PRX_DATA_DIR")
	}
	base := filepath.Join(localRoot, "HS-PRX")
	return PathsFromDirs(filepath.Join(base, "config"), filepath.Join(base, "data")), true, nil
}

// WebView2UserDataDir returns the dedicated WebView2 user-data cache folder isolated from config/data.
func WebView2UserDataDir(p Paths) string {
	return filepath.Join(filepath.Dir(filepath.Clean(p.DataDir)), "webview2")
}

func sameCleanPath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
