package main

import "github.com/6667084/HS-PRX/internal/config"

func init() {
	// Keep PBKDF2 cheap in tests; the iteration count is stored inside each hash.
	config.PasswordHashIterations = 1000
}
