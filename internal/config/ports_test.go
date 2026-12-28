package config

import "testing"

func TestPorts(t *testing.T) {
	for in, want := range map[string]string{
		"": "", " 5003, 5001-5002 ;27015,27015": "5001-5003, 27015", "5000 – 5001": "5000-5001",
	} {
		set, err := parsePorts(in)
		if err != nil || formatPorts(set) != want {
			t.Errorf("%q: %q, %v", in, formatPorts(set), err)
		}
	}
	for in, want := range map[string]string{"0": "bad_ports", "9-5": "bad_ports", "http": "bad_ports", "70000": "bad_ports", "1-65535": "many_ports", "1-60, 100-170": "many_ports"} {
		if _, err := parsePorts(in); err == nil || err.(*Error).Code != want {
			t.Errorf("%q: %v", in, err)
		}
	}
	b := Bridge{ID: "1", Kind: BridgePort, From: "a", To: "b", Proto: "udp", ListenPort: 5000, TargetHost: "nas", TargetPort: 5000, More: "5000-5002"}
	c := base()
	c.Bridges = []Bridge{b}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := c.Bridges[0]; got.More != "5001-5002" || len(got.Ports()) != 3 || got.Ports()[2] != (PortPair{5002, 5002}) {
		t.Errorf("%+v", got)
	}
	b.ID, b.ListenPort, b.TargetPort, b.More = "2", 5002, 80, ""
	c.Bridges = append(c.Bridges, b)
	if err := c.Validate(); err == nil || err.(*Error).Code != "port_taken" {
		t.Error(err)
	}
}
