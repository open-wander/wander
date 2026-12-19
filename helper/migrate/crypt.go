// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"filippo.io/age"
)

// ErrExists is returned when the output or identity file already exists. An
// export or a private key is never overwritten.
var ErrExists = errors.New("file already exists")

// testHookBeforeRename lets a test inspect the directory while the temporary
// file is complete but not yet renamed.
var testHookBeforeRename func(tmpPath string)

// PassphraseRecipient encrypts to a passphrase. age derives the key with
// scrypt; Wander adds no cryptography of its own.
func PassphraseRecipient(passphrase string) (age.Recipient, error) {
	if passphrase == "" {
		return nil, errors.New("the passphrase is empty")
	}
	return age.NewScryptRecipient(passphrase)
}

// PassphraseIdentity decrypts a file encrypted to a passphrase.
func PassphraseIdentity(passphrase string) (age.Identity, error) {
	if passphrase == "" {
		return nil, errors.New("the passphrase is empty")
	}
	return age.NewScryptIdentity(passphrase)
}

// ParseRecipient parses a public key to encrypt to. A hybrid post-quantum key
// (age1pq1...), as keygen writes, is preferred. A plain X25519 key (age1...)
// is still accepted, so that an operator who already holds an age key pair
// can use it; age marks that key type deprecated because it is not
// post-quantum, and it is only parsed here for that reason.
func ParseRecipient(s string) (age.Recipient, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "age1pq1") {
		r, err := age.ParseHybridRecipient(s)
		if err != nil {
			return nil, fmt.Errorf("invalid recipient public key: %w", err)
		}
		return r, nil
	}
	r, err := age.ParseX25519Recipient(s)
	if err != nil {
		return nil, fmt.Errorf("invalid recipient public key: %w", err)
	}
	return r, nil
}

// ParseIdentities reads private keys, one per line, with "#" comments, as
// keygen and age-keygen write them. Hybrid and X25519 identities are both
// accepted, so that push can decrypt a file encrypted to either kind of
// public key.
func ParseIdentities(r io.Reader) ([]age.Identity, error) {
	ids, err := age.ParseIdentities(r)
	if err != nil {
		// A parse error may point at a line holding key material, so only
		// a fixed message is returned.
		return nil, errors.New("the identity file holds no valid age identity")
	}
	return ids, nil
}

// ReadIdentityFile reads a private key file with ParseIdentities.
func ReadIdentityFile(path string) ([]age.Identity, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	return ParseIdentities(bytes.NewReader(data))
}

// WriteIdentityFile creates a new hybrid post-quantum key pair
// (ML-KEM-768 with X25519) and writes the private key to path with mode
// 0600, in the layout age-keygen uses. It refuses to replace an existing file.
func WriteIdentityFile(path string) (*age.HybridRecipient, error) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, err
	}
	content := fmt.Sprintf("# created: %s\n# public key: %s\n%s\n",
		time.Now().UTC().Format(time.RFC3339), id.Recipient(), id)
	if err := writeNewPrivateFile(path, content); err != nil {
		return nil, err
	}
	return id.Recipient(), nil
}

// CheckOutput refuses a path where an export cannot be written: one that
// exists, or whose directory does not. The command calls it before the source
// is read, so that a long export does not end in a refusal; WriteFile calls it
// again when it writes.
func CheckOutput(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%w: %s", ErrExists, path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(path)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("the directory of the output file does not exist: %s", dir)
	}
	return nil
}

// MaxPayloadSize caps the decrypted content of an export file. Push holds
// the whole content in memory, and decodes it, before it acts on any of it,
// so an unbounded file could exhaust the memory of the machine running push.
// 512 MiB is far above the configuration and jobs of any cluster the tools
// are meant for (a variable is at most 64 KiB, a job typically a few tens of
// KiB with its job file), and export refuses to write a file over the cap,
// so a file push refuses was not written by export.
const MaxPayloadSize = 512 << 20

// maxPayload is MaxPayloadSize, lowered by tests.
var maxPayload int64 = MaxPayloadSize

// ErrTooLarge is returned for an export over MaxPayloadSize.
var ErrTooLarge = fmt.Errorf("the decrypted export is larger than the %d MiB limit", MaxPayloadSize>>20)

// WriteFile signs the export with key, encrypts it to the recipients and
// writes it to path. key may be nil only when the recipient is a passphrase:
// anyone holding a public key can encrypt to it, so a file encrypted to one
// is only trusted when it is signed.
//
// The plaintext is only ever in memory: it is streamed through the age writer
// into a temporary file in the target directory, created with mode 0600, and
// that file is renamed into place once it is complete. A failed write removes
// the temporary file.
func WriteFile(path string, e *Export, key ed25519.PrivateKey, recipients ...age.Recipient) (err error) {
	if len(recipients) == 0 {
		return errors.New("no recipient to encrypt to")
	}
	if key == nil {
		for _, r := range recipients {
			if _, ok := r.(*age.ScryptRecipient); !ok {
				return ErrSigningKeyRequired
			}
		}
	}
	path = filepath.Clean(path)
	if err := CheckOutput(path); err != nil {
		return err
	}
	var plain bytes.Buffer
	if err := EncodeSigned(&plain, e, key); err != nil {
		return fmt.Errorf("write export: %w", err)
	}
	if int64(plain.Len()) > maxPayload {
		return fmt.Errorf("%w (it is %d MiB); push would refuse it, so it is not written",
			ErrTooLarge, plain.Len()>>20)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	// CreateTemp already uses 0600; set it again so the mode does not depend
	// on that detail.
	if err = tmp.Chmod(0o600); err != nil {
		return err
	}

	w, err := age.Encrypt(tmp, recipients...)
	if err != nil {
		return fmt.Errorf("start encryption: %w", err)
	}
	if _, err = w.Write(plain.Bytes()); err != nil {
		return fmt.Errorf("write export: %w", err)
	}
	// Close writes the final authenticated chunk; without it the file would
	// fail to decrypt.
	if err = w.Close(); err != nil {
		return fmt.Errorf("finish encryption: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if testHookBeforeRename != nil {
		testHookBeforeRename(tmpPath)
	}
	return os.Rename(tmpPath, path)
}

// Read decrypts an export, checks its signature against verify, and decodes
// it. verify may be nil only for a file encrypted to a passphrase; a file
// encrypted to a public key is refused without it, and a file that is
// unsigned or whose signature fails is refused whenever verify is given.
//
// age authenticates the header and every 64 KiB chunk of the payload, and
// marks the last chunk, so a changed, truncated or extended file fails to
// decrypt. Because a chunk is released before later chunks are checked, Read
// decrypts the whole file, and verifies the signature, before it decodes
// anything: an export that Read returns has been verified completely, and
// push can act on it.
func Read(r io.Reader, verify ed25519.PublicKey, identities ...age.Identity) (*Export, error) {
	// The header is read once to learn the kind of encryption, and replayed
	// to age from the copy.
	var header bytes.Buffer
	enc, err := DetectEncryption(io.TeeReader(r, &header))
	if err != nil {
		return nil, err
	}
	if enc == EncryptedToKey && verify == nil {
		return nil, ErrVerifyKeyRequired
	}
	dr, err := age.Decrypt(io.MultiReader(&header, r), identities...)
	if err != nil {
		return nil, decryptError(err)
	}
	plain, err := io.ReadAll(io.LimitReader(dr, maxPayload+1))
	if err != nil {
		return nil, decryptError(err)
	}
	if int64(len(plain)) > maxPayload {
		return nil, ErrTooLarge
	}
	payload, sig, err := openEnvelope(plain)
	if err != nil {
		return nil, err
	}
	if err := verifyPayload(enc, payload, sig, verify); err != nil {
		return nil, err
	}
	e, err := Decode(bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	e.Signed = sig != nil
	return e, nil
}

// ReadFile opens path and calls Read.
func ReadFile(path string, verify ed25519.PublicKey, identities ...age.Identity) (*Export, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Read(f, verify, identities...)
}

// ErrDecrypt is returned when the file cannot be decrypted with the given
// passphrase or key, or has been changed.
var ErrDecrypt = errors.New("the file cannot be decrypted: wrong passphrase or key, or the file has been changed")

func decryptError(err error) error {
	return fmt.Errorf("%w (%v)", ErrDecrypt, err)
}

// Encryption says how an export file is encrypted, so that push asks for the
// right secret before it tries to decrypt.
type Encryption int

const (
	// EncryptedToKey means the file was encrypted to one or more public keys
	// and needs an identity file.
	EncryptedToKey Encryption = iota + 1

	// EncryptedToPassphrase means the file was encrypted to a passphrase.
	EncryptedToPassphrase
)

// maxHeaderLines bounds the header scan. A hybrid post-quantum stanza is
// about twenty lines; a file with this many header lines is not an export.
const maxHeaderLines = 4096

// DetectEncryption reads the age header and reports whether the file is
// encrypted to a passphrase or to a key. The header is plain text and names
// the kind of each recipient stanza; age allows a passphrase (scrypt) stanza
// only on its own. Only the header is read; nothing is decrypted or verified
// here, which Read still does in full.
func DetectEncryption(r io.Reader) (Encryption, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	if !sc.Scan() || sc.Text() != "age-encryption.org/v1" {
		return 0, fmt.Errorf("%w (not an age-encrypted file)", ErrDecrypt)
	}
	enc := EncryptedToKey
	for range maxHeaderLines {
		if !sc.Scan() {
			break
		}
		line := sc.Text()
		if strings.HasPrefix(line, "---") {
			return enc, nil
		}
		if args, ok := strings.CutPrefix(line, "-> "); ok {
			if typ, _, _ := strings.Cut(args, " "); typ == "scrypt" {
				enc = EncryptedToPassphrase
			}
		}
	}
	return 0, fmt.Errorf("%w (the age header is incomplete)", ErrDecrypt)
}

// DetectFileEncryption opens path and calls DetectEncryption.
func DetectFileEncryption(path string) (Encryption, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return DetectEncryption(f)
}
