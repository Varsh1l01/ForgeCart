package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const secret = "test-secret"

func sign(t *testing.T, method jwt.SigningMethod, key interface{}, claims jwt.MapClaims) string {
	t.Helper()
	s, err := jwt.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func validClaims(role string) jwt.MapClaims {
	return jwt.MapClaims{"user_id": "u1", "role": role, "exp": time.Now().Add(time.Hour).Unix()}
}

func run(h http.Handler, authHeader string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAuth(t *testing.T) {
	var gotUser, gotRole string
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotRole = GetUserID(r.Context()), GetRole(r.Context())
	})
	h := Auth(secret)(ok)

	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"missing header", "", http.StatusUnauthorized},
		{"not bearer", "Token abc", http.StatusUnauthorized},
		{"garbage", "Bearer abc", http.StatusUnauthorized},
		{"wrong secret", "Bearer " + sign(t, jwt.SigningMethodHS256, []byte("other"), validClaims("customer")), http.StatusUnauthorized},
		{"expired", "Bearer " + sign(t, jwt.SigningMethodHS256, []byte(secret), jwt.MapClaims{"user_id": "u1", "exp": time.Now().Add(-time.Minute).Unix()}), http.StatusUnauthorized},
		{"no exp", "Bearer " + sign(t, jwt.SigningMethodHS256, []byte(secret), jwt.MapClaims{"user_id": "u1"}), http.StatusUnauthorized},
		{"wrong algorithm HS512", "Bearer " + sign(t, jwt.SigningMethodHS512, []byte(secret), validClaims("customer")), http.StatusUnauthorized},
		{"missing user_id", "Bearer " + sign(t, jwt.SigningMethodHS256, []byte(secret), jwt.MapClaims{"exp": time.Now().Add(time.Hour).Unix()}), http.StatusUnauthorized},
		{"valid", "Bearer " + sign(t, jwt.SigningMethodHS256, []byte(secret), validClaims("customer")), http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if rec := run(h, tc.header); rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
	if gotUser != "u1" || gotRole != "customer" {
		t.Fatalf("context = (%q,%q), want (u1,customer)", gotUser, gotRole)
	}
}

func TestRequireAdmin(t *testing.T) {
	h := Auth(secret)(RequireAdmin(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	if rec := run(h, "Bearer "+sign(t, jwt.SigningMethodHS256, []byte(secret), validClaims("customer"))); rec.Code != http.StatusForbidden {
		t.Fatalf("customer status = %d, want 403", rec.Code)
	}
	if rec := run(h, "Bearer "+sign(t, jwt.SigningMethodHS256, []byte(secret), validClaims("admin"))); rec.Code != http.StatusOK {
		t.Fatalf("admin status = %d, want 200", rec.Code)
	}
}
