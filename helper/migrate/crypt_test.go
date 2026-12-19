// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/shoenig/test/must"
)

const plaintextMarker = "PLAINTEXT-MARKER-must-never-reach-disk"

// sampleExport is large enough to span several age chunks, so that a check of
// the file on disk covers more than the first chunk.
func sampleExport() *Export {
	big := strings.Repeat(plaintextMarker, 8000)
	v, _ := json.Marshal(map[string]any{"Path": "app/db", "Items": map[string]string{"password": big}})
	e := &Export{
		Manifest: Manifest{
			SourceAddress: "https://nomad.example:4646",
			SourceVersion: "2.0.6",
			ExportedAt:    time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
		},
		Variables: []json.RawMessage{v},
		Tokens:    []Token{{Name: "deployer", Type: "client", Policies: []string{}, Roles: []string{}}},
	}
	e.count()
	return e
}

func passphraseRecipient(t *testing.T, p string) age.Recipient {
	t.Helper()
	r, err := PassphraseRecipient(p)
	must.NoError(t, err)
	// The default work factor makes every test take about a second.
	r.(*age.ScryptRecipient).SetWorkFactor(10)
	return r
}

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()

	// Hybrid post-quantum key pair, as keygen writes it.
	hybridPath := filepath.Join(dir, "hybrid.txt")
	hybridPub, err := WriteIdentityFile(hybridPath)
	must.NoError(t, err)
	must.StrHasPrefix(t, "age1pq1", hybridPub.String())
	hybridIDs, err := ReadIdentityFile(hybridPath)
	must.NoError(t, err)
	hybridRecip, err := ParseRecipient(hybridPub.String())
	must.NoError(t, err)

	// A plain X25519 key pair, as an operator may already hold from
	// age-keygen. age marks the type deprecated; it is generated here only to
	// prove the fallback keeps working.
	x, err := age.GenerateX25519Identity()
	must.NoError(t, err)
	xPath := filepath.Join(dir, "x25519.txt")
	must.NoError(t, os.WriteFile(xPath, []byte("# public key: "+x.Recipient().String()+"\n"+x.String()+"\n"), 0o600))
	xIDs, err := ReadIdentityFile(xPath)
	must.NoError(t, err)
	xRecip, err := ParseRecipient(x.Recipient().String())
	must.NoError(t, err)

	passID, err := PassphraseIdentity("correct horse battery staple")
	must.NoError(t, err)
	verify, sign := signingKey(t)

	cases := []struct {
		name      string
		recipient age.Recipient
		ids       []age.Identity
	}{
		{"passphrase", passphraseRecipient(t, "correct horse battery staple"), []age.Identity{passID}},
		{"hybrid key pair", hybridRecip, hybridIDs},
		{"x25519 key pair", xRecip, xIDs},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "export.age")
			want := sampleExport()
			must.NoError(t, WriteFile(out, want, sign, tc.recipient))

			got, err := ReadFile(out, verify, tc.ids...)
			must.NoError(t, err)
			must.Eq(t, FormatName, got.Manifest.Format)
			must.Eq(t, FormatVersion, got.Manifest.FormatVersion)
			must.Eq(t, want.Manifest, got.Manifest)
			must.Eq(t, string(want.Variables[0]), string(got.Variables[0]))
			must.Eq(t, want.Tokens, got.Tokens)
		})
	}
}

func TestRead_Fails(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "export.age")
	must.NoError(t, WriteFile(out, sampleExport(), nil, passphraseRecipient(t, "right passphrase")))
	data, err := os.ReadFile(out)
	must.NoError(t, err)
	right, err := PassphraseIdentity("right passphrase")
	must.NoError(t, err)
	wrong, err := PassphraseIdentity("wrong passphrase")
	must.NoError(t, err)
	otherKey, err := age.GenerateHybridIdentity()
	must.NoError(t, err)

	flip := func(i int) []byte {
		b := bytes.Clone(data)
		b[i] ^= 0x01
		return b
	}
	cases := []struct {
		name string
		data []byte
		id   age.Identity
	}{
		{"wrong passphrase", data, wrong},
		{"wrong key", data, otherKey},
		{"changed byte in the first chunk", flip(len(data) / 4), right},
		{"changed byte in the last chunk", flip(len(data) - 2), right},
		{"truncated", data[:len(data)-100], right},
		{"extended", append(bytes.Clone(data), 0), right},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Read(bytes.NewReader(tc.data), nil, tc.id)
			must.ErrorIs(t, err, ErrDecrypt)
			must.StrNotContains(t, err.Error(), "passphrase\"")
		})
	}

	// The unchanged file still reads, so the failures above come from the
	// changes and not from the setup.
	_, err = Read(bytes.NewReader(data), nil, right)
	must.NoError(t, err)
}

func TestDecode_RefusesOtherFormats(t *testing.T) {
	cases := []struct{ name, doc string }{
		{"not json", "hello"},
		{"other format", `{"manifest":{"format":"something","format_version":1}}`},
		{"newer version", `{"manifest":{"format":"wander-migrate-export","format_version":99}}`},
		{"no version", `{"manifest":{"format":"wander-migrate-export"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode(strings.NewReader(tc.doc))
			must.ErrorIs(t, err, ErrFormat)
		})
	}
}

func TestEncode_ManifestComesFirst(t *testing.T) {
	var buf bytes.Buffer
	must.NoError(t, Encode(&buf, sampleExport()))
	must.True(t, strings.HasPrefix(buf.String(), `{"manifest":{"format":"wander-migrate-export","format_version":1,`))
}

// TestWriteFile_NoPlaintextOnDisk checks the directory while the temporary
// file is complete but not renamed, and again afterwards.
func TestWriteFile_NoPlaintextOnDisk(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "export.age")

	scan := func(stage string) int {
		entries, err := os.ReadDir(dir)
		must.NoError(t, err)
		for _, ent := range entries {
			p := filepath.Join(dir, ent.Name())
			info, err := os.Stat(p)
			must.NoError(t, err)
			must.Eq(t, os.FileMode(0o600), info.Mode().Perm(), must.Sprintf("%s: mode of %s", stage, ent.Name()))
			b, err := os.ReadFile(p)
			must.NoError(t, err)
			must.True(t, bytes.HasPrefix(b, []byte("age-encryption.org/v1\n")), must.Sprintf("%s: %s is not age", stage, ent.Name()))
			must.False(t, bytes.Contains(b, []byte(plaintextMarker)), must.Sprintf("%s: plaintext in %s", stage, ent.Name()))
			must.False(t, bytes.Contains(b, []byte("manifest")), must.Sprintf("%s: plaintext in %s", stage, ent.Name()))
		}
		return len(entries)
	}

	hooked := false
	testHookBeforeRename = func(tmp string) {
		hooked = true
		must.Eq(t, dir, filepath.Dir(tmp))
		must.Eq(t, 1, scan("during"))
	}
	t.Cleanup(func() { testHookBeforeRename = nil })

	must.NoError(t, WriteFile(out, sampleExport(), nil, passphraseRecipient(t, "pass phrase")))
	must.True(t, hooked)
	must.Eq(t, 1, scan("after"))
	_, err := os.Stat(out)
	must.NoError(t, err)
}

func TestWriteFile_RefusesExistingAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "export.age")
	must.NoError(t, os.WriteFile(out, []byte("keep"), 0o600))

	err := WriteFile(out, sampleExport(), nil, passphraseRecipient(t, "pass phrase"))
	must.ErrorIs(t, err, ErrExists)
	b, err := os.ReadFile(out)
	must.NoError(t, err)
	must.Eq(t, "keep", string(b))

	// A write that fails part way leaves no temporary file behind.
	out2 := filepath.Join(dir, "second.age")
	_, sign := signingKey(t)
	err = WriteFile(out2, sampleExport(), sign, failingRecipient{})
	must.Error(t, err)
	entries, err := os.ReadDir(dir)
	must.NoError(t, err)
	must.Len(t, 1, entries)
}

type failingRecipient struct{}

func (failingRecipient) Wrap([]byte) ([]*age.Stanza, error) { return nil, os.ErrInvalid }

func TestWriteIdentityFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key.txt")
	pub, err := WriteIdentityFile(path)
	must.NoError(t, err)

	info, err := os.Stat(path)
	must.NoError(t, err)
	must.Eq(t, os.FileMode(0o600), info.Mode().Perm())

	b, err := os.ReadFile(path)
	must.NoError(t, err)
	must.StrContains(t, string(b), "# public key: "+pub.String())
	must.StrContains(t, string(b), "AGE-SECRET-KEY-PQ-1")

	_, err = WriteIdentityFile(path)
	must.ErrorIs(t, err, ErrExists)
}

func TestParseRecipient(t *testing.T) {
	hybrid, err := age.GenerateHybridIdentity()
	must.NoError(t, err)
	x, err := age.GenerateX25519Identity()
	must.NoError(t, err)

	cases := []struct {
		name   string
		in     string
		hybrid bool
		ok     bool
	}{
		{"hybrid", "  " + hybrid.Recipient().String() + "\n", true, true},
		{"x25519 fallback", x.Recipient().String(), false, true},
		{"not a key", "not-a-key", false, false},
		{"broken hybrid", "age1pq1qqqq", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := ParseRecipient(tc.in)
			if !tc.ok {
				must.Error(t, err)
				return
			}
			must.NoError(t, err)
			_, isHybrid := r.(*age.HybridRecipient)
			must.Eq(t, tc.hybrid, isHybrid)
		})
	}
	_, err = PassphraseRecipient("")
	must.Error(t, err)
}

func TestParseIdentities_HidesKeyMaterial(t *testing.T) {
	_, err := ParseIdentities(strings.NewReader("AGE-SECRET-KEY-PQ-1BROKENKEYMATERIAL\n"))
	must.Error(t, err)
	must.StrNotContains(t, err.Error(), "BROKENKEYMATERIAL")
}
