package vpn

import "testing"

func TestServiceEnd(t *testing.T) {
	if end := serviceEnd("network-mesh-no-such-service"); end != EndGone {
		t.Errorf("a service that is gone: %v", end)
	}
	if end := serviceEnd("EventLog"); end != EndUnknown {
		t.Errorf("a service that runs: %v", end)
	}
}
