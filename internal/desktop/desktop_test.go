package desktop

import "testing"

func TestPasses(t *testing.T) {
	const (
		usual = `v2.33|Action=Allow|Active=TRUE|Dir=In|Protocol=6|LPort=3389|App=%SystemRoot%\system32\svchost.exe|Svc=termservice|Name=@FirewallAPI.dll,-28775|`
		off   = `v2.33|Action=Allow|Active=FALSE|Dir=In|Protocol=6|LPort=3389|Name=x|`
		block = `v2.33|Action=Block|Active=TRUE|Dir=In|Protocol=6|LPort=3389|Name=x|`
		udp   = `v2.33|Action=Allow|Active=TRUE|Dir=In|Protocol=17|LPort=3389|Name=x|`
		out   = `v2.33|Action=Allow|Active=TRUE|Dir=Out|Protocol=6|LPort=3389|Name=x|`
		other = `v2.33|Action=Allow|Active=TRUE|Dir=In|Protocol=6|LPort=33890|Name=x|`
	)
	for _, c := range []struct {
		name  string
		rules []string
		want  bool
	}{
		{"none", nil, false}, {"usual", []string{off, usual}, true}, {"off", []string{off}, false},
		{"blocked", []string{usual, block}, false}, {"others", []string{udp, out, other, "", "v2.33"}, false},
	} {
		if got := passes(c.rules, "3389"); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
