package dhcp

import "testing"

func TestTheManagerHandsOutCopiesThatAreNeverNil(t *testing.T) {
	m := newTestManager()
	if m.GetAllMappings() == nil || m.GetAllHostnames() == nil {
		t.Fatal("an empty table came out as nil")
	}
	m.hostnames["AA:BB:CC:DD:EE:FF"] = "my-phone"
	m.GetAllHostnames()["AA:BB:CC:DD:EE:FF"] = "changed"
	if got := m.GetHostnameForMAC("AA:BB:CC:DD:EE:FF"); got != "my-phone" {
		t.Errorf("a caller changed the manager's own table to %q", got)
	}
}
