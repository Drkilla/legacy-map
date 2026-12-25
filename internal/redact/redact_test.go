package redact

import (
	"strings"
	"testing"
)

func TestMask(t *testing.T) {
	cases := map[string]string{
		"7":                     "7",
		"-3":                    "-3",
		"1.5":                   "1.5",
		"TRUE":                  "TRUE",
		"FALSE":                 "FALSE",
		"NULL":                  "NULL",
		"''":                    "string(0)",
		"'RFID-04A1B2C3D4E5F6'": "string(19)",
		`'it\'s'`:               "string(4)",
		"['APP_SECRET' => 'x', 'HOSTNAME' => 'y']": "array(2)",
		"[0 => [1, 2], 1 => 'a, b']":               "array(2)",
		"[]":                                       "array(0)",
		"[...]":                                    "array",
		`class App\Entity\Order { ... }`:           `object(App\Entity\Order)`,
		`class Symfony\Component\HttpFoundation\Request { public $headers = class X { } }`: `object(Symfony\Component\HttpFoundation\Request)`,
		"resource(5) of type (stream)": "resource(stream)",
		`enum(App\Status::Paid)`:       `enum(App\Status::Paid)`,
		"":                             "",
		"???":                          "masked",
	}
	for in, want := range cases {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReveal_RedactsKnownSecretShapes(t *testing.T) {
	cases := map[string]string{
		"'RFID-04A1B2C3D4E5F6'":                                           "04A1B2C3D4E5F6",
		"'sk_live_51HcE2eFixtureToken'":                                   "51HcE2eFixtureToken",
		"['authorization' => [0 => 'Bearer abc.def-123']]":                "abc.def-123",
		"['APP_SECRET' => 'e2e-fixture-not-a-secret']":                    "e2e-fixture-not-a-secret",
		"'postgresql://app:pa55w0rd@db:5432/app'":                         "pa55w0rd",
		"'jeanne.martin@example.com'":                                     "jeanne.martin@example.com",
		"'eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl'":             "eyJzdWIiOiIxIn0",
		`class App\Entity\User { private string $password = 'hunter22' }`: "hunter22",
	}
	for in, secret := range cases {
		got := Reveal(in)
		if strings.Contains(got, secret) {
			t.Errorf("Reveal(%q) = %q still contains %q", in, got, secret)
		}
		if !strings.Contains(got, "[REDACTED]") {
			t.Errorf("Reveal(%q) = %q, expected a [REDACTED] marker", in, got)
		}
	}
}

func TestReveal_KeepsOrdinaryValues(t *testing.T) {
	for _, in := range []string{"'awaiting_payment'", "15660", `class App\Entity\Order { ... }`, "'SKU-TENT'"} {
		if got := Reveal(in); got != in {
			t.Errorf("Reveal(%q) = %q, want unchanged", in, got)
		}
	}
	long := "'" + strings.Repeat("a", 300) + "'"
	if got := Reveal(long); len(got) > 210 || !strings.HasSuffix(got, "...") {
		t.Errorf("long values should be truncated, got %d chars", len(got))
	}
}

func TestURI(t *testing.T) {
	cases := map[string]string{
		"/catalog/prices?lines=1900000&token=abc123": "/catalog/prices?lines=1900000&token=[masked]",
		"/api/badges/RFID-04A1B2C3D4E5F6/scan":       "/api/badges/RFID-[REDACTED]/scan",
		"/cart/7/items/2":                            "/cart/7/items/2",
		"":                                           "",
	}
	for in, want := range cases {
		if got := URI(in); got != want {
			t.Errorf("URI(%q) = %q, want %q", in, got, want)
		}
	}
}
