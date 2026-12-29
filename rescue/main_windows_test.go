package main

import (
	"testing"

	"network-mesh/internal/lang"
)

func TestTexts(t *testing.T) {
	for _, l := range lang.All {
		for k := range texts["en"] {
			if texts[l][k] == "" {
				t.Errorf("%s has no %s", l, k)
			}
		}
	}
}
