// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Identity Token Tests
//
// Project: Wander
//
// Covers reading a workload identity token's expiry, deciding whether a token
// can be used to log in, and waiting until one can.
// -------------------------------------------------------------------------------

package identitytoken

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// testToken signs a token with a throwaway Ed25519 key that expires at exp, or
// carries no exp when exp is the zero time.
func testToken(t *testing.T, exp time.Time) string {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	must.NoError(t, err)
	claims := jwt.RegisteredClaims{Subject: "test"}
	if !exp.IsZero() {
		claims.ExpiresAt = jwt.NewNumericDate(exp)
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(key)
	must.NoError(t, err)
	return signed
}

// -------------------------------------------------------------------------
// EXPIRY AND USABLE
// -------------------------------------------------------------------------

// TestExpiry reads the expiry of tokens with and without exp, and of text that
// is not a token. Only the first has a non-zero expiry.
func TestExpiry(t *testing.T) {
	ci.Parallel(t)

	exp := time.Now().Add(time.Hour).Truncate(time.Second)
	must.Eq(t, exp.Unix(), Expiry(testToken(t, exp)).Unix())
	must.True(t, Expiry(testToken(t, time.Time{})).IsZero())
	must.True(t, Expiry("not-a-token").IsZero())
}

// TestUsable decides whether tokens can be used to log in. A token that parses
// and has no exp, or an exp more than the margin away, is usable; an empty,
// unreadable or expired one, or one that expires within the margin, is not.
func TestUsable(t *testing.T) {
	ci.Parallel(t)

	now := time.Now()
	cases := []struct {
		name  string
		token string
		want  bool
	}{
		{name: "future exp", token: testToken(t, now.Add(time.Hour)), want: true},
		{name: "exp just past the margin", token: testToken(t, now.Add(usableMargin+5*time.Second)), want: true},
		{name: "exp within the margin", token: testToken(t, now.Add(usableMargin-5*time.Second))},
		{name: "no exp", token: testToken(t, time.Time{}), want: true},
		{name: "expired", token: testToken(t, now.Add(-time.Hour))},
		{name: "empty"},
		{name: "unreadable", token: "not-a-token"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, Usable(tc.token, now))
		})
	}
}

// -------------------------------------------------------------------------
// WAIT
// -------------------------------------------------------------------------

// TestWait polls a source that has no usable token for its first two reads.
// Wait returns the token on the third read after calling onWait twice, and
// returns the context's error when the context ends first.
func TestWait(t *testing.T) {
	ci.Parallel(t)

	good := testToken(t, time.Now().Add(time.Hour))
	reads := 0
	get := func() string {
		reads++
		if reads < 3 {
			return ""
		}
		return good
	}
	var waits []int
	backoff := func(int) time.Duration { return time.Millisecond }

	token, err := Wait(context.Background(), get, backoff, func(attempt int) { waits = append(waits, attempt) })
	must.NoError(t, err)
	must.Eq(t, good, token)
	must.Eq(t, []int{0, 1}, waits)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Wait(ctx, func() string { return "" }, backoff, func(int) {})
	must.ErrorIs(t, err, context.Canceled)
}
