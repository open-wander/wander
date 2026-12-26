package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shoenig/test/must"
)

func TestGetTokenInfoHidesInternalErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "transport failure",
			err:  fmt.Errorf("token validation failed: %w", errors.New(`Get "http://10.1.2.3:4646": refused`)),
			want: "token validation is temporarily unavailable",
		},
		{name: "fixed message", err: errors.New("a valid ACL token is required"), want: "a valid ACL token is required"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/token-info", nil)
			request = request.WithContext(context.WithValue(request.Context(), aclTokenInfoKey,
				&ACLTokenInfo{ACLEnabled: true, Error: tc.err}))
			response := httptest.NewRecorder()

			(&Handler{}).GetTokenInfo(response, request)

			must.StrContains(t, response.Body.String(), `"error":"`+tc.want+`"`)
			must.StrNotContains(t, response.Body.String(), "10.1.2.3")
		})
	}
}
