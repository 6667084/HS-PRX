package config

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	passwordHashScheme = "pbkdf2-sha256"
	passwordSaltLen    = 16
	passwordKeyLen     = 32

	// Bounds enforced when verifying a stored hash, so a tampered config can neither
	// downgrade the work factor to nothing nor pin a CPU core for minutes per login.
	minPasswordHashIterations = 1000
	maxPasswordHashIterations = 10_000_000

	// MinWebPasswordLength applies only when a NEW password is being set. Existing shorter
	// passwords keep working after they are migrated to a hash.
	MinWebPasswordLength = 8
	maxWebPasswordBytes  = 1024
	// maxHashablePasswordBytes bounds what HashPassword/VerifyPassword accept. It is far above
	// maxWebPasswordBytes so long passwords from older versions (which had no limit) survive
	// migration; HMAC pre-hashes long keys, so the cost does not grow with the length.
	maxHashablePasswordBytes = 64 << 10
)

// PasswordHashIterations is the PBKDF2-HMAC-SHA256 work factor used for newly created hashes.
// The iteration count is stored inside every hash, so changing this never invalidates old ones.
// Tests lower it to keep `go test -race` fast.
var PasswordHashIterations = 600000

// HashPassword derives a salted PBKDF2-HMAC-SHA256 hash encoded as
// pbkdf2-sha256$<iterations>$<salt-b64>$<hash-b64> (unpadded standard base64).
func HashPassword(pw string) (string, error) {
	if pw == "" {
		return "", errors.New("密码不能为空")
	}
	if len(pw) > maxHashablePasswordBytes {
		return "", fmt.Errorf("密码过长（最多 %d 字节）", maxHashablePasswordBytes)
	}
	iter := PasswordHashIterations
	if iter < minPasswordHashIterations {
		iter = minPasswordHashIterations
	}
	if iter > maxPasswordHashIterations {
		iter = maxPasswordHashIterations
	}
	salt := make([]byte, passwordSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("生成随机盐失败：%w", err)
	}
	sum, err := pbkdf2.Key(sha256.New, pw, salt, iter, passwordKeyLen)
	if err != nil {
		return "", fmt.Errorf("计算密码哈希失败：%w", err)
	}
	return fmt.Sprintf("%s$%d$%s$%s", passwordHashScheme, iter,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(sum)), nil
}

func parsePasswordHash(encoded string) (iter int, salt, sum []byte, ok bool) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != passwordHashScheme {
		return 0, nil, nil, false
	}
	// Reject signs, spaces and leading zeros so every hash has exactly one canonical encoding.
	if parts[1] == "" || len(parts[1]) > 9 || parts[1][0] == '0' {
		return 0, nil, nil, false
	}
	for _, ch := range parts[1] {
		if ch < '0' || ch > '9' {
			return 0, nil, nil, false
		}
	}
	n, err := strconv.Atoi(parts[1])
	if err != nil || n < minPasswordHashIterations || n > maxPasswordHashIterations {
		return 0, nil, nil, false
	}
	salt, err = base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return 0, nil, nil, false
	}
	sum, err = base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(sum) < 16 || len(sum) > 64 {
		return 0, nil, nil, false
	}
	return n, salt, sum, true
}

// IsValidPasswordHash reports whether encoded is a well-formed hash this build can verify.
func IsValidPasswordHash(encoded string) bool {
	_, _, _, ok := parsePasswordHash(encoded)
	return ok
}

// VerifyPassword checks pw against a hash produced by HashPassword using a constant-time
// comparison. Malformed hashes and out-of-range iteration counts never match.
func VerifyPassword(encoded, pw string) bool {
	iter, salt, want, ok := parsePasswordHash(encoded)
	if !ok || pw == "" || len(pw) > maxHashablePasswordBytes {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// CheckNewPassword validates a password that is about to be set (not one already stored).
func CheckNewPassword(pw string) error {
	if utf8.RuneCountInString(pw) < MinWebPasswordLength {
		return fmt.Errorf("登录密码长度至少为 %d 位", MinWebPasswordLength)
	}
	if len(pw) > maxWebPasswordBytes {
		return fmt.Errorf("登录密码过长（最多 %d 字节）", maxWebPasswordBytes)
	}
	if strings.ContainsAny(pw, "\r\n\x00") {
		return errors.New("登录密码不能包含换行或空字符")
	}
	return nil
}

// CheckWebUsername validates a Web login username.
func CheckWebUsername(name string) error {
	if name == "" || len(name) > 64 || strings.ContainsAny(name, "\r\n\t\x00") {
		return errors.New("用户名不能为空且长度不能超过 64 个字符")
	}
	return nil
}

// RandomUsername returns a neutral, hard-to-guess login name such as "u7k2m9xq"
// (the letter u followed by 7 unambiguous lowercase letters/digits).
func RandomUsername() string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	buf := make([]byte, 7)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("u%07d", time.Now().UnixNano()%10000000)
	}
	out := make([]byte, 0, 8)
	out = append(out, 'u')
	for _, b := range buf {
		out = append(out, alphabet[int(b)%len(alphabet)])
	}
	return string(out)
}
