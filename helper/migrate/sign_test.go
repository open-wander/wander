// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/shoenig/test/must"
)

func signingKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must.NoError(t, err)
	return pub, priv
}

// encrypt encrypts plaintext to the recipient with age directly, as anyone
// who holds the recipient's public key can.
func encrypt(t *testing.T, plaintext []byte, r age.Recipient) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, r)
	must.NoError(t, err)
	_, err = w.Write(plaintext)
	must.NoError(t, err)
	must.NoError(t, w.Close())
	return buf.Bytes()
}

// envelope returns the decrypted content of an export file, signed with key
// when it is not nil.
func envelope(t *testing.T, e *Export, key ed25519.PrivateKey) []byte {
	t.Helper()
	var buf bytes.Buffer
	must.NoError(t, EncodeSigned(&buf, e, key))
	return buf.Bytes()
}

// forged returns an export that differs from sampleExport, as an attacker
// would write it to make push register a job of theirs.
func forged() *Export {
	e := sampleExport()
	e.Jobs = []Job{{Namespace: "default", ID: "attacker", JSON: []byte(`{"ID":"attacker"}`)}}
	e.count()
	return e
}

// withSignatureOf replaces the payload of a signed envelope with the payload
// of another export, keeping the original signature line.
func withSignatureOf(t *testing.T, signed []byte, e *Export) []byte {
	t.Helper()
	lines := bytes.SplitN(signed, []byte("\n"), 3)
	var payload bytes.Buffer
	must.NoError(t, Encode(&payload, e))
	return bytes.Join([][]byte{lines[0], lines[1], payload.Bytes()}, []byte("\n"))
}

// withoutContext signs the payload with plain Ed25519, without the export
// context string.
func withoutContext(t *testing.T, e *Export, key ed25519.PrivateKey) []byte {
	t.Helper()
	var payload bytes.Buffer
	must.NoError(t, Encode(&payload, e))
	sig := ed25519.Sign(key, payload.Bytes())
	return []byte(envelopeMagic + "\n" + sigEd25519 + base64.StdEncoding.EncodeToString(sig) + "\n" + payload.String())
}

func TestRead_Signatures(t *testing.T) {
	signer, signKey := signingKey(t)
	other, otherKey := signingKey(t)

	hybrid, err := age.GenerateHybridIdentity()
	must.NoError(t, err)
	keyRecip, keyID := hybrid.Recipient(), age.Identity(hybrid)
	passRecip := passphraseRecipient(t, "pass phrase")
	passID, err := PassphraseIdentity("pass phrase")
	must.NoError(t, err)

	signed := envelope(t, sampleExport(), signKey)

	cases := []struct {
		name      string
		plaintext []byte
		toKey     bool
		verify    ed25519.PublicKey
		err       error
		signed    bool
	}{
		{name: "key: valid signature", plaintext: signed, toKey: true, verify: signer, signed: true},
		{name: "key: signed with another key", plaintext: envelope(t, sampleExport(), otherKey), toKey: true,
			verify: signer, err: ErrSignature},
		{name: "key: verify key of another signer", plaintext: signed, toKey: true, verify: other, err: ErrSignature},
		{name: "key: no verify key", plaintext: signed, toKey: true, err: ErrVerifyKeyRequired},
		{name: "key: forged and unsigned", plaintext: envelope(t, forged(), nil), toKey: true,
			verify: signer, err: ErrUnsigned},
		{name: "key: forged with a signature copied from a real export", plaintext: withSignatureOf(t, signed, forged()),
			toKey: true, verify: signer, err: ErrSignature},
		{name: "key: forged and signed by the attacker", plaintext: envelope(t, forged(), otherKey), toKey: true,
			verify: signer, err: ErrSignature},
		{name: "key: signature without the export context", plaintext: withoutContext(t, sampleExport(), signKey),
			toKey: true, verify: signer, err: ErrSignature},
		{name: "passphrase: unsigned without verify key", plaintext: envelope(t, sampleExport(), nil)},
		{name: "passphrase: signed without verify key", plaintext: signed, signed: true},
		{name: "passphrase: signed with verify key", plaintext: signed, verify: signer, signed: true},
		{name: "passphrase: signed with another key", plaintext: envelope(t, sampleExport(), otherKey),
			verify: signer, err: ErrSignature},
		{name: "passphrase: unsigned with verify key", plaintext: envelope(t, sampleExport(), nil),
			verify: signer, err: ErrUnsigned},
		{name: "not an envelope", plaintext: []byte(`{"manifest":{}}`), err: ErrFormat},
		{name: "malformed signature line", plaintext: []byte(envelopeMagic + "\nsignature: ed25519 AAAA\n{}"),
			err: ErrFormat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recip, id := passRecip, age.Identity(passID)
			if tc.toKey {
				recip, id = keyRecip, keyID
			}
			e, err := Read(bytes.NewReader(encrypt(t, tc.plaintext, recip)), tc.verify, id)
			if tc.err != nil {
				must.ErrorIs(t, err, tc.err)
				must.Nil(t, e)
				return
			}
			must.NoError(t, err)
			must.Eq(t, tc.signed, e.Signed)
			must.Eq(t, sampleExport().Manifest.Counts, e.Manifest.Counts)
			must.Eq(t, FormatName, e.Manifest.Format)
		})
	}
}

func TestWriteFile_Signing(t *testing.T) {
	verify, sign := signingKey(t)
	hybrid, err := age.GenerateHybridIdentity()
	must.NoError(t, err)

	// An export to a public key is never written unsigned.
	out := filepath.Join(t.TempDir(), "export.age")
	must.ErrorIs(t, WriteFile(out, sampleExport(), nil, hybrid.Recipient()), ErrSigningKeyRequired)
	_, err = os.Stat(out)
	must.ErrorIs(t, err, os.ErrNotExist)

	// A signed export reads with the verify key, and the signature is inside
	// the encryption.
	must.NoError(t, WriteFile(out, sampleExport(), sign, hybrid.Recipient()))
	data, err := os.ReadFile(out)
	must.NoError(t, err)
	must.False(t, bytes.Contains(data, []byte("signature")))
	e, err := ReadFile(out, verify, hybrid)
	must.NoError(t, err)
	must.True(t, e.Signed)
}

func TestVerifyKey(t *testing.T) {
	pub, _ := signingKey(t)
	text := FormatVerifyKey(pub)
	must.StrHasPrefix(t, VerifyKeyPrefix, text)

	got, err := ParseVerifyKey("  " + text + "\n")
	must.NoError(t, err)
	must.Eq(t, pub, got)

	// One changed character is caught by the checksum.
	last := text[len(text)-5]
	swap := byte('a')
	if last == 'a' {
		swap = 'b'
	}
	typo := text[:len(text)-5] + string(swap) + text[len(text)-4:]

	for name, in := range map[string]string{
		"typo":         typo,
		"cut short":    text[:len(text)-3],
		"other prefix": "age1" + strings.TrimPrefix(text, VerifyKeyPrefix),
		"empty":        "",
		"upper case":   strings.ToUpper(text),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseVerifyKey(in)
			must.ErrorContains(t, err, "invalid verify key")
		})
	}
}

func TestSigningKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sign.txt")
	pub, err := WriteSigningKeyFile(path)
	must.NoError(t, err)

	info, err := os.Stat(path)
	must.NoError(t, err)
	must.Eq(t, os.FileMode(0o600), info.Mode().Perm())
	data, err := os.ReadFile(path)
	must.NoError(t, err)
	must.StrContains(t, string(data), "# verify key: "+FormatVerifyKey(pub))
	must.StrContains(t, string(data), SigningKeyPrefix)

	priv, err := ReadSigningKeyFile(path)
	must.NoError(t, err)
	must.Eq(t, pub, priv.Public().(ed25519.PublicKey))

	_, err = WriteSigningKeyFile(path)
	must.ErrorIs(t, err, ErrExists)

	// A broken key is refused without quoting it.
	broken := filepath.Join(dir, "broken.txt")
	must.NoError(t, os.WriteFile(broken, []byte(SigningKeyPrefix+"BROKENKEYMATERIAL\n"), 0o600))
	_, err = ReadSigningKeyFile(broken)
	must.Error(t, err)
	must.StrNotContains(t, err.Error(), "BROKENKEYMATERIAL")

	// A verify key or an age identity is not a signing key.
	wrong := filepath.Join(dir, "wrong.txt")
	must.NoError(t, os.WriteFile(wrong, []byte(FormatVerifyKey(pub)+"\n"), 0o600))
	_, err = ReadSigningKeyFile(wrong)
	must.ErrorContains(t, err, "no valid signing key")
}

func TestReadPrivateFile(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		mode os.FileMode
		err  error
	}{
		{"owner only", 0o600, nil},
		{"owner read only", 0o400, nil},
		{"group readable", 0o640, ErrFileMode},
		{"world readable", 0o604, ErrFileMode},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && tc.err != nil {
				t.Skip("Windows has no group and other permission bits")
			}
			path := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "-"))
			must.NoError(t, os.WriteFile(path, []byte("secret\n"), 0o600))
			must.NoError(t, os.Chmod(path, tc.mode))
			data, err := ReadPrivateFile(path)
			if tc.err != nil {
				must.ErrorIs(t, err, tc.err)
				must.ErrorContains(t, err, "chmod 600")
				return
			}
			must.NoError(t, err)
			must.Eq(t, "secret\n", string(data))
		})
	}

	big := filepath.Join(dir, "big")
	must.NoError(t, os.WriteFile(big, make([]byte, maxPrivateFile+1), 0o600))
	_, err := ReadPrivateFile(big)
	must.ErrorContains(t, err, "larger than")

	_, err = ReadPrivateFile(dir)
	must.Error(t, err)
}

func TestPayloadCap(t *testing.T) {
	plain := envelope(t, sampleExport(), nil)
	t.Cleanup(func() { maxPayload = MaxPayloadSize })
	maxPayload = int64(len(plain)) - 1

	recip := passphraseRecipient(t, "pass phrase")
	id, err := PassphraseIdentity("pass phrase")
	must.NoError(t, err)

	// Push refuses a file whose content is over the cap.
	_, err = Read(bytes.NewReader(encrypt(t, plain, recip)), nil, id)
	must.ErrorIs(t, err, ErrTooLarge)

	// Export refuses to write one, and leaves nothing behind.
	dir := t.TempDir()
	err = WriteFile(filepath.Join(dir, "export.age"), sampleExport(), nil, recip)
	must.ErrorIs(t, err, ErrTooLarge)
	entries, err := os.ReadDir(dir)
	must.NoError(t, err)
	must.SliceEmpty(t, entries)

	// At the cap, the file still reads.
	maxPayload = int64(len(plain))
	_, err = Read(bytes.NewReader(encrypt(t, plain, recip)), nil, id)
	must.NoError(t, err)
}
