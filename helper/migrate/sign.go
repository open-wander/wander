// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// age encrypts but does not authenticate the sender: anyone who holds a
// recipient's public key can write a file that decrypts with its private key.
// An export can create variables and register jobs on the target, so a file
// encrypted to a key is only trusted when it carries an Ed25519 signature
// that the operator's verify key accepts. Ed25519 is classical rather than
// post-quantum; that is acceptable here because a signature, unlike the
// encryption, is not exposed to an attacker who stores files now to break
// them later, and only has to hold until the push.

const (
	// VerifyKeyPrefix starts the text form of a public verify key. The rest
	// is the 32-byte Ed25519 public key and a 4-byte checksum in lowercase
	// unpadded base32, so a key mistyped or cut short is refused rather
	// than read as another key.
	VerifyKeyPrefix = "wander-verify1"

	// SigningKeyPrefix starts the text form of a private signing key: the
	// 32-byte Ed25519 seed and a checksum in uppercase unpadded base32.
	SigningKeyPrefix = "WANDER-SIGN-KEY-1"

	// envelopeMagic is the first line of the decrypted content. It names
	// the layout of the lines that follow, which is versioned separately
	// from the export document itself.
	envelopeMagic = "wander-migrate-export/1"

	// signatureContext binds a signature to export payloads (Ed25519ctx,
	// RFC 8032), so that a signature made with the same key for any other
	// purpose never verifies as an export signature, nor the other way round.
	signatureContext = "wander-migrate-export/1 payload signature"

	sigPrefix   = "signature: "
	sigNone     = sigPrefix + "none"
	sigEd25519  = sigPrefix + "ed25519 "
	checksumLen = 4
)

var (
	// ErrUnsigned is returned for a file that carries no signature where one
	// is required.
	ErrUnsigned = errors.New("the export is not signed")

	// ErrSignature is returned when the signature does not verify with the
	// verify key given: the file was signed with another key, or its
	// content was changed or written by someone else.
	ErrSignature = errors.New("the signature of the export does not verify with the given verify key: " +
		"it was signed with another key, or written by someone else")

	// ErrVerifyKeyRequired is returned for a file encrypted to a public key
	// when no verify key is given.
	ErrVerifyKeyRequired = errors.New("the export is encrypted to a public key, which anyone holding that key " +
		"can do, so it is only trusted with a valid signature: give the verify key of the signer")

	// ErrSigningKeyRequired is returned when an export would be encrypted
	// to a public key without a signing key.
	ErrSigningKeyRequired = errors.New("an export encrypted to a public key must be signed, because anyone " +
		"holding the public key could otherwise write a file push would accept")

	// ErrFileMode is returned for a private file that group or others can
	// read.
	ErrFileMode = errors.New("the file is readable by group or others")
)

var (
	verifyEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)
	signEncoding   = base32.StdEncoding.WithPadding(base32.NoPadding)
)

func keyChecksum(prefix string, key []byte) []byte {
	sum := sha256.Sum256(append([]byte(prefix), key...))
	return sum[:checksumLen]
}

func encodeKey(prefix string, enc *base32.Encoding, key []byte) string {
	return prefix + enc.EncodeToString(append(bytes.Clone(key), keyChecksum(prefix, key)...))
}

// decodeKey reverses encodeKey. Its errors never quote the input, which may
// be a private key.
func decodeKey(prefix string, enc *base32.Encoding, s string, size int) ([]byte, error) {
	rest, ok := strings.CutPrefix(s, prefix)
	if !ok {
		return nil, fmt.Errorf("it does not start with %s", prefix)
	}
	raw, err := enc.DecodeString(rest)
	if err != nil || len(raw) != size+checksumLen {
		return nil, errors.New("it is not a complete key")
	}
	key, sum := raw[:size], raw[size:]
	if !bytes.Equal(sum, keyChecksum(prefix, key)) {
		return nil, errors.New("its checksum does not match; it was changed or mistyped")
	}
	return key, nil
}

// FormatVerifyKey returns the text form of a public verify key.
func FormatVerifyKey(pub ed25519.PublicKey) string {
	return encodeKey(VerifyKeyPrefix, verifyEncoding, pub)
}

// ParseVerifyKey parses the text form of a public verify key.
func ParseVerifyKey(s string) (ed25519.PublicKey, error) {
	key, err := decodeKey(VerifyKeyPrefix, verifyEncoding, strings.TrimSpace(s), ed25519.PublicKeySize)
	if err != nil {
		return nil, fmt.Errorf("invalid verify key: %w", err)
	}
	return ed25519.PublicKey(key), nil
}

// WriteSigningKeyFile creates a new Ed25519 signing key and writes it to
// path with mode 0600, in the same layout as the identity file: comments with
// the creation time and the public verify key, then the private key. It
// refuses to replace an existing file.
func WriteSigningKeyFile(path string) (ed25519.PublicKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	content := fmt.Sprintf("# created: %s\n# verify key: %s\n%s\n",
		time.Now().UTC().Format(time.RFC3339), FormatVerifyKey(pub),
		encodeKey(SigningKeyPrefix, signEncoding, priv.Seed()))
	if err := writeNewPrivateFile(path, content); err != nil {
		return nil, err
	}
	return pub, nil
}

// writeNewPrivateFile writes content to a new file with mode 0600 and
// removes the file again if the write fails.
func writeNewPrivateFile(path, content string) error {
	path = filepath.Clean(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s", ErrExists, path)
		}
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// ReadSigningKeyFile reads a signing key file that WriteSigningKeyFile
// wrote. Like ReadPrivateFile, it refuses a file that group or others can
// read. No error quotes the file.
func ReadSigningKeyFile(path string) (ed25519.PrivateKey, error) {
	data, err := ReadPrivateFile(path)
	if err != nil {
		return nil, err
	}
	var seed []byte
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if seed != nil {
			return nil, errors.New("the signing key file holds more than one key")
		}
		if seed, err = decodeKey(SigningKeyPrefix, signEncoding, line, ed25519.SeedSize); err != nil {
			return nil, fmt.Errorf("the signing key file holds no valid signing key: %w", err)
		}
	}
	if seed == nil {
		return nil, errors.New("the signing key file holds no signing key")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// maxPrivateFile bounds what ReadPrivateFile reads: a token or a key is a
// line, and a large file at that path is a mistake.
const maxPrivateFile = 64 * 1024

// ReadPrivateFile reads a file that holds a secret, such as a token or a
// private key. On Unix it refuses a file that group or others can read, so
// that a secret left readable to other users is noticed before it is used.
// The mode is taken from the open file, so it is the mode of what is read.
func ReadPrivateFile(path string) ([]byte, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	// Windows has no group and other permission bits to check.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o044 != 0 {
		return nil, fmt.Errorf("%w: %s has mode %04o; restrict it with 'chmod 600 %s'",
			ErrFileMode, path, info.Mode().Perm(), path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPrivateFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPrivateFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, maxPrivateFile)
	}
	return data, nil
}

// EncodeSigned writes the decrypted content of an export file: a line naming
// the layout, a line with the signature of the payload or "none" when key is
// nil, and the payload, which is the export as Encode writes it. The
// signature covers the whole payload, manifest and objects.
func EncodeSigned(w io.Writer, e *Export, key ed25519.PrivateKey) error {
	var payload bytes.Buffer
	if err := Encode(&payload, e); err != nil {
		return err
	}
	sigLine := sigNone
	if key != nil {
		sig, err := key.Sign(nil, payload.Bytes(), &ed25519.Options{Context: signatureContext})
		if err != nil {
			return fmt.Errorf("sign the export: %w", err)
		}
		sigLine = sigEd25519 + base64.StdEncoding.EncodeToString(sig)
	}
	if _, err := io.WriteString(w, envelopeMagic+"\n"+sigLine+"\n"); err != nil {
		return err
	}
	_, err := w.Write(payload.Bytes())
	return err
}

// openEnvelope splits the decrypted content into the payload and the
// signature, which is nil for an unsigned file.
func openEnvelope(plain []byte) (payload, sig []byte, err error) {
	magic, rest, ok := bytes.Cut(plain, []byte("\n"))
	if !ok || string(magic) != envelopeMagic {
		return nil, nil, ErrFormat
	}
	sigLine, payload, ok := bytes.Cut(rest, []byte("\n"))
	if !ok {
		return nil, nil, ErrFormat
	}
	switch s := string(sigLine); {
	case s == sigNone:
		return payload, nil, nil
	case strings.HasPrefix(s, sigEd25519):
		sig, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, sigEd25519))
		if err != nil || len(sig) != ed25519.SignatureSize {
			return nil, nil, fmt.Errorf("%w: the signature line is malformed", ErrFormat)
		}
		return payload, sig, nil
	}
	return nil, nil, fmt.Errorf("%w: the signature line is malformed", ErrFormat)
}

// verifyPayload applies the signature rules: a file encrypted to a key must
// carry a signature that verifies with verify; a file encrypted to a
// passphrase may be unsigned, unless a verify key is given, in which case
// its signature must verify.
func verifyPayload(enc Encryption, payload, sig []byte, verify ed25519.PublicKey) error {
	if verify == nil {
		if enc == EncryptedToKey {
			return ErrVerifyKeyRequired
		}
		return nil
	}
	if sig == nil {
		return ErrUnsigned
	}
	if ed25519.VerifyWithOptions(verify, payload, sig, &ed25519.Options{Context: signatureContext}) != nil {
		return ErrSignature
	}
	return nil
}
