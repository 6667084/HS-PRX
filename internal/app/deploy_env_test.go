package app

import "testing"

func TestDetectDeployInfoWith(t *testing.T) {
	tests := []struct {
		name        string
		goos        string
		buildMode   string
		exePath     string
		inContainer bool
		override    string
		wantEnv     string
		wantDesk    bool
		wantWebHint bool
		wantInApp   bool
	}{
		{
			name:        "macos_desktop_by_build_mode",
			goos:        "darwin",
			buildMode:   "desktop",
			exePath:     "/Applications/HS-PRX.app/Contents/MacOS/hs-prx",
			wantEnv:     DeployEnvMacOSDesktop,
			wantDesk:    true,
			wantWebHint: false,
			wantInApp:   true,
		},
		{
			name:        "macos_desktop_by_app_bundle_path",
			goos:        "darwin",
			buildMode:   "cli",
			exePath:     "/Applications/HS-PRX.app/Contents/MacOS/hs-prx",
			wantEnv:     DeployEnvMacOSDesktop,
			wantDesk:    true,
			wantWebHint: false,
			wantInApp:   true,
		},
		{
			name:        "macos_headless_bare_binary",
			goos:        "darwin",
			buildMode:   "headless",
			exePath:     "/usr/local/bin/hs-prx",
			wantEnv:     DeployEnvMacOSHeadless,
			wantDesk:    false,
			wantWebHint: true,
			wantInApp:   true,
		},
		{
			name:        "linux_desktop",
			goos:        "linux",
			buildMode:   "desktop",
			exePath:     "/usr/bin/hs-prx",
			wantEnv:     DeployEnvLinuxDesktop,
			wantDesk:    true,
			wantWebHint: false,
			wantInApp:   true,
		},
		{
			name:        "linux_headless",
			goos:        "linux",
			buildMode:   "headless",
			exePath:     "/usr/local/bin/hs-prx",
			wantEnv:     DeployEnvLinuxHeadless,
			wantDesk:    false,
			wantWebHint: true,
			wantInApp:   true,
		},
		{
			name:        "docker_container_takes_priority",
			goos:        "linux",
			buildMode:   "headless",
			exePath:     "/usr/local/bin/hs-prx",
			inContainer: true,
			wantEnv:     DeployEnvDocker,
			wantDesk:    false,
			wantWebHint: true,
			wantInApp:   false,
		},
		{
			name:        "explicit_env_override_docker",
			goos:        "darwin",
			buildMode:   "desktop",
			exePath:     "/Applications/HS-PRX.app/Contents/MacOS/hs-prx",
			override:    "docker",
			wantEnv:     DeployEnvDocker,
			wantDesk:    false,
			wantWebHint: true,
			wantInApp:   false,
		},
		{
			name:        "explicit_env_override_linux_headless",
			goos:        "darwin",
			buildMode:   "desktop",
			override:    "linux_headless",
			wantEnv:     DeployEnvLinuxHeadless,
			wantDesk:    false,
			wantWebHint: true,
			wantInApp:   true,
		},
		{
			name:        "other_os",
			goos:        "freebsd",
			buildMode:   "cli",
			wantEnv:     DeployEnvOther,
			wantDesk:    false,
			wantWebHint: true,
			wantInApp:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := detectDeployInfoWith(tc.goos, tc.buildMode, tc.exePath, tc.inContainer, tc.override)
			if got.Env != tc.wantEnv {
				t.Fatalf("env = %q, want %q", got.Env, tc.wantEnv)
			}
			if got.IsDesktopApp != tc.wantDesk {
				t.Fatalf("IsDesktopApp = %v, want %v", got.IsDesktopApp, tc.wantDesk)
			}
			if got.WebUpdateHint != tc.wantWebHint {
				t.Fatalf("WebUpdateHint = %v, want %v", got.WebUpdateHint, tc.wantWebHint)
			}
			if got.InAppUpgrade != tc.wantInApp {
				t.Fatalf("InAppUpgrade = %v, want %v", got.InAppUpgrade, tc.wantInApp)
			}
			if got.Label == "" {
				t.Fatalf("expected non-empty label for %q", got.Env)
			}
		})
	}
}

func TestCgroupLooksContainerized(t *testing.T) {
	if !cgroupLooksContainerized("12:memory:/docker/9f3c7c8a") {
		t.Fatal("expected docker cgroup match")
	}
	if !cgroupLooksContainerized("0::/kubepods.slice/pod123") {
		t.Fatal("expected kubepods cgroup match")
	}
	if cgroupLooksContainerized("0::/init.scope\n") {
		t.Fatal("expected host init.scope not to match container")
	}
}
