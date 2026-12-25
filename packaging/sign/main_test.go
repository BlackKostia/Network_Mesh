package main

import (
	"crypto/ed25519"
	"testing"
)

func TestKeyFile(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(nil)
	text, err := seal(key, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := open(text, "correct horse"); err != nil || !got.Equal(key) {
		t.Error("the key did not come back:", err)
	}
	for _, x := range [][2]string{{text, "wrong horse"}, {text[:len(text)-9] + "\n", "correct horse"}, {"", ""}} {
		if _, err := open(x[0], x[1]); err == nil {
			t.Errorf("opened %q with %q", x[0], x[1])
		}
	}
}
