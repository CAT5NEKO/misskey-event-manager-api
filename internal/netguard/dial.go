package netguard

import (
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"
)

func rejectPrivateAddress(network, address string, c syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("接続先を解析できません")
	}
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return fmt.Errorf("プライベートアドレスへの接続は許可されていません")
	}
	return nil
}

func PrivateBlockedTransport(timeout time.Duration) *http.Transport {
	dialer := &net.Dialer{
		Timeout: timeout,
		Control: rejectPrivateAddress,
	}
	return &http.Transport{DialContext: dialer.DialContext}
}
