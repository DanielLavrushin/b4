package mtproto

import "testing"

func TestDirectAddressesHandsOutACopy(t *testing.T) {
	want := dcAddressesV4[2]
	t.Cleanup(func() { dcAddressesV4[2] = want })
	DirectAddresses()[2] = "changed"
	if got := DirectAddresses()[2]; got != want {
		t.Errorf("a caller changed the shared address of DC 2 to %q", got)
	}
}
