package netsetup

import (
	"strings"
	"testing"

	"network-mesh/internal/rescue"
)

func TestRescueKnows(t *testing.T) {
	if rescue.NetService != serviceName || rescue.Key != planKey || rescue.PlanValue != planValue || rescue.HostsBegin != serversBegin || rescue.HostsEnd != serversEnd {
		t.Error("the names have changed")
	}
	if rescue.RulesLocal != rulesLocal || rescue.RulesPolicy != rulesPolicy || !strings.HasPrefix(ruleID, rescue.DeviceNames) || namingID != rescue.SiteNames+"%02x}" {
		t.Error("the rules for names have changed")
	}
}
