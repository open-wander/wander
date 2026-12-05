// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Identity Token Helpers
//
// Project: Wander
//
// Reads a workload identity token's expiry without verifying it, decides
// whether a token can be used to log in to a service such as Vault, and waits
// until one can. The tokens come from the servers through the client, so they
// are not verified here.
// -------------------------------------------------------------------------------

package identitytoken

import (
	"context"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/open-wander/wander/helper"
)

// -------------------------------------------------------------------------
// TOKENS
// -------------------------------------------------------------------------

// usableMargin is how much life a token must have left to be used for a login,
// so it cannot expire on its way to the service or within a small clock skew.
const usableMargin = 10 * time.Second

// Expiry reads a token's expiry without verifying it. It returns the zero time
// when the token has no expiry or cannot be read.
func Expiry(token string) time.Time {
	claims := &jwt.RegisteredClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil || claims.ExpiresAt == nil {
		return time.Time{}
	}
	return claims.ExpiresAt.Time
}

// Usable reports whether a token can be used to log in at now: it parses, and
// it either has no expiry or expires more than usableMargin after now.
func Usable(token string, now time.Time) bool {
	if token == "" {
		return false
	}
	claims := &jwt.RegisteredClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil {
		return false
	}
	return claims.ExpiresAt == nil || claims.ExpiresAt.Time.After(now.Add(usableMargin))
}

// -------------------------------------------------------------------------
// WAITING
// -------------------------------------------------------------------------

// Wait reads tokens from get until one is usable and returns it. Between reads
// it calls onWait with the attempt number and sleeps for backoff of it; it
// returns the context's error if ctx ends first.
func Wait(ctx context.Context, get func() string, backoff func(attempt int) time.Duration, onWait func(attempt int)) (string, error) {
	for attempt := 0; ; attempt++ {
		if token := get(); Usable(token, time.Now()) {
			return token, nil
		}
		onWait(attempt)
		timer, stop := helper.NewSafeTimer(backoff(attempt))
		select {
		case <-ctx.Done():
			stop()
			return "", ctx.Err()
		case <-timer.C:
		}
		stop()
	}
}
