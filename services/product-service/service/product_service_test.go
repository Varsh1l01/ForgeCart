package service

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestValidateProduct(t *testing.T) {
	cases := []struct {
		name    string
		pname   string
		price   float64
		image   string
		stock   int32
		wantErr bool
	}{
		{"valid", "Mouse", 29.99, "", 10, false},
		{"free product allowed", "Sticker", 0, "", 0, false},
		{"empty name", "  ", 10, "", 1, true},
		{"negative price", "Mouse", -1, "", 1, true},
		{"NaN price", "Mouse", math.NaN(), "", 1, true},
		{"price too large", "Mouse", 1e9, "", 1, true},
		{"negative stock", "Mouse", 1, "", -5, true},
		{"image url too long", "Mouse", 1, strings.Repeat("x", 501), 1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateProduct(tc.pname, tc.price, tc.image, tc.stock)
			if tc.wantErr != errors.Is(err, ErrInvalidInput) {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
