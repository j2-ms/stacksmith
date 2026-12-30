package base

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
	"testing"
)

func TestProbeTCPUsesOnlyTheIntendedAddress(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	occupied := netip.MustParseAddr("127.0.0.1")
	for range 2 {
		if err := probeTCP(occupied, port); !errors.Is(err, syscall.EADDRINUSE) {
			t.Fatalf("existing listener unconfirmed: %v", err)
		}
		if err := probeTCP(netip.MustParseAddr("127.0.0.2"), port); err != nil {
			t.Fatalf("unrelated address or leaked reservation: %v", err)
		}
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := probeTCP(occupied, port); err != nil {
		t.Fatalf("released port still blocked: %v", err)
	}
}
