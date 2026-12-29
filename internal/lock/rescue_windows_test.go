package lock

import (
	"slices"
	"testing"

	"golang.org/x/sys/windows"

	"network-mesh/internal/rescue"
)

// What opens the internet when this program is broken has names of its own.
func TestRescueKnows(t *testing.T) {
	if rescue.LockService != serviceName || rescue.Key != stateKey || rescue.KnownKey != knownKey {
		t.Error("the service or its key")
	}
	if want := []string{openValue, errorValue, readyValue, savedValue}; !slices.Equal(rescue.LockValues, want) {
		t.Errorf("the values: %v, want %v", rescue.LockValues, want)
	}
	if rescue.LockProvider != windows.GUID(provider) {
		t.Error("the provider")
	}
	if rescue.StartRules != maxStart || rescue.StartRule(0) != windows.GUID(ruleID(startSet, 0)) || rescue.StartRule(maxStart-1) != windows.GUID(ruleID(startSet, maxStart-1)) {
		t.Error("the rules for the start of Windows")
	}
}
