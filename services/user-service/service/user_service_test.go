package service

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateRegistration(t *testing.T) {
	cases := []struct {
		name, email, password, first, last string
		wantErr                            bool
		wantEmail                          string
	}{
		{"valid + normalised", "  Jane@Example.COM ", "password123", "Jane", "Doe", false, "jane@example.com"},
		{"bad email", "not-an-email", "password123", "Jane", "Doe", true, ""},
		{"display-name email", "Jane <jane@example.com>", "password123", "Jane", "Doe", true, ""},
		{"short password", "jane@example.com", "short", "Jane", "Doe", true, ""},
		{"too long password", "jane@example.com", strings.Repeat("x", 73), "Jane", "Doe", true, ""},
		{"missing first name", "jane@example.com", "password123", "  ", "Doe", true, ""},
		{"missing last name", "jane@example.com", "password123", "Jane", "", true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			email, err := ValidateRegistration(tc.email, tc.password, tc.first, tc.last)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidInput) {
					t.Fatalf("err = %v, want ErrInvalidInput", err)
				}
				return
			}
			if err != nil || email != tc.wantEmail {
				t.Fatalf("got (%q, %v), want (%q, nil)", email, err, tc.wantEmail)
			}
		})
	}
}
