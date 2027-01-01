package privacy

import "testing"

func TestMaskEmail(t *testing.T) {
	for input, want := range map[string]string{
		"":                                 "",
		"reader+alias@example.test":        "r***@example.test",
		"a@example.test":                   "***@example.test",
		"ab@example.test":                  "a***@example.test",
		"陌生人@example.test":                 "陌***@example.test",
		"***@example.test":                 "***@example.test",
		"reader@example.test/private":      "***",
		"reader@example.test?token=abc":    "***",
		"reader@-example.test":             "***",
		"reader@example..test":             "***",
		"reader@example.test\n":            "***",
		"missing":                          "***",
		"reader@invalid":                   "***",
		"reader@example.test@another.test": "***",
		"Reader <reader@example.test>":     "***",
	} {
		if got := MaskEmail(input); got != want || MaskEmail(got) != got {
			t.Errorf("MaskEmail(%q) = %q, want %q", input, got, want)
		}
	}
}
