package netsetup

import "testing"

func TestOwner(t *testing.T) {
	p := Plan{Programs: []Program{{Path: `C:\a.exe`, Guard: true}}, Owner: "one"}
	if len(p.ProgramsOf("one")) != 1 || len(p.ProgramsOf("two")) != 0 {
		t.Error("programs belong to one configuration")
	}
	old, other := p, p
	old.Owner, other.Owner = "", "two"
	if len(old.ProgramsOf("two")) != 1 || !old.Equal(p) || !p.Equal(old) {
		t.Error("a plan of an older version is still good")
	}
	if p.Equal(other) {
		t.Error("the plan of another configuration is not ours")
	}
	if none := (Plan{}); none.Equal(p) || none.Equal(old) {
		t.Error("a copy without programs has to be able to take the old ones away")
	}
	p.Programs, other.Programs = nil, nil
	if !p.Equal(other) {
		t.Error("the owner matters only for programs")
	}
}
