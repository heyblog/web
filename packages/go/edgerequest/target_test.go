package edgerequest

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPublicIPRejectsReservedRanges(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "192.0.2.1", "198.18.0.1", "::1", "::ffff:127.0.0.1", "fc00::1", "2001:db8::1", "2002:7f00:1::"} {
		t.Run(address, func(t *testing.T) { require.False(t, PublicIP(netip.MustParseAddr(address))) })
	}
	require.True(t, PublicIP(netip.MustParseAddr("1.1.1.1")))
	require.True(t, PublicIP(netip.MustParseAddr("2606:4700:4700::1111")))
}
