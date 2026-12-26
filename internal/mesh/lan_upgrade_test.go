package mesh

import (
	"net/netip"
	"testing"
)

func TestLANUpgradeScope(t *testing.T) {
	interfaces := []netip.Prefix{netip.MustParsePrefix("192.168.15.10/24")}
	for _, s := range []string{"127.0.0.1:9010", "192.168.15.255:8080", "192.168.15.0:8020", "192.168.15.10:8050", "192.168.16.8:8111", "10.0.0.2:9200", "192.168.15.2:80", "224.0.0.1:9022", "203.0.113.1:8080"} {
		if sameLAN(netip.MustParseAddrPort(s), interfaces) {
			t.Error(s)
		}
	}
	if !sameLAN(netip.MustParseAddrPort("192.168.15.13:51000"), interfaces) {
		t.Error("valid private candidate filtered")
	}
}
