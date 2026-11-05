package disposabledb

import (
	"fmt"
	"testing"
)

func TestDedicatedNetworkContract(t *testing.T) {
	f, _ := validInspection()
	for _, tc := range []struct {
		driver    string
		internal  bool
		id, proof string
		valid     bool
	}{
		{"bridge", false, f.network, f.proof, true},
		{"bridge", true, f.network, f.proof, false},
		{"host", false, f.network, f.proof, false},
		{"bridge", false, "foreign-id", f.proof, false},
		{"bridge", false, f.network, "foreign-proof", false},
	} {
		raw := []byte(fmt.Sprintf(`[{"Id":%q,"Driver":%q,"Internal":%t,"Labels":{%q:%q}}]`, tc.id, tc.driver, tc.internal, label, tc.proof))
		if valid := f.validateNetwork(raw) == nil; valid != tc.valid {
			t.Fatalf("unexpected network acceptance driver=%s internal=%t", tc.driver, tc.internal)
		}
	}
}
