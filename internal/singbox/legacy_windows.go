//go:build windows

package singbox

import "context"

// adoptLegacyCores is a no-op on Windows because HS-PRX on Windows has no pre-1.11 sing-box legacy layout.
func (m *Manager) adoptLegacyCores(_ context.Context) {}
