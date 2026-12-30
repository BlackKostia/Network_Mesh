package rescue

import "testing"

func TestWithout(t *testing.T) {
	part := HostsBegin + "192.0.2.1 vpn.example.net\r\n" + HostsEnd
	for in, want := range map[string]string{
		"":                                 "",
		"127.0.0.1 localhost":              "127.0.0.1 localhost",
		"a" + part + "b\r\n":               "ab\r\n",
		"a" + part + "b" + part:            "ab",
		"a" + HostsBegin + "192.0.2.1 x\r": "a" + HostsBegin + "192.0.2.1 x\r",
	} {
		if got := string(without([]byte(in))); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Reading needs an administrator, as the machines of GitHub have.
func TestFilters(t *testing.T) {
	e, err := openEngine()
	if err != nil {
		t.Fatal(err)
	}
	defer e.close()
	if _, _, err := e.filters(); err != nil {
		t.Fatal(err)
	}
	if there, err := e.remove(StartRule(StartRules)); there || err != nil {
		t.Errorf("a filter that is not there: %v %v", there, err)
	}
}
