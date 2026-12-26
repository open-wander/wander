package handlers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/shoenig/test/must"
)

func TestTokenCacheIsBounded(t *testing.T) {
	cache := &TokenCache{entries: make(map[tokenCacheKey]*tokenCacheEntry)}
	info := &ACLTokenInfo{}

	long := strings.Repeat("t", 1<<20)
	cache.Set(long, info, time.Minute)
	for i := range maxTokenCacheEntries + 100 {
		cache.Set(fmt.Sprintf("token-%d", i), info, time.Minute)
	}

	must.EqOp(t, maxTokenCacheEntries, len(cache.entries))

	// The newest answer is always kept.
	cache.Set(long, info, time.Minute)
	_, ok := cache.Get(long)
	must.True(t, ok)
	must.EqOp(t, maxTokenCacheEntries, len(cache.entries))
}
