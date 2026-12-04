package config

func init() {
	// PBKDF2 at the production work factor is slow under -race; hashes record their own
	// iteration count, so a lower test value exercises exactly the same code paths.
	PasswordHashIterations = minPasswordHashIterations
}
