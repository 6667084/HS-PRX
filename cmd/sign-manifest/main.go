// Command sign-manifest generates Ed25519 release signing keys, signs SHA256SUMS.txt into
// SHA256SUMS.txt.sig, and verifies manifest signatures using only the Go standard library.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/6667084/HS-PRX/internal/updater"
)

func main() {
	keygen := flag.Bool("keygen", false, "generate a new Ed25519 release signing keypair")
	verify := flag.Bool("verify", false, "verify -sig over -in using -pub")
	inPath := flag.String("in", "", "input manifest file path (e.g. SHA256SUMS.txt)")
	outPath := flag.String("out", "", "output signature file path (e.g. SHA256SUMS.txt.sig)")
	sigPath := flag.String("sig", "", "signature file path for -verify")
	pubKey := flag.String("pub", "", "Ed25519 public key (hex or base64) for -verify")
	outPriv := flag.String("out-key", "", "optional path to write generated private key (0600)")
	flag.Parse()

	if *keygen {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fatal(err)
		}
		pubHex := hex.EncodeToString(pub)
		privB64 := base64.StdEncoding.EncodeToString(priv)
		fmt.Printf("PUBLIC_KEY_HEX=%s\n", pubHex)
		if *outPriv != "" {
			if err := os.WriteFile(*outPriv, []byte(privB64+"\n"), 0o600); err != nil {
				fatal(err)
			}
			fmt.Fprintf(os.Stderr, "Private key written to %s (0600). Store its contents in GitHub Environment secret RELEASE_SIGNING_PRIVATE_KEY.\n", *outPriv)
		} else {
			fmt.Fprintf(os.Stderr, "PRIVATE_KEY_B64=%s\n", privB64)
		}
		return
	}

	if *verify {
		if *inPath == "" || *sigPath == "" || *pubKey == "" {
			fatal(errors.New("usage: sign-manifest -verify -in SHA256SUMS.txt -sig SHA256SUMS.txt.sig -pub <hex|base64>"))
		}
		sums, err := os.ReadFile(*inPath)
		if err != nil {
			fatal(err)
		}
		sig, err := os.ReadFile(*sigPath)
		if err != nil {
			fatal(err)
		}
		pub, err := updater.ParseEd25519PublicKey(*pubKey)
		if err != nil {
			fatal(err)
		}
		if err := updater.VerifyManifestSignature(sums, sig, []ed25519.PublicKey{pub}); err != nil {
			fatal(err)
		}
		fmt.Println("OK: Ed25519 manifest signature verified")
		return
	}

	if *inPath == "" || *outPath == "" {
		fatal(errors.New("usage: sign-manifest -in SHA256SUMS.txt -out SHA256SUMS.txt.sig (with RELEASE_SIGNING_PRIVATE_KEY env var)"))
	}
	rawKey := strings.TrimSpace(os.Getenv("RELEASE_SIGNING_PRIVATE_KEY"))
	if rawKey == "" {
		fatal(errors.New("RELEASE_SIGNING_PRIVATE_KEY environment variable is empty"))
	}
	priv, err := parsePrivateKey(rawKey)
	if err != nil {
		fatal(err)
	}
	sums, err := os.ReadFile(*inPath)
	if err != nil {
		fatal(err)
	}
	if _, err := updater.ParseChecksumsStrict(sums); err != nil {
		fatal(fmt.Errorf("refusing to sign invalid SHA256SUMS.txt: %w", err))
	}
	sig := updater.SignManifest(sums, priv)
	pub := priv.Public().(ed25519.PublicKey)
	if err := updater.VerifyManifestSignature(sums, sig, []ed25519.PublicKey{pub}); err != nil {
		fatal(fmt.Errorf("self-verify failed: %w", err))
	}
	if err := os.WriteFile(*outPath, sig, 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("Signed %s -> %s (pubkey=%s)\n", *inPath, *outPath, hex.EncodeToString(pub))
}

func parsePrivateKey(raw string) (ed25519.PrivateKey, error) {
	s := strings.TrimSpace(raw)
	decode := func(in string) []byte {
		if b, err := hex.DecodeString(in); err == nil && (len(b) == ed25519.PrivateKeySize || len(b) == ed25519.SeedSize) {
			return b
		}
		if b, err := base64.StdEncoding.DecodeString(in); err == nil && (len(b) == ed25519.PrivateKeySize || len(b) == ed25519.SeedSize) {
			return b
		}
		if b, err := base64.RawStdEncoding.DecodeString(in); err == nil && (len(b) == ed25519.PrivateKeySize || len(b) == ed25519.SeedSize) {
			return b
		}
		return nil
	}
	b := decode(s)
	switch len(b) {
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(b), nil
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(b), nil
	default:
		return nil, errors.New("RELEASE_SIGNING_PRIVATE_KEY must be a 32-byte seed or 64-byte Ed25519 private key in hex or base64")
	}
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "sign-manifest: %v\n", err)
	os.Exit(1)
}
