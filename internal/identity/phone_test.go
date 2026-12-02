package identity

import "testing"

func TestNormalizePhone(t *testing.T) {
	national, err := NormalizePhone("(202) 555-0123", "us")
	if err != nil {
		t.Fatal(err)
	}
	international, err := NormalizePhone("+1 202 555 0123", "")
	if err != nil {
		t.Fatal(err)
	}
	if national != "+12025550123" || international != national {
		t.Fatalf("normalization mismatch: national=%q international=%q", national, international)
	}
}

func TestNormalizePhoneRejectsInvalidInput(t *testing.T) {
	for _, value := range []string{"", "123", "not-a-number", "+999123456789", "+1 202 555 0123 ext 4"} {
		if _, err := NormalizePhone(value, ""); err == nil {
			t.Fatalf("expected %q to be rejected", value)
		}
	}
}
