package knowledgegraph

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeString(t *testing.T) {
	cases := []struct {
		value    string
		expected string
	}{
		{"checkout-api", "checkout-api"},
		{"Checkout_API", "checkout-api"},
		{"  Search..API  ", "search-api"},
		{"cart", "cart"},
		{"payments/v2", "payments-v2"},
		{"---", ""},
		{"", ""},
		{"Überprüfung-1", "berpr-fung-1"},
	}
	for _, c := range cases {
		assert.Equal(t, c.expected, NormalizeString(c.value), "value %q", c.value)
	}
}

func TestSimilarServiceNames(t *testing.T) {
	cases := []struct {
		a, b   string
		reason string
	}{
		{a: "checkout", b: "checkout-api", reason: "`checkout` and `checkout-api` differ only by the generic term `api`"},
		{a: "svc-checkout", b: "checkout", reason: "`checkout` and `svc-checkout` differ only by the generic term `svc`"},
		{a: "payments-api", b: "payments-svc", reason: "`payments-api` and `payments-svc` differ only by the generic terms `api` and `svc`"},
		{a: "Checkout_API", b: "checkout", reason: "`checkout` and `checkout-api` differ only by the generic term `api`"},
		{a: "payments-api", b: "payments-worker"},
		{a: "checkout-api", b: "checkout-api-v2"},
		{a: "api", b: "checkout-api"},
		{a: "checkout-api", b: "checkout-api"},
		{a: "checkout-api-svc", b: "checkout"},
	}
	for _, c := range cases {
		reason, similar := SimilarServiceNames(c.a, c.b)

		assert.Equal(t, c.reason != "", similar, "%q and %q", c.a, c.b)
		assert.Equal(t, c.reason, reason, "%q and %q", c.a, c.b)
	}
}
