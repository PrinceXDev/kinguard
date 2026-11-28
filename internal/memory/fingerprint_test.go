package memory

import "testing"

// A lightly reworded copy of the same script should still match.
func TestFingerprintToleratesRewording(t *testing.T) {
	a, _ := Fingerprint(sprintf(script, "2000", "555 010 7777"))
	c, _ := Fingerprint("Hi Grandma it's me, I'm in big trouble. I crashed the car and the police are holding me at the station. Please don't tell Mom. I need $2000 in gift cards today, call me at 555 010 7777.")
	if d := Distance(a, c); d > TemplateBits {
		t.Fatalf("reworded script: distance %d > %d", d, TemplateBits)
	}
}
