package service

import (
	"errors"
	"testing"
)

func TestValidateTransition(t *testing.T) {
	cases := []struct {
		from, to string
		want     error
	}{
		{StatusPending, StatusCompleted, nil},
		{StatusPending, StatusFailed, nil},
		{StatusCompleted, StatusCompleted, nil},
		{StatusCompleted, StatusFailed, ErrInvalidTransition},
		{StatusFailed, StatusCompleted, ErrInvalidTransition},
		{StatusPending, StatusPending, ErrInvalidInput},
		{StatusPending, "succeeded", ErrInvalidInput},
	}
	for _, tc := range cases {
		if err := ValidateTransition(tc.from, tc.to); !errors.Is(err, tc.want) && !(err == nil && tc.want == nil) {
			t.Errorf("ValidateTransition(%s, %s) = %v, want %v", tc.from, tc.to, err, tc.want)
		}
	}
}
