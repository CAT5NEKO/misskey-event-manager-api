package netguard

import (
	"testing"
)

func TestRejectPrivateAddress(t *testing.T) {
	blocked := []string{
		"127.0.0.1:80", "10.0.0.1:443", "172.16.0.1:3000", "192.168.1.1:80",
		"169.254.169.254:80", "0.0.0.0:80", "[::1]:3000", "[fe80::1]:80",
	}
	for _, address := range blocked {
		if err := rejectPrivateAddress("tcp", address, nil); err == nil {
			t.Errorf("rejectPrivateAddress(%q) succeeded, want error", address)
		}
	}
	allowed := []string{"8.8.8.8:443", "1.1.1.1:443", "[2001:4860:4860::8888]:443"}
	for _, address := range allowed {
		if err := rejectPrivateAddress("tcp", address, nil); err != nil {
			t.Errorf("rejectPrivateAddress(%q) = %v, want nil", address, err)
		}
	}
	if err := rejectPrivateAddress("tcp", "invalid-address", nil); err == nil {
		t.Error("invalid address accepted")
	}
}
