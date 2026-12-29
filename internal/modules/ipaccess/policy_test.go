package ipaccess

import "testing"

func TestCanonicalPolicyAddress(t *testing.T) {
	for raw, want := range map[string]string{"1.2.3.4": "1.2.3.4", "::1": "::1", "10.0.0.0/8": "10.0.0.0/8", "192.168.0.0/16": "192.168.0.0/16", "fe80::/10": "fe80::/10", "::ffff:192.0.2.4": "192.0.2.4", "::ffff:192.0.2.9/120": "192.0.2.0/24", "2001:db8:0:0:1::/128": "2001:db8:0:0:1::"} {
		p, err := Prefix(raw)
		if err != nil || Address(p) != want {
			t.Fatalf("%q: %s %v", raw, Address(p), err)
		}
	}
	for _, raw := range []string{"invalid", "999.999.999.999", "abc/24", "", "fe80::1%eth0"} {
		if _, err := Prefix(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}
