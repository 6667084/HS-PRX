package updater

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// ReleaseSigningPublicKeysHex lists trusted Ed25519 public keys (64-char hex or base64) used to
// verify SHA256SUMS.txt.sig on GitHub Releases. Multiple entries allow zero-downtime key rotation.
// Can be populated via -ldflags "-X github.com/6667084/HS-PRX/internal/updater.ReleaseSigningPublicKeysCSV=..."
// or committed once the repository release signing keypair is provisioned.
var ReleaseSigningPublicKeysCSV = ""

// TrustedReleasePublicKeys parses ReleaseSigningPublicKeysCSV into Ed25519 public keys.
func TrustedReleasePublicKeys() ([]ed25519.PublicKey, error) {
	raw := strings.TrimSpace(ReleaseSigningPublicKeysCSV)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	keys := make([]ed25519.PublicKey, 0, len(parts))
	for _, p := range parts {
		k, err := ParseEd25519PublicKey(p)
		if err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, nil
}

// ParseEd25519PublicKey decodes a 32-byte Ed25519 public key from hex or base64.
func ParseEd25519PublicKey(encoded string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(encoded)
	if s == "" {
		return nil, errors.New("空的 Ed25519 公钥")
	}
	if b, err := hex.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	return nil, errors.New("无效的 Ed25519 公钥编码（需 32 字节 hex 或 base64）")
}

// DecodeEd25519Signature accepts raw 64-byte signatures, hex-encoded, or base64-encoded signatures.
func DecodeEd25519Signature(sigRaw []byte) ([]byte, error) {
	if len(sigRaw) == ed25519.SignatureSize {
		return sigRaw, nil
	}
	text := strings.TrimSpace(string(sigRaw))
	if text == "" {
		return nil, errors.New("发布清单签名为空")
	}
	if b, err := hex.DecodeString(text); err == nil && len(b) == ed25519.SignatureSize {
		return b, nil
	}
	if b, err := base64.StdEncoding.DecodeString(text); err == nil && len(b) == ed25519.SignatureSize {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(text); err == nil && len(b) == ed25519.SignatureSize {
		return b, nil
	}
	return nil, errors.New("无法解析 SHA256SUMS.txt.sig（格式须为 64 字节 Ed25519 签名）")
}

// VerifyManifestSignature verifies sigRaw over the exact raw bytes of SHA256SUMS.txt against any
// trusted key in pubKeys.
func VerifyManifestSignature(sumsRaw, sigRaw []byte, pubKeys []ed25519.PublicKey) error {
	if len(pubKeys) == 0 {
		return errors.New("未配置可信 Ed25519 发布公钥")
	}
	if len(sumsRaw) == 0 {
		return errors.New("SHA256SUMS.txt 为空")
	}
	sig, err := DecodeEd25519Signature(sigRaw)
	if err != nil {
		return err
	}
	for _, pub := range pubKeys {
		if len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, sumsRaw, sig) {
			return nil
		}
	}
	return errors.New("SHA256SUMS.txt.sig 数字签名校验失败（清单可能被篡改或来源不可信）")
}

// SignManifest produces a standard base64-encoded Ed25519 signature (+ trailing newline) over sumsRaw.
func SignManifest(sumsRaw []byte, priv ed25519.PrivateKey) []byte {
	sig := ed25519.Sign(priv, sumsRaw)
	return []byte(base64.StdEncoding.EncodeToString(sig) + "\n")
}

// ParseChecksumsStrict parses SHA256SUMS.txt, rejecting malformed digests and duplicate asset names
// (case-insensitive on filenames to prevent ambiguous matches on Windows).
func ParseChecksumsStrict(sumsRaw []byte) (map[string]string, error) {
	out := make(map[string]string)
	seenLower := make(map[string]string)
	for lineNo, rawLine := range strings.Split(string(sumsRaw), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil, fmt.Errorf("SHA256SUMS.txt 第 %d 行格式无效", lineNo+1)
		}
		digest := strings.ToLower(strings.TrimSpace(fields[0]))
		if len(digest) != 64 {
			return nil, fmt.Errorf("SHA256SUMS.txt 第 %d 行 SHA-256 长度无效", lineNo+1)
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return nil, fmt.Errorf("SHA256SUMS.txt 第 %d 行 SHA-256 包含非十六进制字符", lineNo+1)
		}
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		if name == "" || strings.ContainsAny(name, `/\`) {
			return nil, fmt.Errorf("SHA256SUMS.txt 第 %d 行文件名无效：%q", lineNo+1, name)
		}
		lower := strings.ToLower(name)
		if prev, dup := seenLower[lower]; dup {
			return nil, fmt.Errorf("SHA256SUMS.txt 包含重复或冲突文件名条目：%q 与 %q", prev, name)
		}
		seenLower[lower] = name
		out[name] = digest
	}
	if len(out) == 0 {
		return nil, errors.New("SHA256SUMS.txt 未包含任何有效校验条目")
	}
	return out, nil
}
